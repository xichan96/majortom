package prompt

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the prompt surface golden file")

// TestPromptSurfaceSnapshot pins the exact bytes the model sees for the base
// prompt and for the session-level extra prompt. Everything in this package is
// embedded Markdown, so a change here is a change to the model-visible surface
// even when no Go code changed: the system prompt is the prefix every provider
// caches on, so an accidental edit costs cache hits on every turn of every
// session. Update the fixture with
//
//	go test ./internal/app/agent/prompt -run TestPromptSurfaceSnapshot -update
//
// and review the diff before committing.
func TestPromptSurfaceSnapshot(t *testing.T) {
	rendered := renderPromptSurface()

	path := filepath.Join("testdata", "prompt_surface.golden")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rendered), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden file (run with -update to create it): %v", err)
	}
	if string(want) != rendered {
		t.Fatalf("model-visible prompt surface changed.\n"+
			"If the change is intentional, re-run with -update and review the diff:\n"+
			"  go test ./internal/app/agent/prompt -run TestPromptSurfaceSnapshot -update\n\n"+
			"--- want ---\n%s\n--- got ---\n%s", want, rendered)
	}
}

// renderPromptSurface renders every prompt entry point with fixed inputs so the
// output depends only on the embedded Markdown, never on the environment.
func renderPromptSurface() string {
	var b strings.Builder
	writeSection := func(name, body string) {
		b.WriteString("## " + name + "\n")
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	writeSection("Build", Build(""))
	writeSection("SessionExtra/role", SessionExtra("reviewer", "You review Go code.", nil, "", false, ""))
	writeSection("SessionExtra/role+skills", SessionExtra("reviewer", "You review Go code.", []string{"code-review", "go-test"}, "", false, ""))
	writeSection("SessionExtra/rules", SessionExtra("", "", nil, "# Workspace rules\nFollow them.", false, ""))
	writeSection("SessionExtra/plan", SessionExtra("", "", nil, "", true, ""))
	writeSection("SessionExtra/plan+context", SessionExtra("", "", nil, "", true, "## Plan\n1. do the thing"))
	writeSection("SubagentHint", SubagentHint())
	return strings.TrimRight(b.String(), "\n") + "\n"
}
