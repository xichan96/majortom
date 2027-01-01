package core

import (
	"context"
	"strings"
	"testing"

	cortexsession "github.com/xichan96/cortex/session"
)

// TestThinkingDeltaIsForwardedAsOwnEventKind proves the reasoning stream reaches
// the UI as its own event kind instead of being swallowed at the host boundary,
// and that it never leaks into the assistant body builder.
func TestThinkingDeltaIsForwardedAsOwnEventKind(t *testing.T) {
	var got []Event
	a := &Agent{rt: &Runtime{Config: Config{Provider: "openai", Model: "gpt-4o", ShowThinking: true}}}
	a.OnEvent = func(ev Event) { got = append(got, ev) }

	var assistant strings.Builder
	emitted := 0
	st := &turnState{askedQuestions: map[string]bool{}, seenToolCalls: map[string]bool{}, pendingSummaries: map[string]string{}}
	ev := &cortexsession.Event{Type: cortexsession.EventTypeThinking, Content: "weighing options"}
	if a.handleEvent(context.Background(), a.rt, nil, ev, &assistant, &emitted, st) {
		t.Fatal("thinking event must not end the turn")
	}
	if !st.sawThinking {
		t.Fatal("sawThinking must be recorded for the empty-reply classifier")
	}
	if assistant.Len() != 0 {
		t.Fatalf("thinking text leaked into the assistant body: %q", assistant.String())
	}
	if len(got) != 1 || got[0].Type != "thinking_delta" || got[0].Content != "weighing options" {
		t.Fatalf("emitted = %#v, want one thinking_delta event", got)
	}

	// An empty thinking frame must not emit an event.
	got = nil
	empty := &cortexsession.Event{Type: cortexsession.EventTypeThinking}
	a.handleEvent(context.Background(), a.rt, nil, empty, &assistant, &emitted, st)
	if len(got) != 0 {
		t.Fatalf("empty thinking frame emitted %#v", got)
	}
}

// TestShowThinkingGatesOnlyTheForwardedEvent proves show_thinking is a display-only
// switch: turning it off stops the thinking_delta event but the reasoning text is still
// recorded for persistence and search indexing, and sawThinking/TTFT still work.
func TestShowThinkingGatesOnlyTheForwardedEvent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		show     bool
		auto     bool
		wantEmit bool
	}{
		{"default on", true, false, true},
		{"explicitly off", false, false, false},
		{"automated run", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &Runtime{Config: Config{Provider: "openai", Model: "gpt-4o", ShowThinking: tc.show}}
			rt.SetAutomated(tc.auto)
			var got []Event
			a := &Agent{rt: rt}
			a.OnEvent = func(ev Event) { got = append(got, ev) }

			var assistant strings.Builder
			emitted := 0
			st := &turnState{askedQuestions: map[string]bool{}, seenToolCalls: map[string]bool{}, pendingSummaries: map[string]string{}}
			ev := &cortexsession.Event{Type: cortexsession.EventTypeThinking, Content: "weighing options"}
			if a.handleEvent(context.Background(), rt, nil, ev, &assistant, &emitted, st) {
				t.Fatal("thinking event must not end the turn")
			}
			if !st.sawThinking {
				t.Fatal("sawThinking must still be recorded when thinking is hidden")
			}
			if st.thinking.String() != "weighing options" {
				t.Fatalf("thinking text must still be captured for persistence, got %q", st.thinking.String())
			}
			if tc.wantEmit {
				if len(got) != 1 || got[0].Type != "thinking_delta" {
					t.Fatalf("emitted = %#v, want one thinking_delta event", got)
				}
				return
			}
			if len(got) != 0 {
				t.Fatalf("emitted = %#v, want no event when thinking is hidden", got)
			}
		})
	}
}

// TestSessionOutputBufferIsNotCortexDefault guards the capacity bump: cortex's
// default output channel holds 10 events and drops once full, which a streaming
// reasoning turn would exhaust immediately.
func TestSessionOutputBufferIsNotCortexDefault(t *testing.T) {
	if sessionOutputBufferSize <= cortexsession.DefaultConfig().OutputBufferSize {
		t.Fatalf("sessionOutputBufferSize = %d, must exceed cortex default %d",
			sessionOutputBufferSize, cortexsession.DefaultConfig().OutputBufferSize)
	}
}
