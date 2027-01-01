package core

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/app/agent/usage"
)

// NewSessionRuntime builds an isolated runtime bound to one existing session. It owns the
// conversation state (cortex session, history, goal, plan mode, active role, tool approver /
// questioner, session log, per-session telemetry recorder) so several sessions can run turns in
// parallel. Host-level services are shared with parent: the note/session store, approval policy
// (rule set and /mode), audit logger, hooks, MCP connections and the memory service. Config is
// copied, so /model, /provider, @role and /permission changes apply to that session only.
//
// The parent owns the child: parent.Close() closes it, and closing a per-session runtime never
// closes the shared services.
func NewSessionRuntime(parent *Runtime, sessionID string) (*Runtime, error) {
	if parent == nil || parent.Store == nil {
		return nil, errors.New("runtime not initialized")
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return nil, errors.New("session ID must not be empty")
	}
	data, err := store.LoadSession(parent.Store.Dir, id)
	if err != nil {
		return nil, err
	}
	var out io.Writer
	if parent.Toolbox != nil {
		out = parent.Toolbox.Out
	}
	rt := &Runtime{
		Config:     parent.Config,
		ConfigPath: parent.ConfigPath,
		Workspace:  parent.workspaceDir(),
		Store:      parent.Store,
		ActiveRole: parent.ActiveRole,
		Policy:     parent.Policy,
		Hooks:      parent.Hooks,
		Audit:      parent.Audit,
		routing:    parent.routing,
		memorySvc:  parent.memorySvc,
		mcp:        parent.mcp,
		extMgr:     parent.extMgr,
		baseCtx:    parent.baseCtx,
		approver:   parent.approver,
		borrowed:   true,
		taskMgr:    parent.taskMgr,
		bgShells:   parent.bgShells,
	}
	// Each session gets its own trace recorder (same append-only file) so Current/LastSummary
	// stay accurate while sessions run concurrently.
	if parent.telemetry != nil {
		if rec, err := telemetry.Open(parent.telemetry.Path()); err == nil {
			rt.telemetry = rec
		}
	}
	// The trace hub is per-session runtime too: the WebSocket handler subscribes
	// on the runtime it holds, and the turn lifecycle publishes to it.
	rt.traceHub = NewTraceHub()
	rt.liveEvents = NewLiveEventHub()
	rt.wireTelemetrySink()
	rt.Toolbox = &Toolbox{
		Store:     rt.Store,
		Approver:  rt.approver,
		Workspace: rt.Workspace,
		Policy:    rt.Policy,
		Audit:     rt.Audit,
		MCP:       rt.mcp,
		Scheduler: parent.Toolbox.Scheduler,
		Out:       out,
	}
	rt.Agent = &Agent{rt: rt, Out: out, usage: &usage.Tracker{}}
	rt.Goal = NewGoalManager(rt)
	rt.Toolbox.Goal = rt.Goal
	rt.bridge = rt.buildBridge()
	rt.RefreshSkills()
	rt.RefreshRoles()
	if err := rt.bindSession(data); err != nil {
		return nil, err
	}
	// A session that switched its working directory via /cd restores it on reconnect.
	if strings.TrimSpace(data.Workspace) != "" {
		rt.restoreStoredWorkspace(data.Workspace)
	}
	rt.applyModelMeta()
	rt.ApplyPermissionProfile()
	// A preset stored on the session (docs/designs/harness-borrowing.md §3.4) overrides the
	// host default profile / approval mode for this session only.
	rt.applySessionPermissionPreset(data.PermissionPreset)
	if err := rt.rebuildFactory(); err != nil {
		rt.SessionLog.Close()
		if rt.telemetry != nil {
			rt.telemetry.Close()
		}
		return nil, err
	}
	parent.addChild(rt)
	parent.registerSessionRuntime(id, rt)
	return rt, nil
}

// bindSession attaches a per-session runtime to an already-loaded session: markdown log, active
// session id, restored history and goal state.
func (rt *Runtime) bindSession(data SessionData) error {
	sl := &SessionLog{}
	if err := sl.Switch(rt.Store, data.ID); err != nil {
		if rt.telemetry != nil {
			rt.telemetry.Close()
		}
		return err
	}
	rt.SessionLog = sl
	rt.setActiveSessionID(data.ID)
	rt.Toolbox.AuditSession = data.ID
	rt.Toolbox.AuditRole = rt.activeRoleName()
	rt.Agent.History = append([]Msg(nil), data.Messages...)
	rt.Goal.Load(data.Goal)
	return nil
}

// addChild registers a per-session runtime so closing the parent closes it too.
func (rt *Runtime) addChild(child *Runtime) {
	child.mu.Lock()
	child.parent = rt
	child.mu.Unlock()
	rt.mu.Lock()
	rt.children = append(rt.children, child)
	rt.mu.Unlock()
}

// detachChild removes a closed per-session runtime from its parent's children list. The parent
// pointer is guarded by the child's own mutex, so concurrent Close calls cannot race on it.
func (rt *Runtime) detachChild() {
	rt.mu.Lock()
	parent := rt.parent
	sid := rt.sessionID
	rt.parent = nil
	rt.mu.Unlock()
	if parent == nil {
		return
	}
	parent.mu.Lock()
	for i, c := range parent.children {
		if c == rt {
			parent.children = append(parent.children[:i], parent.children[i+1:]...)
			break
		}
	}
	if sid != "" && parent.sessionRuntimes[sid] == rt {
		delete(parent.sessionRuntimes, sid)
	}
	parent.mu.Unlock()
}

// buildBridge wires the approval bridge to this runtime's own toolbox/policy state.
func (rt *Runtime) buildBridge() *policy.ApprovalBridge {
	return &policy.ApprovalBridge{
		Policy: rt.Policy,
		Host: policy.BridgeHost{
			Approver:          func() Approver { return rt.Toolbox.Approver },
			PermissionProfile: func() string { return rt.Toolbox.PermissionProfile },
			ApprovalMode:      rt.ApprovalMode,
			PlanMode:          rt.PlanMode,
			SessionID:         rt.ActiveSessionID,
			Workspace:         rt.workspaceDir,
			BeforeApproval: func(ctx context.Context, req ApprovalRequest) (bool, *bool, string) {
				if rt.Hooks == nil {
					return false, nil, ""
				}
				start := time.Now()
				hr := rt.Hooks.Run(ctx, HooksBeforeApproval, map[string]any{
					"title": req.Title, "device": req.Device, "detail": req.Detail,
				})
				if tr := rt.currentTurn(); tr != nil {
					tr.AddHook(time.Since(start))
				}
				// Notification: the approval is about to wait for the user.
				if !hr.Block && (hr.Allow == nil || !*hr.Allow) {
					rt.NotifyHook(ctx, HooksApprovalWaiting, map[string]any{
						"title": req.Title, "device": req.Device, "detail": req.Detail,
					})
				}
				return hr.Block, hr.Allow, hr.Reason
			},
			GrantTool: func(toolName string) bool {
				return rt.extMgr != nil && rt.extMgr.ToolGranted(toolName)
			},
			RestrictedTool: func(toolName string) bool {
				return rt.extMgr != nil && rt.extMgr.IsExtensionTool(toolName)
			},
			ClassifyAction: func(ctx context.Context, req policy.ActionClassifyRequest) (string, string, error) {
				// The permission classifier is an auto-mode safety gate, not a
				// conversational loop guard: automated runs keep it enabled.
				if !rt.Config.PermissionClassifier {
					return policy.ClassifyAllow, "", nil
				}
				return rt.classifyAction(ctx, req)
			},
			ClassifierAskBlocks: func() bool {
				return rt.Config.PermissionClassifierAskBlocks
			},
			Audit: func(tool, decision, detail string, isErr bool) {
				if rt.Audit == nil {
					return
				}
				rt.Audit.Log(audit.AuditEntry{
					Event: "approval", Tool: tool, Session: rt.AuditSession(), Role: rt.activeRoleName(),
					Decision: decision, Detail: detail, Error: isErr,
				})
			},
			ObservePolicy: func(name string, dur time.Duration, status string, callID string) {
				if tr := rt.currentTurn(); tr != nil {
					tr.AddPolicy(name, dur, status, callID)
				}
			},
			ObserveApproval: func(name string, dur time.Duration, status string, callID string) {
				if tr := rt.currentTurn(); tr != nil {
					tr.AddApproval(name, dur, status, callID)
				}
			},
		},
	}
}
