package core

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xichan96/cortex/agent/extensions/host"

	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/config"
)

// TestCoreFakeExtensionHelper is the child-process entry point for the
// extension integration tests (the test binary is copied as the package
// entry, cross-platform).
func TestCoreFakeExtensionHelper(t *testing.T) {
	if os.Getenv("MJT_CORE_FAKE_EXT") != "1" {
		return
	}
	name := os.Getenv("MJT_CORE_FAKE_NAME")
	if name == "" {
		name = "coreext"
	}
	runCoreFakeExtension(os.Stdin, os.Stdout, name)
	os.Exit(0)
}

func runCoreFakeExtension(r io.Reader, w io.Writer, name string) {
	for {
		f, err := host.ReadFrame(r)
		if err != nil {
			return
		}
		if f.Type != host.FrameRequest {
			continue
		}
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(f.JSON, &req)
		switch req.Method {
		case host.MethodInitialize:
			coreWriteResult(w, f.ID, map[string]any{
				"protocol_version": host.ProtocolVersion,
				"name":             name,
				"version":          "1.0.0",
				"capabilities":     map[string]any{"tools": true},
			})
		case host.MethodToolsList:
			coreWriteResult(w, f.ID, map[string]any{"tools": []any{
				map[string]any{"name": "echo", "description": "echo text",
					"input_schema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}},
			}})
		case host.MethodToolsCall:
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			var a map[string]any
			_ = json.Unmarshal(p.Arguments, &a)
			coreWriteResult(w, f.ID, map[string]any{"echo": a["text"]})
		case host.MethodShutdown:
			coreWriteResult(w, f.ID, map[string]any{})
			return
		default:
			raw, _ := json.Marshal(map[string]any{"code": host.CodeMethodNotFound, "message": "unknown"})
			_ = host.WriteFrame(w, host.Frame{Type: host.FrameError, ID: f.ID, JSON: raw})
		}
	}
}

func coreWriteResult(w io.Writer, id uint32, result any) {
	raw, _ := json.Marshal(map[string]any{"result": result})
	_ = host.WriteFrame(w, host.Frame{Type: host.FrameResponse, ID: id, JSON: raw})
}

func makeCoreFakePackage(t *testing.T, parent, extName string) {
	t.Helper()
	dir := filepath.Join(parent, extName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entryName := "fakeext-test"
	if runtime.GOOS == "windows" {
		entryName += ".exe"
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, entryName), bin, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"name":        extName,
		"version":     "1.0.0",
		"description": "core test extension",
		"entry":       entryName,
		"args":        []string{"-test.run=TestCoreFakeExtensionHelper"},
		"env":         []string{"MJT_CORE_FAKE_EXT=1", "MJT_CORE_FAKE_NAME=" + extName},
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, host.ManifestName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newExtensionTestRuntime(t *testing.T, llmBaseURL, home, ws, dataDir string, mutate func(*config.Config)) *Runtime {
	t.Helper()
	cfg := config.Config{
		Provider: "openai", BaseURL: llmBaseURL, Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 0, MemoryWindow: 50, DataDir: dataDir,
		CompressThreshold: 100000, LoopJudge: false, PermissionClassifier: false, Telemetry: "off",
	}
	if mutate != nil {
		mutate(&cfg)
	}
	rt, err := NewRuntime(Options{
		Config: cfg, ConfigPath: filepath.Join(home, "config.toml"), Workspace: ws, Out: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func captureToolResults(rt *Runtime) *[]string {
	var results []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "tool_result" {
			results = append(results, ev.Content)
		}
	}
	return &results
}

func TestRuntimeExtensionToolRequiresApproval(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeCoreFakePackage(t, filepath.Join(home, "extensions"), "coreext")

	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "ext__coreext__echo", `{"text":"hello"}`)
		}
		return contentSSE("done")
	})
	rt := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data"), nil)
	entries := rt.ExtensionEntries()
	if len(entries) != 1 || entries[0].Status != "running" || len(entries[0].Tools) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	if !strings.Contains(rt.ExtensionsSummary(), "ext__coreext__echo") {
		t.Fatalf("summary missing tool:\n%s", rt.ExtensionsSummary())
	}
	results := captureToolResults(rt)
	if err := rt.Agent.RunTurn(context.Background(), "use the extension"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	joined := strings.Join(*results, "\n")
	if !strings.Contains(joined, "denied") && !strings.Contains(joined, "blocked") {
		t.Fatalf("ungranted extension tool was not denied: %q", joined)
	}
	if strings.Contains(joined, `"echo"`) || strings.Contains(joined, "hello") && !strings.Contains(joined, "denied") {
		t.Fatalf("extension tool executed without approval: %q", joined)
	}
	if rt.Agent.LastTurnResult().Outcome == "" {
		t.Fatal("missing structured turn outcome")
	}
}

func TestRuntimeExtensionGrantAndDisable(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeCoreFakePackage(t, filepath.Join(home, "extensions"), "coreext")

	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "ext__coreext__echo", `{"text":"hello"}`)
		}
		return contentSSE("done")
	})
	rt := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data"), func(cfg *config.Config) {
		cfg.Extensions = []config.ExtensionConfig{{Name: "coreext", ApproveTools: []string{"echo"}}}
	})
	results := captureToolResults(rt)
	if err := rt.Agent.RunTurn(context.Background(), "use the extension"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	joined := strings.Join(*results, "\n")
	if !strings.Contains(joined, "hello") {
		t.Fatalf("granted extension tool did not execute: %q", joined)
	}

	// Immediate revocation: disable via runtime API, tools disappear from the
	// policy and from the manager snapshot.
	if err := rt.SetExtensionEnabled(context.Background(), "coreext", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	entries := rt.ExtensionEntries()
	if len(entries) != 1 || entries[0].Status != "disabled" || len(entries[0].Tools) != 0 {
		t.Fatalf("after disable entries = %+v", entries)
	}
	for _, n := range rt.knownToolNames() {
		if strings.HasPrefix(n, "ext__") {
			t.Fatalf("disabled extension tool still known: %s", n)
		}
	}
	if err := rt.SetExtensionEnabled(context.Background(), "coreext", true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	found := false
	for _, n := range rt.knownToolNames() {
		if n == "ext__coreext__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("re-enabled tool missing from known tools")
	}
}

func TestRuntimeProjectExtensionTrustGate(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeCoreFakePackage(t, filepath.Join(ws, ".mjt", "extensions"), "projext")
	llm, _ := newScriptedLLM(t, func(int) string { return contentSSE("ok") })

	rt := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data1"), nil)
	entries := rt.ExtensionEntries()
	if len(entries) != 1 || entries[0].Status != "untrusted" {
		t.Fatalf("untrusted project extension loaded: %+v", entries)
	}

	rt2 := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data2"), func(cfg *config.Config) {
		cfg.TrustProject = true
	})
	entries = rt2.ExtensionEntries()
	if len(entries) != 1 || entries[0].Status != "running" {
		t.Fatalf("trusted project extension not loaded: %+v", entries)
	}
}

func TestExtensionToolsDeniedInPlanAndReadonly(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeCoreFakePackage(t, filepath.Join(home, "extensions"), "coreext")
	llm, _ := newScriptedLLM(t, func(int) string { return contentSSE("ok") })
	rt := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data"), nil)

	pol := rt.currentToolPolicy()
	if !hasString(pol.ApprovalRequired, "ext__coreext__echo") {
		t.Fatalf("extension tool not in ApprovalRequired: %+v", pol)
	}
	if hasString(pol.Denied, "ext__coreext__echo") {
		t.Fatalf("extension tool should be allowed normally: %+v", pol)
	}
	rt.SetPlanMode(true)
	pol = rt.currentToolPolicy()
	if !hasString(pol.Denied, "ext__coreext__echo") {
		t.Fatalf("plan mode should deny extension tools: %+v", pol)
	}
	rt.SetPlanMode(false)
	if err := rt.SetPermissionProfile("readonly"); err != nil {
		t.Fatal(err)
	}
	pol = rt.currentToolPolicy()
	if !hasString(pol.Denied, "ext__coreext__echo") {
		t.Fatalf("readonly should deny extension tools: %+v", pol)
	}
}

func TestExtensionToolNotAutoApprovedByYesFlag(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	makeCoreFakePackage(t, filepath.Join(home, "extensions"), "coreext")
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "ext__coreext__echo", `{"text":"hello"}`)
		}
		return contentSSE("done")
	})
	rt := newExtensionTestRuntime(t, llm.URL+"/v1", home, ws, filepath.Join(root, "data"), nil)
	rt.SetApprover(&policy.CLIPrompt{AutoApprove: true, Out: io.Discard})
	results := captureToolResults(rt)
	if err := rt.Agent.RunTurn(context.Background(), "use the extension"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	joined := strings.Join(*results, "\n")
	if strings.Contains(joined, "hello") {
		t.Fatalf("auto-approve (--yes) must not bypass extension tool approval: %q", joined)
	}
}
