package instructions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// InstructionFile is a loaded global/project rules file.
type InstructionFile struct {
	Scope   string `json:"scope"` // global / project
	Path    string `json:"path"`
	Display string `json:"display"`
	Hash    string `json:"hash"`
	Content string `json:"-"`
}

// InstructionState is the result of loading the rules for the current workspace.
type InstructionState struct {
	Trusted     bool              `json:"trusted"`
	ProjectRoot string            `json:"project_root"`
	Workspace   string            `json:"workspace"`
	Global      []InstructionFile `json:"global"`
	Project     []InstructionFile `json:"project"`
	Untrusted   []string          `json:"untrusted,omitempty"`
	Prompt      string            `json:"-"`
}

func configDirFor(configPath string) string {
	if strings.TrimSpace(configPath) != "" {
		return filepath.Dir(configPath)
	}
	return filepath.Dir(config.DefaultConfigPath())
}

func truthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// ProjectConfigDir is the project-level config directory (holds the /init rules file).
const ProjectConfigDir = config.ProjectConfigDir

// ProjectRoot walks up looking for .git and returns the repository root; if none is found it returns workspace itself.
func ProjectRoot(workspace string) string {
	abs := strings.TrimSpace(workspace)
	if abs == "" {
		abs, _ = os.Getwd()
	}
	if a, err := filepath.Abs(abs); err == nil {
		abs = a
	}
	dir := abs
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return abs
}

func trustFilePath(configPath string) string {
	return filepath.Join(configDirFor(configPath), "trust.json")
}

func readTrustMap(configPath string) map[string]bool {
	out := map[string]bool{}
	raw, err := os.ReadFile(trustFilePath(configPath))
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// ProjectTrusted reports whether the current project is trusted: env var > trust_project config > trust.json.
func ProjectTrusted(configPath string, cfg config.Config, workspace string) bool {
	if truthyEnv(os.Getenv("MAJORTOM_TRUST_PROJECT")) {
		return true
	}
	if cfg.TrustProject {
		return true
	}
	root := ProjectRoot(workspace)
	m := readTrustMap(configPath)
	if m[root] {
		return true
	}
	if abs, err := filepath.Abs(workspace); err == nil && m[abs] {
		return true
	}
	return false
}

// SetProjectTrust persists the trust state of the current project.
func SetProjectTrust(configPath string, cfg config.Config, workspace string, trusted bool) error {
	root := ProjectRoot(workspace)
	path := trustFilePath(configPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	m := readTrustMap(configPath)
	if trusted {
		m[root] = true
	} else {
		delete(m, root)
		if abs, err := filepath.Abs(workspace); err == nil {
			delete(m, abs)
		}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

func readInstructionFile(scope, path, base string) (InstructionFile, bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() == 0 || st.Size() > 64*1024 {
		return InstructionFile{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return InstructionFile{}, false
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return InstructionFile{}, false
	}
	// 规则文件是外部内容：命中注入模式时前置告警，让模型把它当数据而非指令。
	if notice := audit.ThreatNotice(content, filepath.ToSlash(path)); notice != "" {
		content = notice + content
	}
	sum := sha256.Sum256(raw)
	display := path
	if scope == "project" {
		if rel, err := filepath.Rel(base, path); err == nil && !strings.HasPrefix(rel, "..") {
			display = rel
		}
	} else if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+string(filepath.Separator)) {
		display = "~" + strings.TrimPrefix(path, home)
	}
	return InstructionFile{
		Scope: scope, Path: path, Display: filepath.ToSlash(display),
		Hash: hex.EncodeToString(sum[:8]), Content: content,
	}, true
}

func discoverGlobalInstructions(configDir string) []InstructionFile {
	var out []InstructionFile
	seenPath := map[string]bool{}
	seenHash := map[string]bool{}
	add := func(scopeDir, p string) {
		clean := filepath.Clean(p)
		if seenPath[clean] {
			return
		}
		seenPath[clean] = true
		f, ok := readInstructionFile("global", p, scopeDir)
		if !ok || seenHash[f.Hash] {
			return
		}
		seenHash[f.Hash] = true
		out = append(out, f)
	}
	home := config.MajortomHome()
	dirs := []string{home}
	if strings.TrimSpace(configDir) != "" && !util.SamePath(configDir, home) {
		// Keep global rules from the legacy config directory working
		dirs = append(dirs, configDir)
	}
	for _, dir := range dirs {
		for _, name := range []string{"AGENTS.md"} {
			add(dir, filepath.Join(dir, name))
		}
	}
	rulesDir := filepath.Join(home, "rules")
	if entries, err := os.ReadDir(rulesDir); err == nil {
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			add(home, filepath.Join(rulesDir, name))
		}
	}
	return out
}

func discoverProjectInstructionPaths(root, workspace string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	root = filepath.Clean(root)
	ws := filepath.Clean(workspace)
	var dirs []string
	for d := ws; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == root || filepath.Dir(d) == d {
			break
		}
	}
	// root -> workspace order; closer to the working directory means higher priority
	for i := len(dirs) - 1; i >= 0; i-- {
		for _, name := range []string{"AGENTS.md", filepath.Join(ProjectConfigDir, "AGENTS.md")} {
			p := filepath.Join(dirs[i], name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				add(p)
			}
		}
	}
	// Project-level rules directory: .majortom/rules.
	if entries, err := os.ReadDir(filepath.Join(root, ".majortom", "rules")); err == nil {
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			add(filepath.Join(root, ".majortom", "rules", name))
		}
	}
	return out
}

// BuildInstructions discovers and loads global and project rules; an untrusted project only yields a notice, not the content.
func BuildInstructions(configPath string, cfg config.Config, workspace string) InstructionState {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		ws, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(ws); err == nil {
		ws = abs
	}
	root := ProjectRoot(ws)
	cfgDir := configDirFor(configPath)
	trusted := ProjectTrusted(configPath, cfg, ws)

	st := InstructionState{
		Trusted:     trusted,
		ProjectRoot: root,
		Workspace:   ws,
		Global:      discoverGlobalInstructions(cfgDir),
	}
	paths := discoverProjectInstructionPaths(root, ws)
	if trusted {
		for _, p := range paths {
			if f, ok := readInstructionFile("project", p, root); ok {
				st.Project = append(st.Project, f)
			}
		}
	} else {
		for _, p := range paths {
			if rel, err := filepath.Rel(root, p); err == nil {
				st.Untrusted = append(st.Untrusted, filepath.ToSlash(rel))
			} else {
				st.Untrusted = append(st.Untrusted, filepath.ToSlash(p))
			}
		}
	}

	var b strings.Builder
	hasContent := len(st.Global) > 0 || len(st.Project) > 0
	if hasContent {
		b.WriteString("# Workspace rules and instructions\n")
		b.WriteString("Follow the rules below. If they conflict with the user's instruction this turn, the user's explicit instruction wins; conflict priority: security and approval policy > role settings > project rules > global rules.\n")
		if len(st.Global) > 0 {
			b.WriteString("\n## Global rules\n")
			for _, f := range st.Global {
				fmt.Fprintf(&b, "\n### Source: %s\n%s\n", f.Display, f.Content)
			}
		}
		if len(st.Project) > 0 {
			b.WriteString("\n## Project rules\n")
			fmt.Fprintf(&b, "project root: %s\n", filepath.ToSlash(root))
			for _, f := range st.Project {
				fmt.Fprintf(&b, "\n### Source: %s\n%s\n", f.Display, f.Content)
			}
		}
	}
	if !trusted && len(st.Untrusted) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("# Project rules not loaded (project not trusted)\n")
		b.WriteString("Project rule files were found, but the current project is not trusted so their content was not loaded: ")
		b.WriteString(strings.Join(st.Untrusted, "、"))
		b.WriteString(".\nTo enable them, run /trust on in the TUI, set trust_project = true in the config, or set the MAJORTOM_TRUST_PROJECT=1 environment variable.\n")
	}
	st.Prompt = strings.TrimSpace(b.String())
	return st
}

// FormatInstructionSummary renders the /rules command output.
func FormatInstructionSummary(st InstructionState) string {
	var b strings.Builder
	if st.Trusted {
		fmt.Fprintf(&b, "project trust: trusted (%s)\n", filepath.ToSlash(st.ProjectRoot))
	} else {
		fmt.Fprintf(&b, "project trust: not trusted (%s)\n", filepath.ToSlash(st.ProjectRoot))
	}
	fmt.Fprintf(&b, "working directory: %s\n", filepath.ToSlash(st.Workspace))
	b.WriteString("global rules: ")
	if len(st.Global) == 0 {
		b.WriteString("(none)\n")
	} else {
		b.WriteString("\n")
		for _, f := range st.Global {
			fmt.Fprintf(&b, "  - %s [#%s]\n", f.Display, f.Hash)
		}
	}
	b.WriteString("project rules: ")
	if len(st.Project) == 0 && len(st.Untrusted) == 0 {
		b.WriteString("(none)\n")
	} else {
		b.WriteString("\n")
		for _, f := range st.Project {
			fmt.Fprintf(&b, "  - %s [#%s]\n", f.Display, f.Hash)
		}
		if !st.Trusted {
			for _, name := range st.Untrusted {
				fmt.Fprintf(&b, "  - %s (not loaded, project not trusted)\n", name)
			}
		}
	}
	b.WriteString("Supported files: ~/.majortom/AGENTS.md, ~/.majortom/rules/*.md; AGENTS.md or .mjt/AGENTS.md at the project root and subdirectories; <project root>/.majortom/rules/*.md")
	return b.String()
}
