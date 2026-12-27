package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// Skill is a local skill (directory form <name>/SKILL.md, or a single Markdown file).
type Skill struct {
	Name        string
	Description string
	Body        string
	Path        string
	Dir         string // resource directory of a directory-based skill; empty for single-file skills
}

// SkillSearchDirs returns the skill search directories (deduplicated, in priority order):
// each skill is its own directory <skills-dir>/<skill-name>/SKILL.md and may ship references/, scripts/, assets/.
//
// Order: MAJORTOM_SKILLS env → project ./.majortom/skills → project ./.claude/skills
// → user ~/.majortom/skills → <configDir>/skills (legacy config) → user ~/.claude/skills
// → ../skills next to the executable (skills shipped with the repo).
func SkillSearchDirs(configPath string) []string {
	cwd, _ := os.Getwd()
	return SearchDirsFor(configPath, cwd)
}

// SearchDirsFor is SkillSearchDirs with an explicit project directory: the runtime passes its
// working directory so the project-level skill dirs follow a /cd switch instead of the process cwd.
func SearchDirsFor(configPath, workspace string) []string {
	collector := &dirList{}
	// Skills directory: MAJORTOM_SKILLS.
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_SKILLS")); v != "" {
		for _, p := range filepath.SplitList(v) {
			collector.add(p)
		}
	}
	project := strings.TrimSpace(workspace)
	if project == "" {
		project, _ = os.Getwd()
	}
	collector.add(filepath.Join(project, ".majortom", "skills"))
	collector.add(filepath.Join(project, ".claude", "skills"))
	collector.add(filepath.Join(config.MajortomHome(), "skills"))
	cfgDir := config.MajortomHome()
	if strings.TrimSpace(configPath) != "" {
		cfgDir = filepath.Dir(configPath)
	}
	collector.add(filepath.Join(cfgDir, "skills"))
	if home, err := os.UserHomeDir(); err == nil {
		collector.add(filepath.Join(home, ".claude", "skills"))
	}
	if self, err := os.Executable(); err == nil {
		collector.add(filepath.Join(filepath.Dir(self), "..", "skills"))
	}
	return collector.dirs
}

// dirList collects existing directories, expanded to absolute paths and deduplicated in
// first-seen order.
type dirList struct{ dirs []string }

func (l *dirList) add(d string) {
	d = strings.TrimSpace(d)
	if d == "" {
		return
	}
	d = util.ExpandHomePath(d)
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	// Every candidate is a directory the caller asked to search (env var, project dir, home,
	// executable-relative); this only probes whether it exists, it reads nothing.
	if st, err := os.Stat(d); err != nil || !st.IsDir() { //nolint:gosec // G703: see comment above
		return
	}
	for _, e := range l.dirs {
		if e == d {
			return
		}
	}
	l.dirs = append(l.dirs, d)
}

// DefaultSkillsDir returns the majortom skills directory (~/.majortom/skills).
func DefaultSkillsDir() string {
	return filepath.Join(config.MajortomHome(), "skills")
}

// DiscoverSkills scans the directories for skills; when names collide the first directory wins.
func DiscoverSkills(dirs []string) []Skill {
	seen := map[string]bool{}
	var skills []Skill
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			var sk Skill
			ok := false
			if e.IsDir() {
				skillPath := filepath.Join(dir, e.Name(), "SKILL.md")
				if st, err := os.Stat(skillPath); err == nil && !st.IsDir() {
					sk, ok = parseSkillFile(skillPath, e.Name())
					sk.Dir = filepath.Join(dir, e.Name())
				}
			} else if strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				skillPath := filepath.Join(dir, e.Name())
				fallback := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
				sk, ok = parseSkillFile(skillPath, fallback)
			}
			if !ok {
				continue
			}
			key := strings.ToLower(sk.Name)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			skills = append(skills, sk)
		}
	}
	sort.SliceStable(skills, func(i, j int) bool {
		return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name)
	})
	return skills
}

func parseSkillFile(path, fallbackName string) (Skill, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	name, desc := "", ""
	body := text
	if strings.HasPrefix(text, "---\n") {
		rest := text[len("---\n"):]
		if idx := strings.Index(rest, "\n---"); idx >= 0 {
			head := rest[:idx]
			tail := rest[idx+len("\n---"):]
			tail = strings.TrimPrefix(tail, "\n")
			body = tail
			for _, line := range strings.Split(head, "\n") {
				kv := strings.SplitN(line, ":", 2)
				if len(kv) != 2 {
					continue
				}
				key := strings.ToLower(strings.TrimSpace(kv[0]))
				val := strings.Trim(strings.TrimSpace(kv[1]), `"'`)
				switch key {
				case "name":
					name = val
				case "description":
					desc = val
				}
			}
		}
	}
	body = strings.TrimSpace(body)
	if name == "" {
		name = fallbackName
	}
	if name == "" {
		return Skill{}, false
	}
	if desc == "" {
		desc = firstSkillDesc(body)
	}
	return Skill{
		Name:        name,
		Description: desc,
		Body:        body,
		Path:        path,
	}, true
}

func firstSkillDesc(body string) string {
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "```") || strings.HasPrefix(t, ">") {
			continue
		}
		r := []rune(t)
		if len(r) > 140 {
			t = string(r[:140]) + "…"
		}
		return t
	}
	return ""
}

// FindSkill looks up a skill by name (case-insensitive).
func FindSkill(skills []Skill, name string) (Skill, bool) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	for _, s := range skills {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return Skill{}, false
}

// FormatSkillList formats the skill list.
func FormatSkillList(skills []Skill, skillDirs []string) string {
	if len(skills) == 0 {
		msg := "(no skills found)\nPut skills at <data-dir>/skills/<name>/SKILL.md, or point MAJORTOM_SKILLS at a skills directory."
		if len(skillDirs) > 0 {
			msg += "\nsearch directories: " + strings.Join(skillDirs, ", ")
		}
		return msg
	}
	var b strings.Builder
	b.WriteString("Available skills (invoke with /<skill> <task>, or /skill <name> <task>):\n")
	for _, s := range skills {
		fmt.Fprintf(&b, "  /%s", s.Name)
		if s.Description != "" {
			fmt.Fprintf(&b, " — %s", s.Description)
		}
		b.WriteString("\n")
		if s.Path != "" {
			fmt.Fprintf(&b, "      %s\n", s.Path)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// ExpandSkillPrompt expands the skill content into the prompt sent to the model.
func ExpandSkillPrompt(sk Skill, args string) string {
	var b strings.Builder
	b.WriteString("Follow the skill instructions below to complete the user's request.\n\n")
	fmt.Fprintf(&b, "<skill name=%q>\n%s\n</skill>\n", sk.Name, sk.Body)
	if sk.Dir != "" {
		fmt.Fprintf(&b, "\nSkill resource directory: %s (if the skill instructions reference relative paths, read them with the skill_read tool)\n", sk.Dir)
	}
	if strings.TrimSpace(args) != "" {
		fmt.Fprintf(&b, "\nUser request: %s\n", strings.TrimSpace(args))
	}
	return b.String()
}

// SplitSlashCommand splits "/name rest..." into name and rest.
func SplitSlashCommand(input string) (name, rest string) {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, "/") {
		return "", input
	}
	body := strings.TrimPrefix(input, "/")
	if idx := strings.IndexAny(body, " \t\n"); idx >= 0 {
		return body[:idx], strings.TrimSpace(body[idx+1:])
	}
	return body, ""
}

// LooksLikeSlashCommand reports whether input starts with a slash command name such as
// "/help" or "/attach /tmp/a.png", as opposed to an absolute path like "/Users/me/a.txt".
func LooksLikeSlashCommand(input string) bool {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, "/") {
		return false
	}
	head := input
	if i := strings.IndexAny(head, " \t\n"); i >= 0 {
		head = head[:i]
	}
	body := strings.TrimPrefix(head, "/")
	return body != "" && !strings.Contains(body, "/")
}

// ReadSkillFile reads a resource file inside a directory-based skill (confined to the skill directory).
func ReadSkillFile(sk Skill, rel string) ([]byte, error) {
	if sk.Dir == "" {
		return nil, errors.New("this skill has no attached resource directory")
	}
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return nil, errors.New("path must not be empty")
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil, errors.New("invalid path")
	}
	full := filepath.Join(sk.Dir, clean)
	if relPath, err := filepath.Rel(sk.Dir, full); err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return nil, errors.New("path escapes the skill directory")
	}
	st, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, errors.New("target is a directory")
	}
	if st.Size() > 1<<20 {
		return nil, fmt.Errorf("file too large (%d bytes, limit 1 MiB)", st.Size())
	}
	return os.ReadFile(full)
}
