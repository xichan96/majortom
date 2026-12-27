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
)

func (h *HookRunner) Run(ctx context.Context, event string, payload map[string]any) HookResult {
	if h == nil {
		return HookResult{}
	}
	event = strings.ToLower(strings.TrimSpace(event))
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
		cmd.Env = append(os.Environ(), "MAJORTOM_HOOK_EVENT="+event, "MAJORTOM_HOOK_NAME="+hk.Name)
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
			if hk.FailClosed {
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
