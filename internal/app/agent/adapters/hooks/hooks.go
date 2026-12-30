package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// HookResult is the JSON directive a hook may return on stdout.
type HookResult struct {
	Block  bool   `json:"block,omitempty"`
	Allow  *bool  `json:"allow,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// HookRunner runs the configured lifecycle hooks.
type HookRunner struct {
	hooks     []config.HookConfig
	workspace string
	audit     *audit.AuditLogger
}

func NewHookRunner(hooks []config.HookConfig, workspace string, audit *audit.AuditLogger) *HookRunner {
	var valid []config.HookConfig
	for _, h := range hooks {
		h.Name = strings.TrimSpace(h.Name)
		h.Event = strings.ToLower(strings.TrimSpace(h.Event))
		h.Command = strings.TrimSpace(h.Command)
		if h.Command == "" || h.Event == "" {
			continue
		}
		if h.Name == "" {
			h.Name = h.Event
		}
		if h.TimeoutSeconds <= 0 {
			h.TimeoutSeconds = 10
		}
		valid = append(valid, h)
	}
	if len(valid) == 0 {
		return nil
	}
	return &HookRunner{hooks: valid, workspace: workspace, audit: audit}
}

const (
	HookBeforeTool     = "before_tool"
	HookAfterTool      = "after_tool"
	HookBeforeApproval = "before_approval"
	HookSessionStart   = "session_start"
	HookSessionEnd     = "session_end"

	// Notification (observability) events. They fire after the state change has
	// already happened and never influence the flow: their stdout directives
	// (block / allow) are ignored, fail_closed is ignored, and they run
	// asynchronously so a slow script cannot delay the turn.
	HookTurnStart            = "turn_start"
	HookTurnEnd              = "turn_end"
	HookTurnError            = "turn_error"
	HookApprovalWaiting      = "approval_waiting"
	HookPlanAwaitingApproval = "plan_awaiting_approval"
	HookGoalCompleted        = "goal_completed"
	HookQuestionWaiting      = "question_waiting"
)

// notificationEvents are the events whose result is discarded.
var notificationEvents = map[string]bool{
	HookTurnStart:            true,
	HookTurnEnd:              true,
	HookTurnError:            true,
	HookApprovalWaiting:      true,
	HookPlanAwaitingApproval: true,
	HookGoalCompleted:        true,
	HookQuestionWaiting:      true,
	HookSessionStart:         true,
	HookSessionEnd:           true,
}

// IsNotificationEvent reports whether an event is notification-only (its
// block/allow directives and fail_closed are ignored).
func IsNotificationEvent(event string) bool {
	return notificationEvents[strings.ToLower(strings.TrimSpace(event))]
}

// Notify fires a notification event in the background. It returns immediately;
// the hook's stdout directives and exit status are ignored (a failure is only
// audited). Use this for lifecycle nodes that must not block the turn.
func (h *HookRunner) Notify(ctx context.Context, event string, payload map[string]any) {
	if h == nil {
		return
	}
	if !h.hasEvent(event) {
		return
	}
	data := make(map[string]any, len(payload))
	for k, v := range payload {
		data[k] = v
	}
	go func() {
		// Detach from the caller's cancellation so an aborted turn still lets the
		// notification script finish (it has its own per-hook timeout).
		_ = h.run(context.WithoutCancel(ctx), event, data)
	}()
}

// hasEvent reports whether any configured hook listens for event.
func (h *HookRunner) hasEvent(event string) bool {
	event = strings.ToLower(strings.TrimSpace(event))
	for _, hk := range h.hooks {
		if hk.Event == event {
			return true
		}
	}
	return false
}

func (h *HookRunner) Run(ctx context.Context, event string, payload map[string]any) HookResult {
	if h == nil {
		return HookResult{}
	}
	return h.run(ctx, event, payload)
}

func (h *HookRunner) run(ctx context.Context, event string, payload map[string]any) HookResult {
	if h == nil {
		return HookResult{}
	}
	event = strings.ToLower(strings.TrimSpace(event))
	notify := IsNotificationEvent(event)
	var allowed *bool
	for _, hk := range h.hooks {
		if hk.Event != event {
			continue
		}
		data := map[string]any{}
		for k, v := range payload {
			data[k] = v
		}
		data["event"] = event
		data["hook"] = hk.Name
		raw, _ := json.Marshal(data)
		timeout := time.Duration(hk.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(cctx, "sh", "-c", hk.Command)
		if h.workspace != "" {
			cmd.Dir = h.workspace
		}
		cmd.Stdin = bytes.NewReader(raw)
		env := append(os.Environ(), "MAJORTOM_HOOK_EVENT="+event, "MAJORTOM_HOOK_NAME="+hk.Name)
		// Expose the session id to the hook script as an env var too, so a
		// notification command can route without parsing stdin JSON.
		if sid, ok := data["session_id"].(string); ok && sid != "" {
			env = append(env, "MAJORTOM_HOOK_SESSION_ID="+sid)
		} else if sid, ok := data["session"].(string); ok && sid != "" {
			env = append(env, "MAJORTOM_HOOK_SESSION_ID="+sid)
		}
		cmd.Env = env
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		cancel()

		res := HookResult{}
		stdout := strings.TrimSpace(outBuf.String())
		if stdout != "" && strings.HasPrefix(stdout, "{") {
			_ = json.Unmarshal([]byte(stdout), &res)
		}
		if err != nil {
			reason := strings.TrimSpace(errBuf.String())
			if res.Reason != "" {
				reason = res.Reason
			}
			if reason == "" {
				reason = err.Error()
			}
			reason = fmt.Sprintf("hook %s failed: %s", hk.Name, util.ClipUTF8(reason, 300))
			if h.audit != nil {
				h.audit.Log(audit.AuditEntry{Event: "hook", Detail: event + " " + reason, Error: true})
			}
			if hk.FailClosed && !notify {
				return HookResult{Block: true, Reason: reason}
			}
			continue
		}
		if h.audit != nil {
			h.audit.Log(audit.AuditEntry{Event: "hook", Detail: fmt.Sprintf("%s %s block=%t", event, hk.Name, res.Block)})
		}
		if res.Reason != "" {
			res.Reason = audit.RedactSecrets(res.Reason)
		}
		if notify {
			// Notification hooks are observability only: their directives never
			// change the outcome of the turn.
			continue
		}
		if res.Block || (res.Allow != nil && !*res.Allow) {
			if res.Reason == "" {
				res.Reason = "hook " + hk.Name + " denied"
			}
			return HookResult{Block: true, Reason: res.Reason}
		}
		if res.Allow != nil && *res.Allow {
			v := true
			allowed = &v
		}
	}
	if allowed != nil {
		return HookResult{Allow: allowed}
	}
	return HookResult{}
}
