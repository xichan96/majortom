package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstructionsDiscoveryAndTrust(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "cfg")
	repo := filepath.Join(root, "repo")
	ws := filepath.Join(repo, "sub")
	for _, d := range []string{cfgDir, ws, filepath.Join(repo, ".git"), filepath.Join(repo, ".majortom", "rules")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cfgDir, "AGENTS.md"), "global rule delta")
	write(filepath.Join(repo, "AGENTS.md"), "project rule alpha")
	write(filepath.Join(ws, "AGENTS.md"), "nested rule beta")
	write(filepath.Join(repo, ".majortom", "rules", "ops.md"), "rule gamma")
	if err := os.MkdirAll(filepath.Join(repo, ".mjt"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(repo, ".mjt", "AGENTS.md"), "rule delta mjt")
	cfgPath := filepath.Join(cfgDir, "config.toml")
	cfg := Config{}

	st := BuildInstructions(cfgPath, cfg, ws)
	if st.Trusted {
		t.Fatal("project should be untrusted by default")
	}
	if !strings.Contains(st.Prompt, "global rule delta") {
		t.Fatalf("global rule missing:\n%s", st.Prompt)
	}
	if strings.Contains(st.Prompt, "project rule alpha") || strings.Contains(st.Prompt, "rule gamma") {
		t.Fatalf("untrusted project rules leaked:\n%s", st.Prompt)
	}
	if !strings.Contains(st.Prompt, "Project rules not loaded") || len(st.Untrusted) == 0 {
		t.Fatalf("untrusted notice missing: %+v", st)
	}

	cfg.TrustProject = true
	st = BuildInstructions(cfgPath, cfg, ws)
	if !st.Trusted {
		t.Fatal("project should be trusted via config")
	}
	for _, want := range []string{"project rule alpha", "nested rule beta", "rule gamma", "rule delta mjt"} {
		if !strings.Contains(st.Prompt, want) {
			t.Fatalf("trusted project rule %q missing:\n%s", want, st.Prompt)
		}
	}
	ai := strings.Index(st.Prompt, "project rule alpha")
	bi := strings.Index(st.Prompt, "nested rule beta")
	gi := strings.Index(st.Prompt, "rule gamma")
	if !(ai >= 0 && bi > ai && gi > bi) {
		t.Fatalf("unexpected rule order: %d %d %d", ai, bi, gi)
	}

	// trust.json 持久化
	cfg.TrustProject = false
	if err := SetProjectTrust(cfgPath, cfg, ws, true); err != nil {
		t.Fatal(err)
	}
	st = BuildInstructions(cfgPath, cfg, ws)
	if !st.Trusted || !strings.Contains(st.Prompt, "project rule alpha") {
		t.Fatalf("trust.json not applied: %+v", st)
	}
	if err := SetProjectTrust(cfgPath, cfg, ws, false); err != nil {
		t.Fatal(err)
	}
	st = BuildInstructions(cfgPath, cfg, ws)
	if st.Trusted {
		t.Fatal("project should be untrusted after removing trust")
	}
}
