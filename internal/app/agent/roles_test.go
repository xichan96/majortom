package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRolesDiscoveredFromConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("MAJORTOM_ROLES", "")
	rolesDir := filepath.Join(dir, ".config", "majortom", "roles")
	if err := os.MkdirAll(rolesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rolesDir, "dev.md"), []byte("---\nname: dev\ndescription: 自定义开发\nmodel: dev-model\n---\n你是自定义开发角色"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rolesDir, "netops.md"), []byte("---\nname: netops\ndescription: 网络运维\n---\n你是网络运维专家"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, ".config", "majortom", "config.toml")
	all := DiscoverRoles(cfgPath)
	dev, ok := FindRole(all, "dev")
	if !ok || !strings.Contains(dev.Prompt, "自定义开发") || dev.Model != "dev-model" {
		t.Fatalf("override failed: %+v", dev)
	}
	netops, ok := FindRole(all, "netops")
	if !ok || !strings.Contains(netops.Prompt, "网络运维专家") {
		t.Fatalf("custom role missing: %+v", netops)
	}
	rt := &Runtime{Config: Config{Provider: "openai", BaseURL: "https://api.openai.com/v1", Model: "m1", DataDir: dir}, ConfigPath: cfgPath, Store: &Store{Dir: dir}, Agent: &Agent{}, Toolbox: &Toolbox{}}
	rt.RefreshRoles()
	if err := rt.SetRole("netops"); err != nil {
		t.Fatal(err)
	}
	if rt.ActiveRole != "netops" {
		t.Fatalf("SetRole failed: active=%q", rt.ActiveRole)
	}
	if r, ok := rt.ActiveRoleInfo(); !ok || !strings.Contains(r.Prompt, "网络运维专家") {
		t.Fatalf("ActiveRoleInfo = %+v ok=%v", r, ok)
	}
	if err := rt.SetRole("no-such-role"); err == nil {
		t.Fatal("expected unknown role error")
	}
	if err := rt.SetRole("dev"); err != nil || rt.Config.Model != "dev-model" {
		t.Fatalf("role model switch failed: %v model=%s", err, rt.Config.Model)
	}
}

func TestSplitRoleMention(t *testing.T) {
	name, rest, ok := SplitRoleMention("@dev 修复一下测试")
	if !ok || name != "dev" || rest != "修复一下测试" {
		t.Fatalf("unexpected: %q %q %v", name, rest, ok)
	}
	name, rest, ok = SplitRoleMention("@ops")
	if !ok || name != "ops" || rest != "" {
		t.Fatalf("unexpected: %q %q %v", name, rest, ok)
	}
	if _, _, ok := SplitRoleMention("user@example.com"); ok {
		t.Fatal("email should not be role mention")
	}
	if _, _, ok := SplitRoleMention("@bad!role x"); ok {
		t.Fatal("invalid role token")
	}
}

func TestRolePackFieldsAndScopedSkills(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("MAJORTOM_ROLES", "")
	roleDir := filepath.Join(dir, ".config", "majortom", "roles", "custom")
	skillDir := filepath.Join(roleDir, "skills", "helm-ops")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	roleMD := `---
name: custom
description: 自定义角色
skills: helm-ops, ops-cli
allow_tools: Read, Glob, Bash, mcp__*
deny_tools: Write
memory_namespace: custom-mem
---
你是自定义角色`
	if err := os.WriteFile(filepath.Join(roleDir, "role.md"), []byte(roleMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: helm-ops\ndescription: Helm 运维\n---\n检查 helm release"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, ".config", "majortom", "config.toml")
	rt := &Runtime{Config: Config{Provider: "openai", BaseURL: "https://api.openai.com/v1", Model: "m", DataDir: dir}, ConfigPath: cfgPath, Store: &Store{Dir: dir}, Agent: &Agent{}, Toolbox: &Toolbox{}}
	rt.RefreshRoles()
	r, ok := FindRole(rt.Roles, "custom")
	if !ok || len(r.Skills) != 2 || len(r.AllowTools) != 4 || len(r.DenyTools) != 1 || r.MemoryNamespace != "custom-mem" {
		t.Fatalf("role pack parse failed: %+v", r)
	}
	if err := rt.SetRole("custom"); err != nil {
		t.Fatal(err)
	}
	if _, ok := FindSkill(rt.Skills, "helm-ops"); !ok {
		t.Fatalf("role-scoped skill not discovered: %+v", rt.Skills)
	}
	summary := rt.ToolSummary()
	for _, want := range []string{"Read", "Bash", "Glob"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("role tool summary missing %s:\n%s", want, summary)
		}
	}
	for _, banned := range []string{"Write", "WebSearch"} {
		if strings.Contains(summary, banned) {
			t.Fatalf("role tool summary should hide %s:\n%s", banned, summary)
		}
	}
}
