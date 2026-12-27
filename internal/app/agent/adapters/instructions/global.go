// Package instructions discovers, renders and persists agent instruction files
// (.mjt/AGENTS.md, .majortom/rules/*.md, ~/.majortom/AGENTS.md).
package instructions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/config"
)

// GlobalRulesPath returns the global rules file edited from the settings UI:
// <MAJORTOM_HOME>/AGENTS.md (same file `majortom init` seeds).
func GlobalRulesPath() string {
	return filepath.Join(config.MajortomHome(), "AGENTS.md")
}

// SaveGlobalRules writes the global rules file (0600). Empty content is allowed and
// simply clears the file; the directory is created when missing.
func SaveGlobalRules(content string) error {
	path := GlobalRulesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create global rules directory: %w", err)
	}
	text := strings.TrimRight(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if text != "" {
		text += "\n"
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("failed to write global rules: %w", err)
	}
	return nil
}
