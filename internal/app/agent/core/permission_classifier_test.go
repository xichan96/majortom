package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/config"
)

func TestParsePermissionClassifierVerdict(t *testing.T) {
	cases := []struct {
		name, content, wantVerdict, wantReason string
		wantErr                                bool
	}{
		{"allow", `{"verdict":"allow","reason":"routine build"}`, "allow", "routine build", false},
		{"fenced", "Here is my verdict:\n```json\n{\"verdict\":\"DENY\",\"reason\":\"deletes root\"}\n```", "deny", "deletes root", false},
		{"ask", `{"verdict":"ask","reason":"outside workspace"}`, "ask", "outside workspace", false},
		{"bad verdict", `{"verdict":"maybe","reason":"x"}`, "", "", true},
		{"no json", `allow`, "", "", true},
		{"broken json", `{"verdict":`, "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, r, err := parsePermissionClassifierVerdict(tc.content)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got verdict=%q reason=%q", v, r)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v != tc.wantVerdict || r != tc.wantReason {
				t.Fatalf("got (%q,%q), want (%q,%q)", v, r, tc.wantVerdict, tc.wantReason)
			}
		})
	}
}

func newClassifierTestRuntime(t *testing.T, srvURL string, classifier bool) *Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: srvURL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "auto", PermissionProfile: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir,
		CompressThreshold: 100000, PermissionClassifier: classifier,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestPermissionClassifierRuntimeWiringAndCache(t *testing.T) {
	var classifyCalls int32
	reply := `{"verdict":"allow","reason":"routine command"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		isClassifier := false
		for _, m := range req.Messages {
			if m.Role == "system" && strings.Contains(m.Content, "permission classifier for an autonomous coding agent") {
				isClassifier = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if !isClassifier {
			_, _ = io.WriteString(w, contentSSE("ok"))
			return
		}
		atomic.AddInt32(&classifyCalls, 1)
		_, _ = io.WriteString(w, contentSSE(reply))
	}))
	defer srv.Close()

	rt := newClassifierTestRuntime(t, srv.URL, true)
	ctx := context.Background()
	if ok, msg := rt.bridge.AuthorizeShell(ctx, "git commit -m test", rt.Workspace); !ok {
		t.Fatalf("classifier allow should approve: %s", msg)
	}
	if got := atomic.LoadInt32(&classifyCalls); got != 1 {
		t.Fatalf("classifier calls = %d, want 1", got)
	}
	// Same action again must hit the short-lived cache.
	if ok, msg := rt.bridge.AuthorizeShell(ctx, "git commit -m test", rt.Workspace); !ok {
		t.Fatalf("cached classifier allow should approve: %s", msg)
	}
	if got := atomic.LoadInt32(&classifyCalls); got != 1 {
		t.Fatalf("classifier calls after repeat = %d, want 1 (cache)", got)
	}

	// A different command is classified again; deny blocks it.
	reply = `{"verdict":"deny","reason":"dangerous"}`
	if ok, msg := rt.bridge.AuthorizeShell(ctx, "npm publish --access public", rt.Workspace); ok || !strings.Contains(msg, "dangerous") {
		t.Fatalf("classifier deny should block: ok=%v msg=%s", ok, msg)
	}
	if got := atomic.LoadInt32(&classifyCalls); got != 2 {
		t.Fatalf("classifier calls = %d, want 2", got)
	}

	// Invalid classifier reply fails closed.
	reply = "not json"
	if ok, msg := rt.bridge.AuthorizeShell(ctx, "git reset --hard HEAD~1", rt.Workspace); ok || !strings.Contains(msg, "classifier unavailable") {
		t.Fatalf("invalid classifier reply should fail closed: ok=%v msg=%s", ok, msg)
	}

	// Disabled classifier restores legacy auto-approve without an LLM call.
	rt.Config.PermissionClassifier = false
	before := atomic.LoadInt32(&classifyCalls)
	if ok, msg := rt.bridge.AuthorizeShell(ctx, "git tag v1.0.0", rt.Workspace); !ok {
		t.Fatalf("disabled classifier should keep legacy auto-approve: %s", msg)
	}
	if got := atomic.LoadInt32(&classifyCalls); got != before {
		t.Fatalf("disabled classifier was called: %d -> %d", before, got)
	}
}

func TestAutomatedRuntimeStillUsesPermissionClassifier(t *testing.T) {
	var classifyCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&classifyCalls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE(`{"verdict":"deny","reason":"unsafe automated action"}`))
	}))
	defer srv.Close()

	rt := newClassifierTestRuntime(t, srv.URL, true)
	rt.SetAutomated(true)
	if ok, msg := rt.bridge.AuthorizeShell(context.Background(), "npm publish --access public", rt.Workspace); ok || !strings.Contains(msg, "unsafe automated action") {
		t.Fatalf("automated runtime must still classify and block unsafe actions: ok=%v msg=%s", ok, msg)
	}
	if got := atomic.LoadInt32(&classifyCalls); got != 1 {
		t.Fatalf("automated runtime called classifier %d times, want 1", got)
	}
}

func TestClassifierBreakerStopsTurn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE(`{"verdict":"deny","reason":"risky"}`))
	}))
	defer srv.Close()
	rt := newClassifierTestRuntime(t, srv.URL, true)
	dedup := newToolDedupState(rt.Workspace, rt.ActiveSessionID())
	rt.toolDedup.Store(dedup)
	t.Cleanup(func() { rt.toolDedup.Store(nil) })

	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		verdict, _, err := rt.classifyAction(ctx, policy.ActionClassifyRequest{
			Tool: "Bash", Command: fmt.Sprintf("risky-%d", i), Cwd: rt.Workspace, Workspace: rt.Workspace,
		})
		if err != nil || verdict != "deny" {
			t.Fatalf("call %d: verdict=%q err=%v", i, verdict, err)
		}
		if dedup.turnStopReason() != "" {
			t.Fatalf("turn stopped too early on call %d: %s", i, dedup.turnStopReason())
		}
	}
	verdict, reason, err := rt.classifyAction(ctx, policy.ActionClassifyRequest{
		Tool: "Bash", Command: "risky-3", Cwd: rt.Workspace, Workspace: rt.Workspace,
	})
	if err != nil || verdict != "deny" || !strings.Contains(reason, "denied too many") {
		t.Fatalf("third deny should trip breaker: verdict=%q reason=%q err=%v", verdict, reason, err)
	}
	if !strings.Contains(dedup.turnStopReason(), "denied too many") {
		t.Fatalf("stop reason = %q", dedup.turnStopReason())
	}
}

func TestLightweightLLMConfigDisablesThinking(t *testing.T) {
	ccfg := lightweightLLMConfig(config.Config{
		Provider: "anthropic", BaseURL: "http://gateway.local/llm/anthropic/v1", Model: "auto", APIKey: "k",
	}, "auto", 200)
	if ccfg.ThinkingLevel != "off" {
		t.Fatalf("ThinkingLevel = %q, want off", ccfg.ThinkingLevel)
	}
	if ccfg.MaxTokens != 200 || ccfg.Temperature != 0.01 {
		t.Fatalf("MaxTokens=%d Temperature=%v, want 200 / 0.01", ccfg.MaxTokens, ccfg.Temperature)
	}
	if ccfg.Provider.BaseURL != "http://gateway.local/llm/anthropic" {
		t.Fatalf("BaseURL = %q, want trailing /v1 stripped for anthropic", ccfg.Provider.BaseURL)
	}
}

func TestClassifierSendsThinkingDisabledForAnthropic(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		sse := "" +
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"auto\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"verdict\\\":\\\"allow\\\",\\\"reason\\\":\\\"routine\\\"}\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", BaseURL: srv.URL + "/v1", Model: "auto", APIKey: "x",
		ApprovalMode: "auto", PermissionProfile: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir,
		CompressThreshold: 100000, PermissionClassifier: true,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	verdict, reason, err := rt.classifyAction(context.Background(), policy.ActionClassifyRequest{
		Tool: "Bash", Command: "go test ./...", Cwd: rt.Workspace, Workspace: rt.Workspace,
	})
	if err != nil || verdict != "allow" || reason != "routine" {
		t.Fatalf("classifyAction = (%q, %q, %v), want (allow, routine, nil)", verdict, reason, err)
	}
	thinking, ok := gotBody["thinking"].(map[string]any)
	if !ok || thinking["type"] != "disabled" {
		t.Fatalf("request thinking = %#v, want {\"type\":\"disabled\"}; body=%v", gotBody["thinking"], gotBody)
	}
}

// TestClassifierFailurePolicy pins the fail-closed contract of the permission
// classifier: with the default on_error=deny a failure surfaces as an error so
// the approval bridge denies the action, on_error=ask downgrades it to a manual
// confirmation, and three consecutive failures trip the turn breaker.
func TestClassifierFailurePolicy(t *testing.T) {
	cases := []struct {
		name        string
		onError     string
		wantVerdict string
		wantErr     bool
		wantReason  string
	}{
		{name: "default is fail-closed", onError: "", wantErr: true},
		{name: "explicit deny", onError: "deny", wantErr: true},
		{name: "ask downgrades to confirmation", onError: "ask", wantVerdict: policy.ClassifyAsk, wantReason: "manual confirmation required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A 500 makes CreateLLMProvider succeed but the chat call fail,
			// which exercises classifierFailure.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "gateway down", http.StatusInternalServerError)
			}))
			defer srv.Close()

			rt := newClassifierTestRuntime(t, srv.URL, true)
			rt.Config.PermissionClassifierOnError = tc.onError
			verdict, reason, err := rt.classifyAction(context.Background(), policy.ActionClassifyRequest{
				Tool: "Bash", Command: "npm publish --access public", Cwd: rt.Workspace, Workspace: rt.Workspace,
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("classifyAction = (%q, %q, nil), want error (fail-closed)", verdict, reason)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if verdict != tc.wantVerdict || !strings.Contains(reason, tc.wantReason) {
				t.Fatalf("classifyAction = (%q, %q), want (%q, %q)", verdict, reason, tc.wantVerdict, tc.wantReason)
			}
		})
	}
}

// TestClassifierErrorBreakerStopsTurn verifies that repeated classifier
// failures abort the turn instead of burning the step budget.
func TestClassifierErrorBreakerStopsTurn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gateway down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	rt := newClassifierTestRuntime(t, srv.URL, true)
	dedup := newToolDedupState(rt.Workspace, rt.ActiveSessionID())
	rt.toolDedup.Store(dedup)
	t.Cleanup(func() { rt.toolDedup.Store(nil) })

	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		if _, _, err := rt.classifyAction(ctx, policy.ActionClassifyRequest{
			Tool: "Bash", Command: fmt.Sprintf("npm publish --tag t%d", i), Cwd: rt.Workspace, Workspace: rt.Workspace,
		}); err == nil {
			t.Fatalf("call %d: want error", i)
		}
		if dedup.turnStopReason() != "" {
			t.Fatalf("turn stopped too early on call %d: %s", i, dedup.turnStopReason())
		}
	}
	verdict, reason, err := rt.classifyAction(ctx, policy.ActionClassifyRequest{
		Tool: "Bash", Command: "npm publish --tag t3", Cwd: rt.Workspace, Workspace: rt.Workspace,
	})
	if err != nil || verdict != policy.ClassifyDeny || !strings.Contains(reason, "unavailable") {
		t.Fatalf("third failure should trip breaker: verdict=%q reason=%q err=%v", verdict, reason, err)
	}
	if dedup.turnStopOutcome() != TurnOutcomeClassifier {
		t.Fatalf("stop outcome = %q, want %q", dedup.turnStopOutcome(), TurnOutcomeClassifier)
	}
}
