package prompt

import (
	"strings"
	"testing"
)

func TestPromptIsGenericAndDelegatesToolRules(t *testing.T) {
	p := Build("")
	for _, want := range []string{"# Efficiency rules", "# Research and anti-drift", "# General behavior", "Read only the files required for the task", "codegraph"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	// Prompt must stay generic: no benchmark-specific patterns/examples and no
	// duplicated per-tool manuals (those live in cortex builtin tool descriptions).
	for _, banned := range []string{"**/*.go", "^func", "2~3 轮", "3~4 轮", "Glob **", "Grep ^", "# 工具约定"} {
		if strings.Contains(p, banned) {
			t.Errorf("prompt contains unwanted text %q", banned)
		}
	}
}
