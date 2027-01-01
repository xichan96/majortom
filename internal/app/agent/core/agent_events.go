package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/question"
	cortexsession "github.com/xichan96/cortex/session"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
)

// showThinking reports whether the thinking stream should be forwarded to the UI.
// show_thinking defaults to true; an automated (unattended) run has no viewer, so it
// stays off there even when the config leaves the default on.
func (rt *Runtime) showThinking() bool {
	if rt == nil {
		return false
	}
	if rt.Automated() {
		return false
	}
	return rt.Config.ShowThinking
}

// handleEvent processes one cortex session event and reports whether it ends the turn.
func (a *Agent) handleEvent(ctx context.Context, rt *Runtime, sess *cortexsession.Session, ev *cortexsession.Event, assistant *strings.Builder, assistantEmitted *int, st *turnState) bool {
	if ev == nil {
		return false
	}
	if st == nil {
		st = &turnState{}
	}
	turn := rt.currentTurn()
	var evStart time.Time
	var wait time.Duration
	if turn != nil {
		evStart = time.Now()
		defer func() {
			d := time.Since(evStart) - wait
			if d < 0 {
				d = 0
			}
			turn.AddEventHandler(d)
		}()
	}
	switch ev.Type {
	case cortexsession.EventTypeMessage:
		if ev.Source == cortexsession.EventSourceUser || ev.Source == cortexsession.EventSourceSubagent {
			return false
		}
		if ev.Content == "" {
			return false
		}
		assistant.WriteString(ev.Content)
		rt.appendLiveTurnText(ev.Content)
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteAssistantChunk(time.Now())
		}
		a.emit(Event{Type: "assistant_delta", Content: ev.Content})
	case cortexsession.EventTypeThinking:
		// The thinking stream is the first model output frame of the turn, so TTFT must be recorded;
		// also remember whether the model produced only thinking. The text itself is forwarded to the
		// UI as a separate event kind so it never mixes into the assistant body.
		if ev.Content != "" {
			st.sawThinking = true
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteLLMEvent(time.Now())
			}
			// Keep the reasoning text so it can be persisted with the assistant message and
			// indexed for search; the UI still receives it as its own event kind.
			st.thinking.WriteString(ev.Content)
			// show_thinking is a display-only switch: persistence and search indexing above
			// are unconditional, only the forwarded event is gated.
			if rt.showThinking() {
				a.emit(Event{Type: "thinking_delta", Content: ev.Content})
			}
		}
	case cortexsession.EventTypeToolInputDelta:
		// Streaming tool-argument deltas are model output frames (tool_use arguments) too, so they count toward TTFT
		// and signal that a new model request has really begun.
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolInputDelta(time.Now())
		}
	case cortexsession.EventTypeSteer:
		// Mid-turn injected messages (progress-monitor/loop-guard warnings and
		// background task/shell notifications) are surfaced as UI notices.
		if strings.TrimSpace(ev.Content) != "" {
			a.emit(Event{Type: "notice", Content: ev.Content})
		}
	case cortexsession.EventTypeToolCall, cortexsession.EventTypeToolStart:
		if ev.ToolName == "" {
			return false
		}
		a.flushAssistantSegment(assistant, assistantEmitted)
		summary := summarizeToolInput(ev.ToolName, ev.ToolInput)
		if ev.ToolCallID != "" {
			if st.seenToolCalls[ev.ToolCallID] {
				if summary != "" && !strings.HasSuffix(summary, "(})") {
					st.pendingSummaries[ev.ToolCallID] = summary
				}
				return false
			}
			st.seenToolCalls[ev.ToolCallID] = true
			st.toolCalls++
			st.pendingSummaries[ev.ToolCallID] = summary
		}
		now := time.Now()
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolCall(ev.ToolCallID, ev.ToolName, now)
		}
		a.emit(Event{Type: "tool_call", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, ToolInput: toolArgsForUI(ev.ToolInput)})
		rt.writeSessionLog("tool call", summary)
	case cortexsession.EventTypeToolResult:
		content := formatToolOutput(ev.ToolOutput)
		summary := st.pendingSummaries[ev.ToolCallID]
		delete(st.pendingSummaries, ev.ToolCallID)
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolResult(ev.ToolCallID, ev.ToolName, false, time.Now())
		}
		a.emit(Event{Type: "tool_result", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, Content: content})
		rt.writeSessionLog("tool result", fmt.Sprintf("%s\n\n%s", ev.ToolName, content))
		if rt.Hooks != nil {
			start := time.Now()
			_ = rt.Hooks.Run(context.Background(), HooksAfterTool, map[string]any{
				"tool": ev.ToolName, "result": clipUTF8(content, 3000),
			})
			if tr := rt.currentTurn(); tr != nil {
				tr.AddHook(time.Since(start))
			}
		}
		rt.logAudit(audit.AuditEntry{Event: "tool", Tool: ev.ToolName, Decision: "ok", Detail: clipUTF8(content, 500)})
	case cortexsession.EventTypeQuestion:
		a.flushAssistantSegment(assistant, assistantEmitted)
		qStart := time.Now()
		a.handleQuestion(ctx, rt, sess, ev, st.askedQuestions)
		if turn != nil {
			d := time.Since(qStart)
			wait += d
			turn.AddQuestionWait(d)
		}
	case cortexsession.EventTypeLLMUsage:
		// Per-request usage detail (cortex emits it after the response stream ends and before tool events);
		// only used to attribute tokens to the current LLM span, not added to the cumulative usage tracker.
		if ev.Usage != nil {
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteLLMUsage(time.Now(), ev.Usage.PromptTokens, ev.Usage.CompletionTokens, ev.Usage.CachedTokens)
			}
		}
	case cortexsession.EventTypeTokenUsage:
		if ev.Usage != nil {
			st.completionTokens = ev.Usage.CompletionTokens
			if a.usage != nil {
				a.usage.Add(*ev.Usage)
				a.syncUsage()
			}
			if tr := rt.currentTurn(); tr != nil {
				tr.SetUsage(ev.Usage.PromptTokens, ev.Usage.CompletionTokens, ev.Usage.CachedTokens)
			}
		}
	case cortexsession.EventTypeCompaction:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if tr := rt.currentTurn(); tr != nil {
			tr.AddCompaction()
		}
		if ev.Compaction != nil {
			a.emit(Event{Type: "notice", Content: fmt.Sprintf("Context was auto-compacted (%d entries compacted, %d kept).", ev.Compaction.Compacted, ev.Compaction.Kept)})
		}
	case cortexsession.EventTypePlan:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if rt.Goal != nil {
			if st := rt.Goal.Snapshot(); st != nil {
				a.emit(Event{Type: "plan", Content: st.FormatMarkdown()})
			}
		}
	case cortexsession.EventTypeError:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if ev.ToolCallID != "" {
			summary := st.pendingSummaries[ev.ToolCallID]
			delete(st.pendingSummaries, ev.ToolCallID)
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteToolResult(ev.ToolCallID, ev.ToolName, true, time.Now())
			}
			a.emit(Event{Type: "tool_result", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, Content: ev.Content + ev.Error, IsError: true})
			rt.logAudit(audit.AuditEntry{Event: "tool", Tool: ev.ToolName, Decision: "error", Detail: ev.Content + ev.Error, Error: true})
			if rt.Hooks != nil {
				start := time.Now()
				_ = rt.Hooks.Run(context.Background(), HooksAfterTool, map[string]any{
					"tool": ev.ToolName, "result": clipUTF8(ev.Content+ev.Error, 3000), "is_error": true,
				})
				if tr := rt.currentTurn(); tr != nil {
					tr.AddHook(time.Since(start))
				}
			}
			return false
		}
		msg := strings.TrimSpace(ev.Error)
		if msg == "" {
			msg = strings.TrimSpace(ev.Content)
		}
		if msg == "" {
			msg = "model call failed"
		}
		st.runErr = errors.New(msg)
		return true
	case cortexsession.EventTypeDone:
		if tr := rt.currentTurn(); tr != nil {
			tr.EndLLM(time.Now(), "ok")
		}
		st.stopCause = ev.StopCause
		switch ev.StopCause {
		case "doom_loop":
			st.runErr = errors.New("Turn stopped: a repeated tool call was detected (loop guard). Adjust the approach or split the task and retry.")
		case "max_iterations":
			steps := 0
			if rt != nil {
				steps = rt.Config.MaxSteps
			}
			if steps > 0 {
				st.runErr = fmt.Errorf("Turn stopped: max steps reached (max_steps=%d). Raise max_steps (0 = unlimited) in the config or split the task and retry.", steps)
			} else {
				st.runErr = errors.New("Turn stopped: max steps reached. Raise max_steps (0 = unlimited) in the config or split the task and retry.")
			}
		case "context_window":
			st.runErr = errors.New("Turn stopped: the context window is full. Compact the context or start a new session and retry.")
		case "length":
			// cortex passes through this stop reason when the model is cut off at the output token limit
			// (stop_reason=length); a truncated response may have no body text, or a truncated tool call.
			if strings.TrimSpace(assistant.String()) == "" {
				st.runErr = fmt.Errorf("Reply truncated: the model hit the output limit (max_tokens=%d) without producing body text. Raise max_tokens in config.toml (or max_output in [[models]]) and retry.", a.effectiveMaxOutput())
			} else {
				st.runErr = fmt.Errorf("Reply truncated at the output limit (max_tokens=%d); the content may be incomplete and tool calls in the truncated message were not executed. Raise max_tokens and retry, or send \"continue\" to let the model keep writing.", a.effectiveMaxOutput())
			}
		default:
			if ev.StopCause != "" {
				st.runErr = fmt.Errorf("Turn ended early: %s", ev.StopCause)
			}
		}
		// No error and no stop cause, yet the turn produced no assistant text at all: the model gave no body.
		// Distinguish the real causes (context too long, output limit truncation, thinking only, no wrap-up after tools)
		// so a blanket "empty reply" message does not mislead troubleshooting.
		if st.runErr == nil && strings.TrimSpace(assistant.String()) == "" {
			st.runErr = a.emptyReplyError(st)
		}
		return true
	}
	return false
}

func (a *Agent) handleQuestion(ctx context.Context, rt *Runtime, sess *cortexsession.Session, ev *cortexsession.Event, asked map[string]bool) {
	if ev.QuestionPending && ev.QuestionID != "" && asked[ev.QuestionID] {
		return
	}
	req := QuestionRequest{}
	for _, q := range ev.Questions {
		item := QuestionItem{ID: q.ID, Header: q.Header, Question: q.Question,
			MultiSelect: q.MultiSelect, IsSecret: q.IsSecret}
		for _, opt := range q.Options {
			item.Options = append(item.Options, QuestionOption{Label: opt.Label, Description: opt.Description, Preview: opt.Preview})
		}
		req.Questions = append(req.Questions, item)
	}
	if len(req.Questions) == 0 && strings.TrimSpace(ev.Question) != "" {
		req.Questions = append(req.Questions, QuestionItem{ID: question.LegacyQuestionID, Header: "question", Question: ev.Question})
	}
	if len(req.Questions) == 0 {
		return
	}
	rt.NotifyHook(ctx, HooksQuestionWaiting, map[string]any{
		"question_id": ev.QuestionID, "count": len(req.Questions), "first": req.Questions[0].Question,
	})
	answers := map[string]string{}
	if rt.Toolbox != nil && rt.Toolbox.Questioner != nil {
		if got, err := rt.Toolbox.Questioner.Ask(ctx, req); err == nil && got != nil {
			answers = got
		}
	}
	if ev.QuestionPending && ev.QuestionID != "" {
		asked[ev.QuestionID] = true
		multi := make(map[string][]string, len(answers))
		for k, v := range answers {
			parts := []string{}
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					parts = append(parts, p)
				}
			}
			if len(parts) == 0 && strings.TrimSpace(v) != "" {
				parts = []string{strings.TrimSpace(v)}
			}
			multi[k] = parts
		}
		_ = sess.AnswerQuestionWithData(ev.QuestionID, multi)
		return
	}
	// Legacy sentinel mode: the answer is injected as the next turn's input.
	if len(answers) > 0 && ev.ToolCallID != "" {
		raw, _ := json.Marshal(answers)
		_ = sess.AnswerQuestion(ev.ToolCallID, string(raw))
	}
}
