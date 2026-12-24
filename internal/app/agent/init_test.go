package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitPromptAndTarget(t *testing.T) {
	base := t.TempDir()
	cfgDir := filepath.Join(base, "cfg")
	repo := filepath.Join(base, "repo")
	ws := filepath.Join(repo, "sub")
	for _, d := range []string{cfgDir, ws, filepath.Join(repo, ".git")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rt := &Runtime{ConfigPath: filepath.Join(cfgDir, "ops.toml"), Workspace: ws}

	wantAgents := filepath.Join(repo, ".mjt", "AGENTS.md")
	if got := rt.InitTarget(); got != wantAgents {
		t.Fatalf("InitTarget() = %q, want %q", got, wantAgents)
	}
	prompt := rt.InitPrompt()
	if !strings.Contains(prompt, ".mjt/AGENTS.md") || !strings.Contains(prompt, "does not exist yet") {
		t.Fatalf("unexpected init prompt:\n%s", prompt)
	}
	if strings.Contains(prompt, filepath.ToSlash(repo)+"/AGENTS.md") {
		t.Fatalf("target should live inside .mjt/, not at the project root:\n%s", prompt)
	}
	if rt.InitNotice() == "" {
		t.Fatal("expected untrusted notice")
	}

	// Rewriting an existing .mjt/AGENTS.md updates it in place
	if err := os.MkdirAll(filepath.Dir(wantAgents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wantAgents, []byte("# agents\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := rt.InitTarget(); got != wantAgents {
		t.Fatalf("InitTarget() = %q, want %q", got, wantAgents)
	}
	if p := rt.InitPrompt(); !strings.Contains(p, "already exists") {
		t.Fatalf("expected existing-file instruction:\n%s", p)
	}

	if err := rt.SetCurrentProjectTrust(true); err != nil {
		t.Fatal(err)
	}
	if got := rt.InitNotice(); got != "" {
		t.Fatalf("expected empty notice when trusted, got %q", got)
	}
}
