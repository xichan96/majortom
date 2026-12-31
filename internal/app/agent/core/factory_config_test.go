package core

import (
	"context"
	"strings"
	"testing"

	cortexsession "github.com/xichan96/cortex/session"
)

func TestFactoryConfigCarriesModelMaxOutput(t *testing.T) {
	cfg := Config{Provider: "openai", Model: "gpt-4o"}
	got := buildSessionFactoryConfig(cfg, t.TempDir(), nil)
	if got.MaxTokens != 16384 {
		t.Fatalf("MaxTokens = %d, want builtin gpt-4o max output 16384", got.MaxTokens)
	}

	custom := Config{Provider: "anthropic", Model: "ali-dsflash", MaxTokens: 20000}
	got = buildSessionFactoryConfig(custom, t.TempDir(), nil)
	if got.MaxTokens != 20000 {
		t.Fatalf("MaxTokens = %d, want config override 20000", got.MaxTokens)
	}

	def := Config{Provider: "anthropic", Model: "ali-dsflash"}
	got = buildSessionFactoryConfig(def, t.TempDir(), nil)
	if got.MaxTokens != defaultMaxOutputTokens {
		t.Fatalf("MaxTokens = %d, want default %d", got.MaxTokens, defaultMaxOutputTokens)
	}

	def.ReasoningEffort = "high"
	got = buildSessionFactoryConfig(def, t.TempDir(), nil)
	if got.ThinkingLevel != "high" {
		t.Fatalf("ThinkingLevel = %q, want high", got.ThinkingLevel)
	}

	// "off" must reach cortex as an explicit level so the Anthropic provider
	// sends thinking:{type:"disabled"} instead of omitting the field (gateways
	// default to long hidden reasoning when it is absent).
	def.ReasoningEffort = "off"
	got = buildSessionFactoryConfig(def, t.TempDir(), nil)
	if got.ThinkingLevel != "off" {
		t.Fatalf("ThinkingLevel = %q, want off", got.ThinkingLevel)
	}
}

func TestQuestionToolHasNoTimeout(t *testing.T) {
	got := buildSessionFactoryConfig(Config{Provider: "openai", Model: "gpt-4o"}, t.TempDir(), nil)
	if got.ApprovalTimeout != 0 {
		t.Fatalf("ApprovalTimeout = %v, want 0 (no timeout)", got.ApprovalTimeout)
	}
	timeout, ok := got.ToolTimeouts["question"]
	if !ok {
		t.Fatal("question tool timeout is not configured; it would inherit the default tool timeout")
	}
	if timeout != 0 {
		t.Fatalf("question tool timeout = %v, want 0 (no timeout)", timeout)
	}
}

func TestEmptyReplyErrorClassification(t *testing.T) {
	a := &Agent{
		rt:        &Runtime{Config: Config{Provider: "anthropic", Model: "ali-dsflash"}},
		MaxOutput: 8192,
	}

	cases := []struct {
		name string
		st   *turnState
		want string
	}{
		{
			name: "thinking only",
			st:   &turnState{sawThinking: true, completionTokens: 4096},
			want: "produced only thinking",
		},
		{
			name: "thinking truncated at max tokens",
			st:   &turnState{sawThinking: true, completionTokens: 8192},
			want: "max_tokens=8192",
		},
		{
			name: "truncated without thinking",
			st:   &turnState{completionTokens: 8192},
			want: "hit the output limit (max_tokens=8192)",
		},
		{
			name: "tools ran but no final text",
			st:   &turnState{toolCalls: 3},
			want: "3 tool calls",
		},
		{
			name: "truly empty",
			st:   &turnState{},
			want: "returned an empty reply",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := a.emptyReplyError(tc.st)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestDoneStopCauseLengthReportsTruncation(t *testing.T) {
	a := &Agent{
		rt:        &Runtime{Config: Config{Provider: "anthropic", Model: "ali-dsflash"}},
		MaxOutput: 131072,
	}
	// StopCause uses the engine's AgentStopCause value, "length".
	ev := &cortexsession.Event{Type: cortexsession.EventTypeDone, StopCause: "length"}

	var empty strings.Builder
	emitted := 0
	st := &turnState{askedQuestions: map[string]bool{}, seenToolCalls: map[string]bool{}, pendingSummaries: map[string]string{}}
	if !a.handleEvent(context.Background(), a.rt, nil, ev, &empty, &emitted, st) {
		t.Fatal("done event should terminate the turn")
	}
	if st.runErr == nil || !strings.Contains(st.runErr.Error(), "max_tokens=131072") || !strings.Contains(st.runErr.Error(), "without producing body text") {
		t.Fatalf("empty truncated reply error = %v", st.runErr)
	}

	var partial strings.Builder
	partial.WriteString("partial answer")
	emitted = 0
	st2 := &turnState{askedQuestions: map[string]bool{}, seenToolCalls: map[string]bool{}, pendingSummaries: map[string]string{}}
	a.handleEvent(context.Background(), a.rt, nil, ev, &partial, &emitted, st2)
	if st2.runErr == nil || !strings.Contains(st2.runErr.Error(), "truncated") || !strings.Contains(st2.runErr.Error(), "tool calls in the truncated message were not executed") {
		t.Fatalf("partial truncated reply error = %v", st2.runErr)
	}
}

func TestFactoryConfigPassesUnlimitedMaxIterations(t *testing.T) {
	unlimited := Config{Provider: "openai", Model: "gpt-4o", MaxSteps: 0}
	if got := buildSessionFactoryConfig(unlimited, t.TempDir(), nil); got.MaxIterations != 0 {
		t.Fatalf("MaxIterations = %d, want 0 (cortex unlimited)", got.MaxIterations)
	}
	limited := Config{Provider: "openai", Model: "gpt-4o", MaxSteps: 24}
	if got := buildSessionFactoryConfig(limited, t.TempDir(), nil); got.MaxIterations != 24 {
		t.Fatalf("MaxIterations = %d, want 24", got.MaxIterations)
	}
}

func TestMaxIterationsStopCauseMessageMentionsUnlimited(t *testing.T) {
	a := &Agent{rt: &Runtime{Config: Config{Provider: "openai", Model: "gpt-4o", MaxSteps: 100}}}
	var assistant strings.Builder
	emitted := 0
	st := &turnState{askedQuestions: map[string]bool{}, seenToolCalls: map[string]bool{}, pendingSummaries: map[string]string{}}
	ev := &cortexsession.Event{Type: cortexsession.EventTypeDone, StopCause: "max_iterations"}
	if !a.handleEvent(context.Background(), a.rt, nil, ev, &assistant, &emitted, st) {
		t.Fatal("done event should terminate the turn")
	}
	if st.runErr == nil || !strings.Contains(st.runErr.Error(), "max_steps=100") || !strings.Contains(st.runErr.Error(), "0 = unlimited") {
		t.Fatalf("max iterations error = %v", st.runErr)
	}
}

// TestFactoryConfigPassesFsObservationPolicy guards the read-before-write
// wiring: the config switch must reach cortex's ToolConfig, and defaulting to
// true must be visible on a config built from defaults.
func TestFactoryConfigPassesFsObservationPolicy(t *testing.T) {
	on := Config{Provider: "openai", Model: "gpt-4o", FsObservationPolicy: true}
	if got := buildSessionFactoryConfig(on, t.TempDir(), nil); !got.Tools.FsObservationPolicy {
		t.Fatal("Tools.FsObservationPolicy = false, want true when enabled in config")
	}
	off := Config{Provider: "openai", Model: "gpt-4o"}
	if got := buildSessionFactoryConfig(off, t.TempDir(), nil); got.Tools.FsObservationPolicy {
		t.Fatal("Tools.FsObservationPolicy = true, want false when disabled in config")
	}
}
