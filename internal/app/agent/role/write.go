package role

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/xichan96/majortom/internal/config"
)

// roleNamePattern 限定可用作角色文件名的角色名：字母数字开头，长度不超过 64。
var roleNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidName reports whether name can be used as a role name (and file name).
func ValidName(name string) bool { return roleNamePattern.MatchString(strings.TrimSpace(name)) }

// RolesDirFor returns the user-editable roles directory for a config path: <configDir>/roles.
// It is the highest-priority custom role directory (after MAJORTOM_ROLES), so a file written
// there shadows same-named roles from lower-priority directories.
func RolesDirFor(configPath string) string {
	dir := config.MajortomHome()
	if strings.TrimSpace(configPath) != "" {
		dir = filepath.Dir(configPath)
	}
	return filepath.Join(dir, "roles")
}

// FileFor returns the editable role file path for name.
func FileFor(configPath, name string) string {
	return filepath.Join(RolesDirFor(configPath), strings.ToLower(strings.TrimSpace(name))+".md")
}

// ParseRoleContent parses a role markdown document (optional frontmatter + prompt body).
func ParseRoleContent(text, fallbackName string) (Role, error) {
	r, ok := parseRole(text, fallbackName)
	if !ok {
		return Role{}, errors.New("invalid role content: a non-empty prompt body is required (frontmatter optional)")
	}
	return r, nil
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\r", " ")), " ")
}

// FormatRoleFile renders a role as a markdown document (frontmatter + prompt body).
func FormatRoleFile(r Role) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", strings.TrimSpace(r.Name))
	if v := singleLine(r.Description); v != "" {
		fmt.Fprintf(&b, "description: %s\n", v)
	}
	if v := singleLine(r.Model); v != "" {
		fmt.Fprintf(&b, "model: %s\n", v)
	}
	if v := singleLine(r.Principle); v != "" {
		fmt.Fprintf(&b, "principle: %s\n", v)
	}
	if len(r.Skills) > 0 {
		fmt.Fprintf(&b, "skills: %s\n", strings.Join(r.Skills, ", "))
	}
	if len(r.AllowTools) > 0 {
		fmt.Fprintf(&b, "allow_tools: %s\n", strings.Join(r.AllowTools, ", "))
	}
	if len(r.DenyTools) > 0 {
		fmt.Fprintf(&b, "deny_tools: %s\n", strings.Join(r.DenyTools, ", "))
	}
	if v := singleLine(r.MemoryNamespace); v != "" {
		fmt.Fprintf(&b, "memory_namespace: %s\n", v)
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(r.Prompt))
	b.WriteString("\n")
	return b.String()
}

// SaveRoleFile validates content and writes it to the user-editable roles directory
// (<configDir>/roles/<name>.md, 0600). The frontmatter name must match name.
func SaveRoleFile(configPath, name, content string) (string, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if !ValidName(name) {
		return "", fmt.Errorf("invalid role name %q: only letters, digits, hyphens and underscores are allowed, up to 64 characters", name)
	}
	parsed, err := ParseRoleContent(content, name)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(parsed.Name, name) {
		return "", fmt.Errorf("frontmatter name %q does not match file name %q", parsed.Name, name)
	}
	path := FileFor(configPath, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("failed to create role directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(strings.TrimRight(content, "\n")+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("failed to write role file: %w", err)
	}
	return path, nil
}
