package extensions

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/cortex/agent/extensions"
	"github.com/xichan96/cortex/agent/extensions/host"

	"github.com/xichan96/majortom/internal/config"
)

// TestFakeExtensionHelper is the child-process entry point used by the tests:
// the test binary is copied into a temp extension package and speaks the
// cortex plugin protocol over stdio.
func TestFakeExtensionHelper(t *testing.T) {
	if os.Getenv("MJT_FAKE_EXT_HELPER") != "1" {
		return
	}
	name := os.Getenv("MJT_FAKE_EXT_NAME")
	if name == "" {
		name = "fakeext"
	}
	toolName := os.Getenv("MJT_FAKE_EXT_TOOLNAME")
	if toolName == "" {
		toolName = "echo"
	}
	runFakeExtension(os.Stdin, os.Stdout, name, toolName)
	os.Exit(0)
}

func runFakeExtension(r io.Reader, w io.Writer, name, echoTool string) {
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
			writeResult(w, f.ID, map[string]any{
				"protocol_version": host.ProtocolVersion,
				"name":             name,
				"version":          "1.0.0",
				"capabilities":     map[string]any{"tools": true},
			})
		case host.MethodToolsList:
			writeResult(w, f.ID, map[string]any{"tools": []any{
				map[string]any{"name": echoTool, "description": "echo text",
					"input_schema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}},
				map[string]any{"name": "env", "description": "probe environment"},
			}})
		case host.MethodToolsCall:
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			handleFakeTool(w, f.ID, p.Name, p.Arguments)
		case host.MethodShutdown:
			writeResult(w, f.ID, map[string]any{})
			return
		default:
			writeRPCError(w, f.ID, host.CodeMethodNotFound, "unknown method")
		}
	}
}

func handleFakeTool(w io.Writer, id uint32, name string, args json.RawMessage) {
	switch name {
	case "echo":
		var a map[string]any
		_ = json.Unmarshal(args, &a)
		writeResult(w, id, map[string]any{"echo": a["text"]})
	case "env":
		writeResult(w, id, map[string]any{
			"api_key":   os.Getenv("OPENAI_API_KEY"),
			"token":     os.Getenv("SOME_TOKEN"),
			"home":      os.Getenv("MAJORTOM_HOME"),
			"marker":    os.Getenv("MJT_FAKE_EXT_HELPER"),
			"extra_env": os.Getenv("EXTRA_FLAG"),
			"inherited": os.Getenv("PATH"),
		})
	default:
		writeRPCError(w, id, host.CodeMethodNotFound, "unknown tool "+name)
	}
}

func writeResult(w io.Writer, id uint32, result any) {
	raw, _ := json.Marshal(map[string]any{"result": result})
	_ = host.WriteFrame(w, host.Frame{Type: host.FrameResponse, ID: id, JSON: raw})
}

func writeRPCError(w io.Writer, id uint32, code int, message string) {
	raw, _ := json.Marshal(map[string]any{"code": code, "message": message})
	_ = host.WriteFrame(w, host.Frame{Type: host.FrameError, ID: id, JSON: raw})
}

func boolPtr(v bool) *bool { return &v }

// makeFakePackage builds a cortex-plugin package directory whose entry is a
// copy of the current test binary, so tests are cross-platform without shell
// scripts.
func makeFakePackage(t *testing.T, parent, dirName, extName, toolName string) {
	t.Helper()
	dir := filepath.Join(parent, dirName)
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
	entryPath := filepath.Join(dir, entryName)
	if err := os.WriteFile(entryPath, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"MJT_FAKE_EXT_HELPER=1", "MJT_FAKE_EXT_NAME=" + extName}
	if toolName != "" {
		env = append(env, "MJT_FAKE_EXT_TOOLNAME="+toolName)
	}
	manifest := map[string]any{
		"name":        extName,
		"version":     "1.0.0",
		"description": "fake extension for tests",
		"entry":       entryName,
		"args":        []string{"-test.run=TestFakeExtensionHelper"},
		"env":         env,
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, host.ManifestName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func testPaths(t *testing.T) (cfgPath, workspace, homeDir string) {
	t.Helper()
	root := t.TempDir()
	homeDir = filepath.Join(root, "home")
	workspace = filepath.Join(root, "ws")
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(homeDir, "config.toml"), workspace, homeDir
}

func TestManagerLoadsUserExtensionAndTools(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "secret-key")
	t.Setenv("SOME_TOKEN", "secret-token")
	t.Setenv("MAJORTOM_HOME", "/should/not/leak")
	cfgPath, ws, home := testPaths(t)
	makeFakePackage(t, filepath.Join(home, "extensions"), "fakeext", "fakeext", "echo")

	var auditDecisions []string
	mgr := Start(context.Background(), Options{
		ConfigPath:        cfgPath,
		Workspace:         ws,
		ProjectTrusted:    false,
		ReservedToolNames: []string{"Bash", "Read"},
		Audit: func(_ string, decision, _ string, _ bool) {
			auditDecisions = append(auditDecisions, decision)
		},
	})
	defer mgr.Close()

	entries := mgr.Entries()
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	e := entries[0]
	if e.Name != "fakeext" || e.Status != "running" || e.Source != "user" {
		t.Fatalf("entry = %+v", e)
	}
	if strings.Join(e.Tools, ",") != "ext__fakeext__echo,ext__fakeext__env" {
		t.Fatalf("tools = %v", e.Tools)
	}
	if e.Digest == "" || len(e.Digest) != 64 {
		t.Fatalf("digest = %q", e.Digest)
	}

	tool, _, ok := mgr.Registry().LookupTool("ext__fakeext__echo")
	if !ok {
		t.Fatal("echo tool not registered")
	}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("echo execute: %v", err)
	}
	m, ok := out.(map[string]any)
	if !ok || m["echo"] != "hi" {
		t.Fatalf("echo result = %#v", out)
	}

	envTool, _, ok := mgr.Registry().LookupTool("ext__fakeext__env")
	if !ok {
		t.Fatal("env tool not registered")
	}
	raw, err := envTool.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("env execute: %v", err)
	}
	envOut, _ := raw.(map[string]any)
	if envOut["api_key"] != "" || envOut["token"] != "" || envOut["home"] != "" {
		t.Fatalf("secrets leaked into extension env: %#v", envOut)
	}
	if envOut["marker"] != "1" {
		t.Fatalf("manifest env missing: %#v", envOut)
	}
	if envOut["inherited"] == "" {
		t.Fatalf("PATH should be inherited: %#v", envOut)
	}

	found := false
	for _, d := range auditDecisions {
		if d == "load" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit decisions = %v", auditDecisions)
	}
	if !mgr.IsExtensionTool("ext__fakeext__echo") || mgr.IsExtensionTool("Bash") {
		t.Fatal("IsExtensionTool wrong")
	}
	if mgr.ToolGranted("ext__fakeext__echo") {
		t.Fatal("tools must not be granted by default")
	}
}

func TestManagerProjectExtensionRequiresTrust(t *testing.T) {
	cfgPath, ws, _ := testPaths(t)
	makeFakePackage(t, filepath.Join(ws, ".mjt", "extensions"), "projext", "projext", "echo")

	mgr := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, ProjectTrusted: false})
	entries := mgr.Entries()
	if len(entries) != 1 || entries[0].Status != "untrusted" || len(entries[0].Tools) != 0 {
		mgr.Close()
		t.Fatalf("untrusted entries = %+v", entries)
	}
	if len(mgr.ToolNames()) != 0 {
		mgr.Close()
		t.Fatalf("untrusted extension registered tools: %v", mgr.ToolNames())
	}
	mgr.Close()

	mgr = Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, ProjectTrusted: true})
	defer mgr.Close()
	entries = mgr.Entries()
	if len(entries) != 1 || entries[0].Status != "running" || entries[0].Source != "project" {
		t.Fatalf("trusted entries = %+v", entries)
	}
	if len(entries[0].Tools) != 2 {
		t.Fatalf("trusted tools = %v", entries[0].Tools)
	}
}

func TestManagerConfigDisableEnableRevoke(t *testing.T) {
	cfgPath, ws, home := testPaths(t)
	makeFakePackage(t, filepath.Join(home, "extensions"), "fakeext", "fakeext", "echo")

	cfg := config.Config{Extensions: []config.ExtensionConfig{
		{Name: "fakeext", Enabled: boolPtr(false), ApproveTools: []string{"echo"}},
	}}
	mgr := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, Config: cfg})
	defer mgr.Close()
	entries := mgr.Entries()
	if len(entries) != 1 || entries[0].Status != "disabled" {
		t.Fatalf("entries = %+v", entries)
	}
	if len(mgr.ToolNames()) != 0 {
		t.Fatalf("disabled extension registered tools: %v", mgr.ToolNames())
	}
	if err := mgr.Enable(context.Background(), "fakeext"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	entries = mgr.Entries()
	if entries[0].Status != "running" || len(entries[0].Tools) != 2 {
		t.Fatalf("after enable: %+v", entries[0])
	}
	if !mgr.ToolGranted("ext__fakeext__echo") || mgr.ToolGranted("ext__fakeext__env") {
		t.Fatalf("grant matching wrong: echo=%v env=%v", mgr.ToolGranted("ext__fakeext__echo"), mgr.ToolGranted("ext__fakeext__env"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := mgr.Disable(ctx, "fakeext"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	entries = mgr.Entries()
	if entries[0].Status != "disabled" || len(entries[0].Tools) != 0 {
		t.Fatalf("after disable: %+v", entries[0])
	}
	if _, _, ok := mgr.Registry().LookupTool("ext__fakeext__echo"); ok {
		t.Fatal("disabled tool still registered")
	}
	if err := mgr.Enable(context.Background(), "fakeext"); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if _, _, ok := mgr.Registry().LookupTool("ext__fakeext__echo"); !ok {
		t.Fatal("re-enabled tool missing")
	}
	if err := mgr.Disable(ctx, "missing"); err == nil {
		t.Fatal("expected error for unknown extension")
	}
	if err := mgr.Enable(ctx, "missing"); err == nil {
		t.Fatal("expected error enabling unknown extension")
	}
}

func TestManagerCloseRevokes(t *testing.T) {
	cfgPath, ws, home := testPaths(t)
	makeFakePackage(t, filepath.Join(home, "extensions"), "fakeext", "fakeext", "echo")
	mgr := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws})
	if len(mgr.ToolNames()) != 2 {
		t.Fatalf("tools = %v", mgr.ToolNames())
	}
	mgr.Close()
	if len(mgr.ToolNames()) != 0 {
		t.Fatalf("tools after close = %v", mgr.ToolNames())
	}
	mgr.Close() // idempotent
}

func TestDiscoveryValidation(t *testing.T) {
	cfgPath, ws, home := testPaths(t)
	root := filepath.Join(home, "extensions")

	// Escaping entry.
	escDir := filepath.Join(root, "esc")
	if err := os.MkdirAll(escDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"esc","entry":"../outside"}`
	if err := os.WriteFile(filepath.Join(escDir, host.ManifestName), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	// Missing executable bit.
	noExecDir := filepath.Join(root, "noexec")
	if err := os.MkdirAll(noExecDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noExecDir, "entry.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest = `{"name":"noexec","entry":"entry.sh"}`
	if err := os.WriteFile(filepath.Join(noExecDir, host.ManifestName), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	// Config references an uninstalled extension.
	cfg := config.Config{Extensions: []config.ExtensionConfig{{Name: "ghost"}}}
	mgr := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, Config: cfg})
	defer mgr.Close()
	entries := mgr.Entries()
	status := map[string]string{}
	for _, e := range entries {
		status[e.Name] = e.Status
	}
	if status["esc"] != "error" {
		t.Fatalf("esc status = %q (%v)", status["esc"], entries)
	}
	if runtime.GOOS != "windows" && status["noexec"] != "error" {
		t.Fatalf("noexec status = %q", status["noexec"])
	}
	if status["ghost"] != "error" {
		t.Fatalf("ghost status = %q", status["ghost"])
	}
}

func TestConfigPathPackageAndNameMismatch(t *testing.T) {
	cfgPath, ws, home := testPaths(t)
	pkgParent := filepath.Join(home, "custom-pkgs")
	makeFakePackage(t, pkgParent, "custom", "customext", "echo")
	cfg := config.Config{Extensions: []config.ExtensionConfig{{
		Name: "customext",
		Path: filepath.Join(pkgParent, "custom"),
	}}}
	mgr := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, Config: cfg})
	defer mgr.Close()
	entries := mgr.Entries()
	if len(entries) != 1 || entries[0].Status != "running" || entries[0].Source != "config" {
		t.Fatalf("entries = %+v", entries)
	}
	if len(entries[0].Tools) != 2 {
		t.Fatalf("tools = %v", entries[0].Tools)
	}

	// Mismatched config name is an error entry, nothing runs.
	cfg2 := config.Config{Extensions: []config.ExtensionConfig{{
		Name: "wrong", Path: filepath.Join(pkgParent, "custom"),
	}}}
	mgr2 := Start(context.Background(), Options{ConfigPath: cfgPath, Workspace: ws, Config: cfg2})
	defer mgr2.Close()
	entries = mgr2.Entries()
	if len(entries) != 1 || entries[0].Status != "error" {
		t.Fatalf("mismatch entries = %+v", entries)
	}
}

func TestSanitizedEnvAndPrefixHelpers(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "k")
	t.Setenv("MY_TOKEN", "t")
	t.Setenv("DB_PASSWORD", "p")
	t.Setenv("MAJORTOM_X", "v")
	env := sanitizedEnv([]string{"EXTRA_FLAG=1"})
	joined := strings.Join(env, "\n")
	for _, bad := range []string{"OPENAI_API_KEY", "MY_TOKEN", "DB_PASSWORD", "MAJORTOM_X"} {
		if strings.Contains(joined, bad+"=") {
			t.Fatalf("sanitizedEnv leaked %s", bad)
		}
	}
	if !strings.Contains(joined, "EXTRA_FLAG=1") {
		t.Fatal("extra env missing")
	}
	if toolPrefix("My Ext!") != "ext__My_Ext___" {
		t.Fatalf("toolPrefix = %q", toolPrefix("My Ext!"))
	}
}

func TestNamespacedToolSchema(t *testing.T) {
	tool := renamedTool{name: "ext__x__t", inner: fakeTool{}}
	if tool.Name() != "ext__x__t" || tool.Description() != "desc" {
		t.Fatalf("renamed tool fields wrong")
	}
	if schema := tool.Schema(); schema["type"] != "object" {
		t.Fatalf("schema = %v", schema)
	}
	rec := &recordingRegistrar{}
	reg := &prefixedRegistrar{inner: rec, prefix: "ext__x__"}
	if err := reg.Register(extensions.Registration{Version: "1"}, fakeTool{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if rec.lastReg.Name != "ext__x__t" {
		t.Fatalf("registered name = %q", rec.lastReg.Name)
	}
	if rec.lastTool.Name() != "ext__x__t" {
		t.Fatalf("wrapped tool name = %q", rec.lastTool.Name())
	}
	if _, err := rec.lastTool.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("wrapped execute: %v", err)
	}
	reg.Unregister("t")
	if rec.unregistered != "ext__x__t" {
		t.Fatalf("unregistered = %q", rec.unregistered)
	}
}

type fakeTool struct{}

func (fakeTool) Name() string                                          { return "t" }
func (fakeTool) Description() string                                   { return "desc" }
func (fakeTool) Execute(context.Context, json.RawMessage) (any, error) { return "ok", nil }
func (fakeTool) Schema() map[string]any                                { return map[string]any{"type": "object"} }

type recordingRegistrar struct {
	lastReg      extensions.Registration
	lastTool     extensions.Tool
	unregistered string
}

func (r *recordingRegistrar) Register(reg extensions.Registration, tool extensions.Tool) error {
	r.lastReg, r.lastTool = reg, tool
	return nil
}
func (r *recordingRegistrar) Unregister(name string)                { r.unregistered = name }
func (r *recordingRegistrar) Lookup(string) (extensions.Tool, bool) { return nil, false }
func (r *recordingRegistrar) List() []extensions.Registration       { return nil }
