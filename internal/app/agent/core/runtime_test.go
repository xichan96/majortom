package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cortextypes "github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

func newMockLLM(t *testing.T, reply string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestRuntime(t *testing.T, baseURL string) *Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: strings.TrimRight(baseURL, "/"), Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	rt, err := NewRuntime(Options{
		Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestTurnNotificationHooksCarrySessionID(t *testing.T) {
	llm := newMockLLM(t, "ok")
	dir := t.TempDir()
	marker := filepath.Join(dir, "turn_end.txt")
	cfg := config.Config{
		Provider: "openai", BaseURL: strings.TrimRight(llm.URL, "/") + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		Hooks: []config.HookConfig{{
			Name: "turn-end", Event: "turn_end",
			Command:        "printf '%s' \"$MAJORTOM_HOOK_SESSION_ID\" > " + marker,
			TimeoutSeconds: 5,
		}},
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	sid := rt.ActiveSessionID()
	if sid == "" {
		t.Fatal("empty session id")
	}
	if err := rt.Agent.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			if got := strings.TrimSpace(string(raw)); got != sid {
				t.Fatalf("turn_end hook session id = %q, want %q", got, sid)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("turn_end notification hook did not run")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTurnHistoryAndResume(t *testing.T) {
	llm := newMockLLM(t, "hello from cortex")
	rt := newTestRuntime(t, llm.URL+"/v1")
	sid := rt.ActiveSessionID()
	if sid == "" {
		t.Fatal("empty session id")
	}
	var deltas strings.Builder
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "assistant_delta" {
			deltas.WriteString(ev.Content)
		}
	}
	if err := rt.Agent.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(deltas.String(), "hello from cortex") {
		t.Fatalf("missing streaming delta: %q", deltas.String())
	}
	if len(rt.Agent.History) == 0 {
		t.Fatal("history not synced from session store")
	}
	data, err := store.LoadSession(rt.Store.Dir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Messages) == 0 {
		t.Fatal("session file not persisted")
	}
	foundUser, foundAssist := false, false
	for _, m := range data.Messages {
		if m.Role == "user" && strings.Contains(m.Content, "hello") {
			foundUser = true
		}
		if m.Role == "assistant" && strings.Contains(m.Content, "hello from cortex") {
			foundAssist = true
		}
	}
	if !foundUser || !foundAssist {
		t.Fatalf("unexpected persisted messages: %+v", data.Messages)
	}
	// new session -> list -> resume
	newID, err := NewEmptySession(rt.Store)
	if err != nil || newID == "" {
		t.Fatalf("NewEmptySession: %q %v", newID, err)
	}
	if _, err := rt.ResumeSession(sid); err != nil {
		t.Fatal(err)
	}
	if len(rt.Agent.History) == 0 || rt.ActiveSessionID() != sid {
		t.Fatalf("resume failed: active=%s history=%d", rt.ActiveSessionID(), len(rt.Agent.History))
	}
	sessions := store.ListSessions(rt.Store.Dir, 10)
	if len(sessions) == 0 || sessions[0].ID != sid {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
	if !strings.Contains(store.FormatSessionList(sessions, sid), "[current]") {
		t.Fatalf("format list missing current: %s", store.FormatSessionList(sessions, sid))
	}
	// clear history
	rt.Agent.ClearHistory()
	if len(rt.Agent.History) != 0 {
		t.Fatal("history not cleared")
	}
	// switching model/provider rebuilds the factory
	if err := rt.SetModel("m2"); err != nil || rt.Config.Model != "m2" {
		t.Fatalf("SetModel: %v %+v", err, rt.Config)
	}
	if err := rt.SetProvider("anthropic", "claude-x"); err != nil || rt.Config.Provider != "anthropic" || rt.Config.Model != "claude-x" {
		t.Fatalf("SetProvider: %v %+v", err, rt.Config)
	}
}

func TestClearHistoryResetsUsage(t *testing.T) {
	rt := newTestRuntime(t, "")
	rt.Agent.usage.Add(cortextypes.Usage{PromptTokens: 804000, CompletionTokens: 23000, TotalTokens: 827000, LastPromptTokens: 24000})
	rt.Agent.syncUsage()
	if rt.Agent.PromptTokens == 0 || rt.Agent.LastPromptTokens == 0 {
		t.Fatalf("usage not recorded: pt=%d last=%d", rt.Agent.PromptTokens, rt.Agent.LastPromptTokens)
	}

	// 模拟 /clear：上下文清空后底栏的 ↑/↓ 累计与 ctx 百分比都要归零。
	rt.Agent.ClearHistory()
	if rt.Agent.PromptTokens != 0 || rt.Agent.CompletionTokens != 0 || rt.Agent.TotalTokens != 0 || rt.Agent.LastPromptTokens != 0 || rt.Agent.CostUSD != 0 {
		t.Fatalf("usage not reset after clear: pt=%d ct=%d total=%d last=%d cost=%v",
			rt.Agent.PromptTokens, rt.Agent.CompletionTokens, rt.Agent.TotalTokens, rt.Agent.LastPromptTokens, rt.Agent.CostUSD)
	}
	if len(rt.Agent.History) != 0 {
		t.Fatal("history not cleared")
	}
	if s := rt.Agent.UsageSummary(); !strings.Contains(s, "prompt=0") {
		t.Fatalf("usage summary not reset: %s", s)
	}
}

func TestGoalPlanLifecycleAndPersistence(t *testing.T) {
	rt := newTestRuntime(t, "")
	rt.SetPlanMode(true)
	state, err := rt.Goal.UpdatePlan(UpdatePlanArgs{
		Goal:        "fix nginx 502",
		Steps:       []PlanStep{{Title: "check error logs"}, {Title: "fix upstream"}},
		Constraints: []string{"do not interrupt traffic"},
		BudgetSteps: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != "awaiting_approval" || len(state.Steps) != 2 {
		t.Fatalf("unexpected goal: %+v", state)
	}
	data, err := store.LoadSession(rt.Store.Dir, rt.ActiveSessionID())
	if err != nil || data.Goal == nil || data.Goal.Goal != "fix nginx 502" {
		t.Fatalf("goal not persisted: %+v err=%v", data.Goal, err)
	}
	out, cont := rt.PlanCommand("approve")
	if !strings.Contains(out, "approved") || cont == "" || rt.PlanMode() || rt.Goal.Snapshot().Status != "executing" {
		t.Fatalf("approve failed: out=%q cont=%q mode=%v state=%+v", out, cont, rt.PlanMode(), rt.Goal.Snapshot())
	}
	for i := 0; i < 5; i++ {
		if _, _, ok := rt.Goal.BeginStep(); !ok {
			t.Fatalf("step %d blocked", i+1)
		}
	}
	if _, _, ok := rt.Goal.BeginStep(); ok {
		t.Fatal("expected budget block")
	}
	if rt.Goal.Snapshot().Status != "blocked" {
		t.Fatalf("status = %s", rt.Goal.Snapshot().Status)
	}
	if _, cont = rt.PlanCommand("approve"); cont == "" || rt.Goal.Snapshot().UsedSteps != 0 {
		t.Fatalf("resume blocked failed: %+v", rt.Goal.Snapshot())
	}
	if out, _ := rt.PlanCommand("cancel"); !strings.Contains(out, "cancelled") || rt.Goal.Snapshot().Status != "cancelled" {
		t.Fatalf("cancel failed: %q", out)
	}
	// Plan mode tool policy: blocks Write/Edit and Bash
	rt.SetPlanMode(true)
	pol := rt.currentToolPolicy()
	if !containsString(pol.Denied, "Write") || !containsString(pol.Denied, "Edit") {
		t.Fatalf("plan mode policy should deny writes: %+v", pol)
	}
	if decision, _ := rt.bridge.Check(context.Background(), rt.ActiveSessionID(), "echo hi"); string(decision) != "deny" {
		t.Fatalf("plan mode should deny bash, got %s", decision)
	}
	rt.SetPlanMode(false)
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestShellAndRecordContext(t *testing.T) {
	rt := newTestRuntime(t, "")
	out, isErr := rt.RunShell(context.Background(), "echo shell-ok")
	if isErr || !strings.Contains(out, "shell-ok") {
		t.Fatalf("RunShell failed: %q %v", out, isErr)
	}
	if len(rt.Agent.History) != 0 {
		t.Fatalf("RunShell should not mutate history")
	}
	rt.RecordShellContext("echo shell-ok", out, isErr)
	if len(rt.Agent.History) != 1 || rt.Agent.History[0].Role != "user" ||
		!strings.Contains(rt.Agent.History[0].Content, "shell-ok") {
		t.Fatalf("unexpected history: %+v", rt.Agent.History)
	}
}

func TestEffectivePermissionProfile(t *testing.T) {
	dir := t.TempDir()
	rt := &Runtime{
		Config: Config{
			PermissionProfile:    "ro",
			RolePermissions:      map[string]string{"ops": "auto"},
			WorkspacePermissions: map[string]string{dir: "yolo"},
		},
		ActiveRole: "ops",
		Workspace:  dir,
		Toolbox:    &Toolbox{Workspace: dir},
	}
	if got := rt.EffectivePermissionProfile(); got != "auto" {
		t.Fatalf("role override = %q", got)
	}
	rt.ActiveRole = "dev"
	if got := rt.EffectivePermissionProfile(); got != "yolo" {
		t.Fatalf("workspace override = %q", got)
	}
	rt.Config.WorkspacePermissions = nil
	if got := rt.EffectivePermissionProfile(); got != "ro" {
		t.Fatalf("global profile = %q", got)
	}
	rt.ApplyPermissionProfile()
	if rt.Toolbox.PermissionProfile != "ro" {
		t.Fatalf("apply failed: %q", rt.Toolbox.PermissionProfile)
	}
	// 未配置权限画像时默认 ask。
	rt.Config.PermissionProfile = ""
	if got := rt.EffectivePermissionProfile(); got != "ask" {
		t.Fatalf("default profile = %q, want ask", got)
	}
}

// A fresh install (no model configured) must still assemble a runtime so the TUI / web console
// can configure the LLM in-app; the factory is built lazily on the first turn.
func TestNewRuntimeWithoutModelBuildsLazily(t *testing.T) {
	dir := t.TempDir()
	rt, err := NewRuntime(Options{Config: config.Config{DataDir: dir}, Workspace: dir})
	if err != nil {
		t.Fatalf("NewRuntime without model: %v", err)
	}
	defer rt.Close()
	if rt.factoryReady() {
		t.Fatal("factory must stay nil until a model is configured")
	}
	if _, err := rt.ensureSession(); err == nil {
		t.Fatal("ensureSession without model should fail")
	}
	if err := rt.SetModel("m1"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if _, err := rt.ensureSession(); err != nil {
		t.Fatalf("ensureSession after SetModel: %v", err)
	}
}

// Configuring the LLM through the settings API on a fresh install must build the factory,
// otherwise the first turn fails even though the model is saved.
func TestSaveSettingsBuildsFactoryOnFreshInstall(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	rt, err := NewRuntime(Options{
		Config:     config.Config{DataDir: filepath.Join(dir, "data"), ApprovalMode: "manual"},
		ConfigPath: cfgPath, Workspace: dir,
	})
	if err != nil {
		t.Fatalf("NewRuntime without model: %v", err)
	}
	defer rt.Close()
	provider, baseURL, model, apiKey := "openai", "http://127.0.0.1:1/v1", "m1", "sk-x"
	if _, err := rt.SaveSettings(appdto.SettingsUpdate{
		Provider: &provider, BaseURL: &baseURL, Model: &model, APIKey: &apiKey,
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if !rt.factoryReady() {
		t.Fatal("factory must be built once a model is saved")
	}
	if _, err := rt.ensureSession(); err != nil {
		t.Fatalf("ensureSession after SaveSettings: %v", err)
	}
}

func sseData(payload string) string { return "data: " + payload + "\n\n" }

func newScriptedLLM(t *testing.T, bodies func(call int) string) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(bodies(calls)))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func toolCallSSE(name, args string) string {
	return sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"`+name+`","arguments":`+mustJSONString(args)+`}}]},"finish_reason":null}]}`) +
		sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`) +
		"data: [DONE]\n\n"
}

func contentSSE(text string) string {
	return sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":`+mustJSONString(text)+`},"finish_reason":null}]}`) +
		"data: [DONE]\n\n"
}

func contentAndToolCallSSE(text, name, args string) string {
	return sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":`+mustJSONString(text)+`},"finish_reason":null}]}`) +
		sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"`+name+`","arguments":`+mustJSONString(args)+`}}]},"finish_reason":null}]}`) +
		sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`) +
		"data: [DONE]\n\n"
}

func TestAssistantSegmentsKeepEventOrder(t *testing.T) {
	args := `{"goal":"investigate disk","steps":[{"title":"df -h"}]}`
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return contentAndToolCallSSE("Drafting the plan first.", "update_plan", args)
		}
		return contentSSE("Plan done.")
	})
	rt := newTestRuntime(t, llm.URL+"/v1")
	var events []Event
	rt.Agent.OnEvent = func(ev Event) { events = append(events, ev) }
	if err := rt.Agent.RunTurn(context.Background(), "make a plan"); err != nil {
		t.Fatal(err)
	}
	beforeTool, toolResult, afterTool := -1, -1, -1
	for i, ev := range events {
		switch {
		case ev.Type == "assistant" && strings.Contains(ev.Content, "Drafting the plan"):
			beforeTool = i
		case ev.Type == "tool_result" && ev.ToolName == "update_plan":
			toolResult = i
		case ev.Type == "assistant" && strings.Contains(ev.Content, "Plan done"):
			afterTool = i
		}
		if ev.Type == "assistant" && strings.Contains(ev.Content, "Drafting the plan") && strings.Contains(ev.Content, "Plan done") {
			t.Fatalf("assistant text should be segmented around tool call: %+v", ev)
		}
	}
	if beforeTool < 0 || toolResult < 0 || afterTool < 0 {
		t.Fatalf("missing events: before=%d tool=%d after=%d events=%+v", beforeTool, toolResult, afterTool, events)
	}
	if !(beforeTool < toolResult && toolResult < afterTool) {
		t.Fatalf("events out of order: before=%d tool=%d after=%d events=%+v", beforeTool, toolResult, afterTool, events)
	}
}

func mustJSONString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func TestToolCallLoopAndPlanModeStop(t *testing.T) {
	args := `{"goal":"investigate disk","steps":[{"title":"df -h"},{"title":"locate with du"}]}`
	llm, calls := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSE("update_plan", args)
		}
		return contentSSE("Plan updated")
	})
	rt := newTestRuntime(t, llm.URL+"/v1")
	var events []Event
	rt.Agent.OnEvent = func(ev Event) { events = append(events, ev) }
	if err := rt.Agent.RunTurn(context.Background(), "help me make a plan"); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("model calls = %d, want 2", *calls)
	}
	st := rt.Goal.Snapshot()
	if st == nil || len(st.Steps) != 2 || st.Status != "executing" {
		t.Fatalf("unexpected goal: %+v", st)
	}
	foundPlan, foundFinal, foundToolResult, foundToolInput := false, false, false, false
	for _, ev := range events {
		switch ev.Type {
		case "plan":
			if strings.Contains(ev.Content, "investigate disk") {
				foundPlan = true
			}
		case "assistant":
			if strings.Contains(ev.Content, "Plan updated") {
				foundFinal = true
			}
		case "tool_call":
			// The web console renders tool args, so tool_call must carry the raw arguments JSON.
			if ev.ToolName == "update_plan" && strings.Contains(ev.ToolInput, "investigate disk") {
				foundToolInput = true
			}
		case "tool_result":
			if ev.ToolName == "update_plan" && ev.Summary != "" {
				foundToolResult = true
			}
		}
	}
	if !foundToolInput {
		t.Fatalf("tool_call event missing ToolInput: %+v", events)
	}
	if !foundPlan || !foundFinal || !foundToolResult {
		t.Fatalf("missing events: plan=%v final=%v toolResult=%v events=%+v", foundPlan, foundFinal, foundToolResult, events)
	}

	// Plan mode: stop the turn after submitting an awaiting_approval plan
	llm2, calls2 := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSE("update_plan", `{"goal":"investigate network","steps":[{"title":"ping"}]}`)
		}
		return contentSSE("should not be called")
	})
	rt2 := newTestRuntime(t, llm2.URL+"/v1")
	rt2.SetPlanMode(true)
	var events2 []Event
	rt2.Agent.OnEvent = func(ev Event) { events2 = append(events2, ev) }
	if err := rt2.Agent.RunTurn(context.Background(), "draft a network troubleshooting plan"); err != nil {
		t.Fatal(err)
	}
	if *calls2 != 1 {
		t.Fatalf("plan mode calls = %d, want 1", *calls2)
	}
	if st := rt2.Goal.Snapshot(); st == nil || st.Status != "awaiting_approval" {
		t.Fatalf("plan mode goal = %+v", st)
	}
	hasPlan := false
	for _, ev := range events2 {
		if ev.Type == "plan" && strings.Contains(ev.Content, "investigate network") {
			hasPlan = true
		}
	}
	if !hasPlan {
		t.Fatalf("plan event missing in plan mode: %+v", events2)
	}
}

func TestTurnTelemetryRecordsToolChain(t *testing.T) {
	llm, calls := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSE("get_time", `{}`)
		}
		return contentSSE("done")
	})
	rt := newTestRuntime(t, llm.URL+"/v1")
	if err := rt.Agent.RunTurn(context.Background(), "what time is it"); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("model calls = %d, want 2", *calls)
	}
	sum := rt.telemetry.LastSummary()
	if sum == nil {
		t.Fatal("missing turn summary")
	}
	if sum.Iterations != 2 || sum.ToolCalls != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if sum.Tools["get_time"].Calls != 1 || sum.LLMUS <= 0 || sum.WallUS <= 0 {
		t.Fatalf("unexpected tool/llm metrics: %+v", sum)
	}
	if sum.LLMFirstUS <= 0 || sum.LLMFirstCallUS <= 0 {
		t.Fatalf("missing TTFT metrics: %+v", sum)
	}
	if sum.EventCount == 0 || sum.StorageOps == 0 {
		t.Fatalf("missing host metrics: %+v", sum)
	}
	if sum.Tools["get_time"].ExecUS <= 0 {
		t.Fatalf("missing exec span: %+v", sum.Tools["get_time"])
	}
	events, err := telemetry.ReadEvents(rt.TelemetryPath())
	if err != nil {
		t.Fatal(err)
	}
	nLLM, nToolExec, nTurn := 0, 0, 0
	for _, ev := range events {
		switch ev.Kind {
		case telemetry.KindLLM:
			nLLM++
		case telemetry.KindToolExec:
			nToolExec++
		case telemetry.KindTurn:
			nTurn++
		}
	}
	if nLLM < 2 || nToolExec != 1 || nTurn != 1 {
		t.Fatalf("event counts llm=%d exec=%d turn=%d", nLLM, nToolExec, nTurn)
	}
	if summary := rt.TraceSummary(); !strings.Contains(summary, "Turn #") {
		t.Fatalf("unexpected /trace summary: %s", summary)
	}
}
