package role

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// Role 是一个角色提示词（系统提示词模板）。
type Role struct {
	Name            string
	Description     string
	Model           string   // 可选：切换角色时自动切换模型
	Principle       string   // 可选：核心工作原则（一句话）
	Skills          []string // 角色默认技能（多个）
	AllowTools      []string // 工具白名单，支持前缀通配如 mcp__*
	DenyTools       []string // 工具黑名单，优先于白名单
	MemoryNamespace string   // 可选：记忆命名空间（预留给多角色/多用户隔离）
	Prompt          string
	Path            string
	Dir             string // 角色目录（目录型角色，可带 skills/ 子目录）
	Builtin         bool
}

// RoleSearchDirs 返回自定义角色搜索目录：
// MAJORTOM_ROLES → <configDir>/roles → ~/.majortom/agents → ~/.majortom/roles
// → ./.majortom/agents → ./.majortom/roles → ./.claude/agents → ./.claude/roles
// → ~/.claude/agents → ~/.claude/roles。
func RoleSearchDirs(configPath string) []string {
	cwd, _ := os.Getwd()
	return SearchDirsFor(configPath, cwd)
}

// SearchDirsFor 是带显式项目目录的 RoleSearchDirs：运行时传入自己的工作目录，
// 这样 /cd 切换目录后项目级角色目录会跟着变化，而不是跟随进程 cwd。
func SearchDirsFor(configPath, workspace string) []string {
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		d = util.ExpandHomePath(d)
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return
		}
		for _, e := range dirs {
			if e == d {
				return
			}
		}
		dirs = append(dirs, d)
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_ROLES")); v != "" {
		for _, p := range filepath.SplitList(v) {
			add(p)
		}
	}
	cfgDir := config.MajortomHome()
	if strings.TrimSpace(configPath) != "" {
		cfgDir = filepath.Dir(configPath)
	}
	add(filepath.Join(cfgDir, "roles"))
	add(filepath.Join(config.MajortomHome(), "agents"))
	add(filepath.Join(config.MajortomHome(), "roles"))
	project := projectDir(workspace)
	if project != "" {
		add(filepath.Join(project, ".majortom", "agents"))
		add(filepath.Join(project, ".majortom", "roles"))
		add(filepath.Join(project, ".claude", "agents"))
		add(filepath.Join(project, ".claude", "roles"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".claude", "agents"))
		add(filepath.Join(home, ".claude", "roles"))
	}
	return dirs
}

// projectDir resolves the project base directory: the explicit workspace when given,
// otherwise the process cwd.
func projectDir(workspace string) string {
	if p := strings.TrimSpace(workspace); p != "" {
		return p
	}
	cwd, _ := os.Getwd()
	return cwd
}

// DefaultRolesDir 返回 majortom 角色目录（~/.majortom/agents）。
func DefaultRolesDir() string {
	return filepath.Join(config.MajortomHome(), "agents")
}

// DiscoverRoles 从配置目录（~/.majortom/agents、~/.majortom/roles 等）发现角色。
func DiscoverRoles(configPath string) []Role {
	cwd, _ := os.Getwd()
	return DiscoverRolesFor(configPath, cwd)
}

// DiscoverRolesFor 从配置目录与指定项目目录（.majortom/agents 等）发现角色。
func DiscoverRolesFor(configPath, workspace string) []Role {
	byName := map[string]Role{}
	var order []string
	addRole := func(r Role) {
		key := strings.ToLower(r.Name)
		if _, exists := byName[key]; !exists {
			order = append(order, key)
		}
		byName[key] = r
	}
	// 自定义优先：先扫描到的目录覆盖后面的同名角色
	for _, dir := range SearchDirsFor(configPath, workspace) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			r, ok := roleFromEntry(dir, e)
			if !ok {
				continue
			}
			if _, exists := byName[strings.ToLower(r.Name)]; exists {
				continue // 高优先级目录已经定义同名角色
			}
			addRole(r)
		}
	}
	roles := make([]Role, 0, len(byName))
	for _, key := range order {
		roles = append(roles, byName[key])
	}
	sortRoles(roles)
	return roles
}

// roleFromEntry 从目录项解析一个角色：目录型角色读取 ROLE.md / role.md / AGENT.md，
// 单文件角色读取 <name>.md。
func roleFromEntry(dir string, e os.DirEntry) (Role, bool) {
	var path, fallback, roleDir string
	if e.IsDir() {
		for _, name := range []string{"ROLE.md", "role.md", "AGENT.md", "AGENT.markdown"} {
			p := filepath.Join(dir, e.Name(), name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				path = p
				break
			}
		}
		fallback = e.Name()
		roleDir = filepath.Join(dir, e.Name())
	} else if strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
		path = filepath.Join(dir, e.Name())
		fallback = strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
	}
	if path == "" {
		return Role{}, false
	}
	// path is built from a role search directory and one directory entry name: the caller
	// already decided which directories are role roots.
	raw, err := os.ReadFile(path) //nolint:gosec // G304: see comment above
	if err != nil {
		return Role{}, false
	}
	r, ok := parseRole(string(raw), fallback)
	if !ok {
		return Role{}, false
	}
	r.Path = path
	r.Dir = roleDir
	r.Builtin = false
	return r, true
}

func sortRoles(roles []Role) {
	sort.SliceStable(roles, func(i, j int) bool {
		return strings.ToLower(roles[i].Name) < strings.ToLower(roles[j].Name)
	})
}

func splitCSVList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == ';' }) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseRole(text, fallbackName string) (Role, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	name, desc, model, principle := "", "", "", ""
	extra := map[string]string{}
	body := text
	if strings.HasPrefix(text, "---\n") {
		rest := text[len("---\n"):]
		if idx := strings.Index(rest, "\n---"); idx >= 0 {
			head := rest[:idx]
			tail := strings.TrimPrefix(rest[idx+len("\n---"):], "\n")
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
				case "model":
					model = val
				case "principle":
					principle = val
				}
				if key == "skills" || key == "allow_tools" || key == "deny_tools" || key == "memory_namespace" {
					// 同名 key 可以重复出现（一行一项），按逗号/换行累积而不是覆盖。
					if prev := extra[key]; prev != "" {
						extra[key] = prev + "," + val
					} else {
						extra[key] = val
					}
				}
			}
		}
	}
	body = strings.TrimSpace(body)
	if name == "" {
		name = fallbackName
	}
	if name == "" || body == "" {
		return Role{}, false
	}
	return Role{
		Name: name, Description: desc, Model: model, Prompt: body, Principle: principle,
		Skills:          splitCSVList(extra["skills"]),
		AllowTools:      splitCSVList(extra["allow_tools"]),
		DenyTools:       splitCSVList(extra["deny_tools"]),
		MemoryNamespace: strings.TrimSpace(extra["memory_namespace"]),
	}, true
}

// FindRole 按名称查找角色（忽略大小写，允许带 @ 前缀）。
func FindRole(roles []Role, name string) (Role, bool) {
	name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "@")
	for _, r := range roles {
		if strings.EqualFold(r.Name, name) {
			return r, true
		}
	}
	return Role{}, false
}

// FormatRoleList 格式化角色列表。
func FormatRoleList(roles []Role, active string) string {
	var b strings.Builder
	b.WriteString("Available roles (use @<role> <task> or /role <role> to switch):\n")
	for _, r := range roles {
		mark := "  "
		if strings.EqualFold(r.Name, active) {
			mark = "❯ "
		}
		fmt.Fprintf(&b, "%s@%s", mark, r.Name)
		if r.Description != "" {
			fmt.Fprintf(&b, " — %s", r.Description)
		}
		if r.Model != "" {
			fmt.Fprintf(&b, " [model: %s]", r.Model)
		}
		if len(r.Skills) > 0 {
			fmt.Fprintf(&b, " [skills: %s]", strings.Join(r.Skills, ", "))
		}
		if r.Path != "" {
			fmt.Fprintf(&b, " (%s)", r.Path)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// SplitRoleMention 解析行首的 @角色名，返回角色名与剩余任务文本。
func SplitRoleMention(input string) (name, rest string, ok bool) {
	t := strings.TrimSpace(input)
	if !strings.HasPrefix(t, "@") || len(t) < 2 {
		return "", "", false
	}
	token := t[1:]
	rest = ""
	if idx := strings.IndexAny(token, " \t\n"); idx >= 0 {
		rest = strings.TrimSpace(token[idx+1:])
		token = token[:idx]
	}
	if token == "" {
		return "", "", false
	}
	for _, r := range token {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return "", "", false
		}
	}
	return token, rest, true
}

// InvalidRoleError reports whether err is an unknown-role error (for UI display).
func InvalidRoleError(err error) bool {
	return err != nil && (strings.HasPrefix(err.Error(), "unknown role"))
}

// RoleSkillDirs 返回当前角色专属技能目录（<roles-dir>/<role>/skills）。
func RoleSkillDirs(configPath, roleName string) []string {
	cwd, _ := os.Getwd()
	return SkillDirsFor(configPath, roleName, cwd)
}

// SkillDirsFor 是带显式项目目录的 RoleSkillDirs，使角色专属技能目录跟随运行时工作目录。
func SkillDirsFor(configPath, roleName, workspace string) []string {
	if strings.TrimSpace(roleName) == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, base := range SearchDirsFor(configPath, workspace) {
		for _, cand := range []string{
			filepath.Join(base, roleName, "skills"),
			filepath.Join(base, roleName, "Skills"),
		} {
			if st, err := os.Stat(cand); err == nil && st.IsDir() && !seen[cand] {
				seen[cand] = true
				out = append(out, cand)
			}
		}
	}
	return out
}
