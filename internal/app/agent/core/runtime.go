package core

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cortexsubagent "github.com/xichan96/cortex/agent/subagent"
	cortexsession "github.com/xichan96/cortex/session"
	sessionagent "github.com/xichan96/cortex/session/agent"
	sessionfactory "github.com/xichan96/cortex/session/factory"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	extmgr "github.com/xichan96/majortom/internal/app/agent/adapters/extensions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/hooks"
	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/memory"
	"github.com/xichan96/majortom/internal/app/agent/adapters/skills"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/prompt"
	"github.com/xichan96/majortom/internal/app/agent/role"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/app/agent/tools"
	"github.com/xichan96/majortom/internal/app/agent/usage"
	"github.com/xichan96/majortom/internal/config"
)

const (
	subagentDelegateToolName        = "delegate_to_agent"
	subagentMaxConcurrentPerSession = 3
	subagentTaskTimeout             = 3 * time.Minute
)

var readonlySubagentTools = []string{
	"Read", "Glob", "Grep", "WebFetch", "WebSearch",
}

// Options are the parameters for building a Runtime.
type Options struct {
	Config     config.Config
	ConfigPath string
	Workspace  string
	Out        io.Writer
	Approver   policy.Approver
	// SchedulerHook, when set, builds and starts the scheduled-task engine over the new
	// runtime. It is called before the cortex factory is built so the schedule_task tool is
	// part of the session's tool list from the first turn. Nil means no scheduler (tests).
	SchedulerHook func(rt *Runtime) ScheduleManager
}

// Runtime is the assembled majortom runtime (shared by the TUI / plain-text REPL / web service).
type Runtime struct {
	Config       Config
	ConfigPath   string
	Workspace    string
	Store        *store.Store
	Toolbox      *Toolbox
	Agent        *Agent
	SessionLog   *SessionLog
	Skills       []skills.Skill
	Roles        []role.Role
	ActiveRole   string
	Policy       *policy.ApprovalPolicy
	Instructions instructions.InstructionState
	Hooks        *hooks.HookRunner
	Audit        *audit.AuditLogger
	Goal         *GoalManager
	planMode     bool

	mu        sync.Mutex
	bridge    *policy.ApprovalBridge
	approver  policy.Approver
	routing   *store.RoutingStore
	factory   sessionfactory.Factory
	sessionID string
	// sessionPreset is the permission preset chosen for this session (docs/designs/harness-borrowing.md §3.4).
	sessionPreset string
	// todoCache is the checklist last read from the session file, keyed by
	// session id (docs/designs/harness-borrowing.md §3.9). It keeps the ready
	// snapshot from re-reading the session file on every turn.
	todoCache     todoCacheEntry
	cortexSession *cortexsession.Session
	// sessionExtraCache holds the session-level system prompt computed for the
	// active cortex session; cleared by closeActiveSession so the next session
	// rebuilds it (see sessionExtra).
	sessionExtraCache string
	baseCtx           context.Context
	cancel            context.CancelFunc
	hub               *subagentHub
	memorySvc         *memory.Service
	mcp               *tools.MCPManager
	extMgr            *extmgr.Manager
	telemetry         *telemetry.Recorder
	// currentTurnID / currentTurnStartedAt / turnOrdinal are the active turn
	// metadata owned by core (guarded by mu); they exist even with telemetry off.
	currentTurnID        string
	currentTurnStartedAt time.Time
	turnOrdinal          int64
	lastTurnID           string
	// liveTurnText accumulates the assistant text of the running turn so a
	// client that attaches mid-turn can render what it missed (guarded by mu).
	liveTurnText string
	// traceHub fans live spans out to the subscribed WebSocket connections.
	traceHub    *TraceHub
	// liveEvents fans turn events (assistant deltas, tool calls, …) out to every
	// connection attached to the session, so a connection that attaches mid-turn
	// keeps receiving the turn it did not start.
	liveEvents  *LiveEventHub
	toolDedup   atomic.Pointer[toolDedupState]
	planStopped bool
	// automated marks a runtime driven by an unattended run (e.g. a scheduled
	// agent.task): conversational guards (wait guard, loop guard, progress judge,
	// permission classifier breaker) apply only to interactive conversation
	// sessions and are skipped for automated runs.
	automated bool

	classifierMu    sync.Mutex
	classifierCache map[string]classifierCacheEntry
	closeOnce       sync.Once

	// Background task manager is owned by the host runtime and shared with
	// per-session runtimes (docs/adr/0006-async-tasks.md).
	taskMgr         *backgroundTaskManager
	bgShells        *backgroundShellRegistry
	sessionRuntimes map[string]*Runtime

	// borrowed marks a per-session runtime: it shares the host services (store, audit, hooks, policy,
	// MCP) with its parent and must not close them in Close.
	borrowed bool
	// parent is the host runtime that owns this per-session runtime (nil for the host itself).
	parent *Runtime
	// children are per-session runtimes created via NewSessionRuntime; Close tears them down first.
	children []*Runtime
}

// NewRuntime assembles the majortom runtime: policy, audit, hooks, skills/roles, cortex factory.
func NewRuntime(opts Options) (*Runtime, error) {
	cfg := opts.Config
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = config.DefaultDataDir()
	}
	if cfg.MemoryWindow <= 0 {
		cfg.MemoryWindow = 100
	}
	workspace := strings.TrimSpace(opts.Workspace)
	if workspace == "" {
		workspace, _ = os.Getwd()
	}
	if workspace == "" {
		workspace = "."
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	st, err := store.NewStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	pol, err := policy.NewApprovalPolicy(cfg.ApprovalMode, opts.ConfigPath, workspace)
	if err != nil {
		return nil, err
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	rt := &Runtime{
		Config:     cfg,
		ConfigPath: opts.ConfigPath,
		Workspace:  workspace,
		Store:      st,
		Policy:     pol,
		baseCtx:    baseCtx,
		cancel:     cancel,
		routing:    store.NewRoutingStore(st.Dir, cfg.MemoryWindow),
		memorySvc:  memory.New(st),
	}
	approver := opts.Approver
	if approver == nil {
		approver = &policy.CLIPrompt{Interactive: false, Out: out}
	}
	rt.approver = approver
	rt.Toolbox = &Toolbox{
		Store:     st,
		Approver:  approver,
		Workspace: workspace,
		Policy:    pol,
		Out:       out,
	}
	rt.Agent = &Agent{rt: rt, Out: out, usage: &usage.Tracker{}}
	rt.Goal = NewGoalManager(rt)
	rt.Toolbox.Goal = rt.Goal

	if !telemetryDisabled(cfg) {
		if rec, err := telemetry.Open(telemetry.PathForDataDir(cfg.DataDir)); err == nil {
			rt.telemetry = rec
		}
	}
	rt.traceHub = NewTraceHub()
	rt.liveEvents = NewLiveEventHub()
	rt.wireTelemetrySink()
	rt.routing.Observe = rt.observeStorage
	if strings.TrimSpace(cfg.BaseURL) != "" {
		go prewarmGateway(rt.baseCtx, cfg.BaseURL)
	}

	// Drop spilled tool output left over from earlier runs; the retention window
	// keeps recent spills readable by resumed sessions.
	cleanupToolResultSpill(cfg, time.Now())

	rt.initExtras()
	if servers := rt.mcpServerConfigs(); len(servers) > 0 {
		rt.mcp = tools.NewMCPManager(servers)
		rt.mcp.Observe = func(name string, dur time.Duration, ok bool, callID string) {
			if tr := rt.currentTurn(); tr != nil {
				tr.AddMCP(name, dur, ok, callID)
			}
		}
		rt.mcp.ObserveStart = func(name, callID string) {
			if tr := rt.currentTurn(); tr != nil {
				tr.StartMCP(name, callID)
			}
		}
		rt.Toolbox.MCP = rt.mcp
	}
	rt.initExtensions()
	rt.bridge = rt.buildBridge()
	rt.sessionRuntimes = map[string]*Runtime{}
	rt.taskMgr = newBackgroundTaskManager(rt)
	rt.bgShells = newBackgroundShellRegistry()

	// Initial session: session log (a new one is created if the caller did not specify one)
	rt.RefreshInstructions()
	rt.RefreshSkills()
	rt.RefreshRoles()
	if sl := NewSessionLog(st); sl != nil {
		rt.SessionLog = sl
		rt.sessionID = sl.ID()
		rt.Toolbox.AuditSession = sl.ID()
	}
	rt.applyModelMeta()
	if opts.SchedulerHook != nil {
		if sched := opts.SchedulerHook(rt); sched != nil {
			rt.Toolbox.Scheduler = sched
		}
	}
	if err := rt.rebuildFactory(); err != nil {
		rt.Close()
		return nil, err
	}
	return rt, nil
}

// Close releases the factory, MCP connections, and the session log.
// For a per-session runtime (NewSessionRuntime) it releases only that session's state and keeps
// the shared services (store, audit, hooks, policy, MCP) alive for the parent runtime.
// Close is idempotent and safe to call concurrently: only the first caller runs the teardown, so
// two paths closing the same runtime (host shutdown + deleted-session drop) cannot double-close the
// session log or the factory.
func (rt *Runtime) Close() {
	if rt == nil {
		return
	}
	rt.closeOnce.Do(rt.close)
}

func (rt *Runtime) close() {
	rt.NotifyHook(context.Background(), HooksSessionEnd, map[string]any{"reason": "close"})
	if !rt.borrowed && rt.taskMgr != nil {
		rt.taskMgr.Shutdown()
	}
	rt.mu.Lock()
	children := append([]*Runtime(nil), rt.children...)
	rt.children = nil
	rt.mu.Unlock()
	for _, child := range children {
		child.Close()
	}
	if rt.borrowed {
		// Drop ourselves from the parent's list so closed session runtimes do not accumulate.
		rt.detachChild()
	}
	// The scheduler engine is owned by the host runtime (scheduler.Attach is the
	// host's SchedulerHook). Per-session runtimes copy the shared pointer in
	// NewSessionRuntime; closing one of them must not stop the shared engine.
	if !rt.borrowed && rt.Toolbox != nil && rt.Toolbox.Scheduler != nil {
		rt.Toolbox.Scheduler.Stop()
	}
	if rt.telemetry != nil {
		rt.telemetry.Close()
	}
	if rt.SessionLog != nil {
		rt.SessionLog.Close()
	}
	if rt.hub != nil {
		rt.hub.close()
	}
	rt.mu.Lock()
	f := rt.factory
	rt.factory = nil
	rt.cortexSession = nil
	rt.mu.Unlock()
	if f != nil {
		f.CloseAll()
		_ = f.Shutdown(context.Background())
	}
	if rt.borrowed {
		return
	}
	if rt.extMgr != nil {
		rt.extMgr.Close()
	}
	if rt.Audit != nil {
		rt.Audit.Close()
	}
	store.FlushAllSessions()
	if rt.Toolbox != nil && rt.Toolbox.MCP != nil {
		rt.Toolbox.MCP.Close()
	}
	if rt.cancel != nil {
		rt.cancel()
	}
}

func (rt *Runtime) initExtras() {
	rt.Audit = audit.NewAuditLogger(audit.AuditPathFor(rt.Config))
	if rt.Audit != nil {
		rt.Audit.Observe = func(dur time.Duration, bytes int, isErr bool) {
			if tr := rt.currentTurn(); tr != nil {
				tr.AddAudit(dur)
			}
		}
	}
	rt.Hooks = hooks.NewHookRunner(rt.Config.Hooks, rt.workspaceDir(), rt.Audit)
	if rt.Toolbox != nil {
		rt.Toolbox.Audit = rt.Audit
		rt.Toolbox.AuditRole = rt.activeRoleName()
	}
	rt.ApplyPermissionProfile()
}

// InitExtras initializes hooks, audit, and the permission profile (kept for legacy callers).
func (rt *Runtime) InitExtras() { rt.initExtras() }

// workspaceDir returns the effective working directory.
func (rt *Runtime) workspaceDir() string {
	if rt == nil {
		return ""
	}
	rt.mu.Lock()
	ws := rt.Workspace
	toolboxWS := ""
	if rt.Toolbox != nil {
		toolboxWS = rt.Toolbox.Workspace
	}
	rt.mu.Unlock()
	if strings.TrimSpace(ws) != "" {
		return ws
	}
	if strings.TrimSpace(toolboxWS) != "" {
		return toolboxWS
	}
	cwd, _ := os.Getwd()
	return cwd
}

func (rt *Runtime) skillRoots() []string {
	var dirs []string
	ws := rt.workspaceDir()
	if rt != nil {
		if roleDirs := role.SkillDirsFor(rt.ConfigPath, rt.activeRoleName(), ws); len(roleDirs) > 0 {
			dirs = append(dirs, roleDirs...)
		}
	}
	cfgPath := ""
	if rt != nil {
		cfgPath = rt.ConfigPath
	}
	dirs = append(dirs, skills.SearchDirsFor(cfgPath, ws)...)
	return dirs
}

func (rt *Runtime) buildFactory() (sessionfactory.Factory, error) {
	dinoCfg := buildSessionFactoryConfig(rt.Config, rt.workspaceDir(), rt.skillRoots())
	dinoCfg.ToolPipeline.Executor = rt.toolExecutor()
	opts := []sessionfactory.Option{
		sessionfactory.WithMemoryProvider(rt.routing),
		sessionfactory.WithSessionToolPolicy(func(string) *sessionfactory.SessionToolPolicy {
			return rt.currentToolPolicy()
		}),
		sessionfactory.WithSessionTools(rt.sessionTools),
		sessionfactory.WithSessionSystemPrompt(func(string) (string, bool) {
			return prompt.Build(""), true
		}),
		sessionfactory.WithCommandPolicy(rt.bridge),
		sessionfactory.WithUIBridge(rt.bridge),
	}
	if rt.extMgr != nil && rt.extMgr.Registry() != nil {
		opts = append(opts, sessionfactory.WithExtensionRegistry(rt.extMgr.Registry()))
	}
	f, err := sessionfactory.New(dinoCfg, opts...)
	if err != nil {
		return nil, err
	}
	rt.installSubagents(f)
	return f, nil
}

func (rt *Runtime) installSubagents(f sessionfactory.Factory) {
	hostFactory, ok := any(f).(sessionagent.SubagentManagerFactory)
	if !ok {
		return
	}
	backend, err := sessionagent.NewReadonlyBackend(hostFactory, readonlySubagentTools, 0)
	if err != nil {
		return
	}
	sa, err := cortexsubagent.New(cortexsubagent.Config{
		Backend:                 backend,
		ReadonlyTools:           readonlySubagentTools,
		MaxConcurrentPerSession: subagentMaxConcurrentPerSession,
		TaskTimeout:             subagentTaskTimeout,
		SessionContext: func(string) context.Context {
			return store.WithSessionID(rt.baseContext(), rt.ActiveSessionID())
		},
		ToolName:  subagentDelegateToolName,
		ExtraHint: prompt.SubagentHint(),
	})
	if err != nil {
		return
	}
	rt.hub = newSubagentHub(rt, sa)
	rt.Toolbox.Subagents = rt.hub
}

func (rt *Runtime) baseContext() context.Context {
	if rt == nil {
		return context.Background()
	}
	if rt.baseCtx != nil {
		return rt.baseCtx
	}
	return context.Background()
}

func (rt *Runtime) rebuildFactory() error {
	if strings.TrimSpace(rt.Config.Model) == "" {
		// No model yet (fresh install): the runtime stays usable so the TUI / web console can
		// configure the LLM interactively. The factory is built lazily on the first turn.
		return nil
	}
	f, err := rt.buildFactory()
	if err != nil {
		return err
	}
	rt.mu.Lock()
	old := rt.factory
	rt.factory = f
	rt.cortexSession = nil
	rt.sessionExtraCache = ""
	rt.mu.Unlock()
	if old != nil {
		old.CloseAll()
		_ = old.Shutdown(context.Background())
	}
	return nil
}

// ActiveSessionID returns the current session ID.
func (rt *Runtime) ActiveSessionID() string {
	if rt == nil {
		return ""
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.sessionID != "" {
		return rt.sessionID
	}
	if rt.SessionLog != nil {
		return rt.SessionLog.ID()
	}
	return ""
}

// setActiveSessionID points the runtime at another session. The cached
// checklist belongs to the previous session, so it is dropped.
func (rt *Runtime) setActiveSessionID(id string) {
	rt.mu.Lock()
	rt.sessionID = id
	rt.todoCache = todoCacheEntry{}
	rt.mu.Unlock()
}

// closeActiveSession discards the cortex session object (history stays in the session file) so the next turn
// recreates it with the current role/model/prompt.
// cancelActiveTurn interrupts the in-flight turn of the active session.
func (rt *Runtime) cancelActiveTurn() {
	rt.mu.Lock()
	sess := rt.cortexSession
	rt.mu.Unlock()
	if sess != nil {
		sess.CancelCurrentTurn()
	}
}

func (rt *Runtime) closeActiveSession() {
	rt.mu.Lock()
	f := rt.factory
	sid := rt.sessionID
	rt.cortexSession = nil
	// The session-level system prompt is rebuilt on the next CreateSession, so
	// drop the cached copy with the session it belonged to.
	rt.sessionExtraCache = ""
	rt.mu.Unlock()
	if f != nil && sid != "" {
		f.CloseSession(sid)
	}
	if rt.hub != nil {
		rt.hub.closeSession(sid)
	}
}

func (rt *Runtime) ensureSession() (*cortexsession.Session, error) {
	rt.mu.Lock()
	f := rt.factory
	sess := rt.cortexSession
	sid := rt.sessionID
	rt.mu.Unlock()
	if f == nil {
		if err := rt.rebuildFactory(); err != nil {
			return nil, err
		}
		rt.mu.Lock()
		f = rt.factory
		rt.mu.Unlock()
		if f == nil {
			// rebuildFactory is a no-op while no model is configured (fresh install).
			return nil, errors.New("no model configured: run /setup in the TUI or set model in config.toml")
		}
	}
	if sid == "" {
		if rt.SessionLog != nil {
			sid = rt.SessionLog.ID()
		} else if newID, err := store.NewSessionFile(rt.Store.Dir); err == nil {
			sid = newID
		} else {
			sid = "default"
		}
		rt.setActiveSessionID(sid)
	}
	if sess != nil && sess.ID() == sid {
		return sess, nil
	}
	if existing := f.GetSession(sid); existing != nil {
		rt.mu.Lock()
		rt.cortexSession = existing
		rt.mu.Unlock()
		return existing, nil
	}
	ctx := store.WithSessionID(rt.baseContext(), sid)
	created, err := f.CreateSession(ctx, sid,
		cortexsession.WithExtraSystemPrompt(rt.sessionExtra()),
		// The default output channel holds only 10 events and emit drops events
		// once it is full (after a 5s block). Thinking deltas arrive far more
		// frequently than body chunks, so a small buffer would start losing
		// assistant_delta frames too once thinking is forwarded to the UI.
		cortexsession.WithOutputBufferSize(sessionOutputBufferSize),
		// 0 = no timeout while waiting for the user to answer; the wait is still
		// interrupted by turn cancellation (user interrupt / session close).
		cortexsession.WithQuestionBlocking(true, 0),
	)
	if err != nil {
		return nil, err
	}
	rt.mu.Lock()
	rt.cortexSession = created
	rt.mu.Unlock()
	return created, nil
}

// sessionExtra returns the session-level system prompt appended after the
// factory-level base prompt.
//
// It is computed once per session and cached until closeActiveSession, because
// the system prompt is the prefix providers cache on: rebuilding it with
// per-turn content (rules re-read from disk, plan state, background-task inbox)
// would change the prefix bytes and throw away the prompt cache on every
// rebuild. Per-turn state belongs in user messages, not here.
func (rt *Runtime) sessionExtra() string {
	rt.mu.Lock()
	if cached := rt.sessionExtraCache; cached != "" {
		rt.mu.Unlock()
		return cached
	}
	rt.mu.Unlock()

	roleName, rolePrompt := rt.activeRoleName(), ""
	var roleSkills []string
	if r, ok := rt.ActiveRoleInfo(); ok {
		roleName = r.Name
		rolePrompt = r.Prompt
		roleSkills = r.Skills
	}
	planCtx := ""
	if rt.Goal != nil {
		planCtx = rt.Goal.RenderPlanContext()
	}
	extra := prompt.SessionExtra(roleName, rolePrompt, roleSkills, rt.RulesPrompt(), rt.PlanMode(), planCtx)

	rt.mu.Lock()
	rt.sessionExtraCache = extra
	rt.mu.Unlock()
	return extra
}

func (rt *Runtime) afterGoalUpdate(state *GoalState) {
	if state == nil {
		return
	}
	if rt.Agent != nil {
		rt.Agent.emit(Event{Type: "plan", Content: state.FormatMarkdown()})
	}
	if rt.PlanMode() && state.Status == "awaiting_approval" {
		rt.mu.Lock()
		rt.planStopped = true
		sess := rt.cortexSession
		rt.mu.Unlock()
		if sess != nil {
			sess.CancelCurrentTurn()
		}
	}
	if state.Status == "awaiting_approval" {
		rt.NotifyHook(context.Background(), HooksPlanAwaitingApproval, map[string]any{
			"goal": state.Goal, "status": state.Status, "plan": state.FormatMarkdown(),
		})
	}
	if state.Status == "completed" {
		rt.NotifyHook(context.Background(), HooksGoalCompleted, map[string]any{
			"goal": state.Goal, "status": state.Status, "plan": state.FormatMarkdown(),
		})
	}
}

func (rt *Runtime) consumePlanStopped() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	v := rt.planStopped
	rt.planStopped = false
	return v
}

// AuditSession returns the current audit session ID.
func (rt *Runtime) AuditSession() string {
	if rt == nil || rt.Toolbox == nil {
		return ""
	}
	return rt.Toolbox.AuditSession
}

func (rt *Runtime) logAudit(e audit.AuditEntry) {
	if rt == nil || rt.Audit == nil {
		return
	}
	if e.Session == "" {
		e.Session = rt.AuditSession()
	}
	if e.Role == "" {
		e.Role = rt.activeRoleName()
	}
	rt.Audit.Log(e)
}

// ---------- permission profile ----------

// SetApprover replaces the approver of this runtime. It is meant for unattended callers
// (scheduled tasks) and must never be called on the host runtime: interactive approvals
// would silently stop prompting.
//
// The approver lives in two places — rt.approver and rt.Toolbox.Approver — and the approval
// bridge reads the Toolbox copy (buildBridge: Host.Approver returns rt.Toolbox.Approver), so
// both must be updated or the replacement has no effect.
func (rt *Runtime) SetApprover(a policy.Approver) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.approver = a
	if rt.Toolbox != nil {
		rt.Toolbox.Approver = a
	}
}

// SetAutomated marks this runtime as an unattended/automated run (scheduled
// task, batch job). Conversational guards apply only when Automated() is false.
func (rt *Runtime) SetAutomated(v bool) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.automated = v
	rt.mu.Unlock()
}

// Automated reports whether this runtime is an unattended/automated run.
func (rt *Runtime) Automated() bool {
	if rt == nil {
		return false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.automated
}

func (rt *Runtime) SkillDirs() []string { return rt.skillRoots() }
