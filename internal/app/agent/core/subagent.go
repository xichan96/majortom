package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	cortexsubagent "github.com/xichan96/cortex/agent/subagent"
	"github.com/xichan96/cortex/agent/types"
)

type subagentHub struct {
	rt *Runtime
	sa *cortexsubagent.Subagent
}

func newSubagentHub(rt *Runtime, sa *cortexsubagent.Subagent) *subagentHub {
	return &subagentHub{rt: rt, sa: sa}
}

func (h *subagentHub) tool(sessionID string) types.Tool {
	if h == nil || h.sa == nil {
		return nil
	}
	return h.sa.Tool(sessionID)
}

func (h *subagentHub) closeSession(sessionID string) {
	if h != nil && h.sa != nil && sessionID != "" {
		h.sa.CloseSession(sessionID)
	}
}

func (h *subagentHub) close() {
	if h != nil && h.sa != nil {
		h.sa.Close()
	}
}

func (h *subagentHub) sessionID() string {
	if h == nil || h.rt == nil {
		return ""
	}
	return h.rt.ActiveSessionID()
}

func (h *subagentHub) Execute(ctx context.Context, raw json.RawMessage) (string, bool) {
	if h == nil || h.sa == nil {
		return "subagent unavailable", true
	}
	tool := h.sa.Tool(h.sessionID())
	if tool == nil {
		return "subagent unavailable", true
	}
	var input map[string]interface{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil {
			return "arguments are not valid JSON: " + err.Error(), true
		}
	}
	if input == nil {
		input = map[string]interface{}{}
	}
	out, err := tool.Execute(ctx, input)
	if err != nil {
		return err.Error(), true
	}
	if s, ok := out.(string); ok {
		return s, false
	}
	rawOut, _ := json.Marshal(out)
	return string(rawOut), false
}

func (h *subagentHub) Snapshot() []SubagentInfo {
	if h == nil || h.sa == nil {
		return nil
	}
	tasks := h.sa.ListTasks(h.sessionID())
	out := make([]SubagentInfo, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, SubagentInfo{
			TaskID:       t.TaskID,
			TaskName:     t.TaskName,
			Agent:        t.Agent,
			Status:       t.Status,
			Error:        t.Error,
			StartedAtMS:  t.StartedAt,
			UpdatedAtMS:  t.FinishedAt,
			DurationMS:   t.DurationMS,
			ChangedFiles: append([]string(nil), t.Files...),
		})
	}
	return out
}

func (h *subagentHub) Cancel(id string) (string, bool) {
	if h == nil || h.sa == nil {
		return "subagent unavailable", true
	}
	res := h.sa.Tasks().Cancel(h.sessionID(), strings.TrimSpace(id))
	raw, _ := json.Marshal(res)
	status, _ := res["status"].(string)
	isErr := status == "unknown" || status == ""
	return string(raw), isErr
}

func (h *subagentHub) FormatText() string {
	infos := h.Snapshot()
	if len(infos) == 0 {
		return "(no subagent tasks)"
	}
	running := 0
	for _, it := range infos {
		if it.Status == "running" {
			running++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Subagent tasks (running %d / total %d):\n", running, len(infos))
	for _, it := range infos {
		line := fmt.Sprintf("  [%s] %s · %s", it.Status, it.TaskID, it.Agent)
		if it.TaskName != "" {
			line += " · " + it.TaskName
		}
		if it.DurationMS > 0 {
			line += fmt.Sprintf(" · %s", (time.Duration(it.DurationMS) * time.Millisecond).Round(100*time.Millisecond))
		}
		if it.Error != "" {
			line += " — " + it.Error
		}
		b.WriteString(line + "\n")
		if len(it.ChangedFiles) > 0 {
			fmt.Fprintf(&b, "    changed: %s\n", strings.Join(it.ChangedFiles, ", "))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
