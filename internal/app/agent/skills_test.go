package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverAndExpandSkills(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "demo-skill")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	skillMD := `---
name: demo-skill
description: 用 CLI 管理设备
---

# 使用演示技能

执行 demo exec <device> -- <cmd>。
参考 references/deploy.md。
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "references", "deploy.md"), []byte("# 部署\n内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "disk-check.md"), []byte("# 磁盘检查\n先用 df -h 看使用率"), 0o644); err != nil {
		t.Fatal(err)
	}
	skills := DiscoverSkills([]string{dir, dir})
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d: %+v", len(skills), skills)
	}
	sk, ok := FindSkill(skills, "demo-skill")
	if !ok || sk.Description != "用 CLI 管理设备" {
		t.Fatalf("unexpected skill: %+v ok=%v", sk, ok)
	}
	if !strings.Contains(sk.Body, "demo exec") || strings.Contains(sk.Body, "description:") {
		t.Fatalf("unexpected body: %q", sk.Body)
	}
	disk, ok := FindSkill(skills, "disk-check")
	if !ok || disk.Description != "先用 df -h 看使用率" {
		t.Fatalf("unexpected file skill: %+v ok=%v", disk, ok)
	}
	data, err := ReadSkillFile(sk, "references/deploy.md")
	if err != nil || !strings.Contains(string(data), "部署") {
		t.Fatalf("read skill file: %q err=%v", data, err)
	}
	if _, err := ReadSkillFile(sk, "../../etc/passwd"); err == nil {
		t.Fatal("expected path traversal error")
	}
	if _, err := ReadSkillFile(sk, "/etc/passwd"); err == nil {
		t.Fatal("expected absolute path error")
	}
	prompt := ExpandSkillPrompt(sk, "检查 web-01")
	if !strings.Contains(prompt, `name="demo-skill"`) || !strings.Contains(prompt, "检查 web-01") || !strings.Contains(prompt, "demo exec") {
		t.Fatalf("unexpected prompt: %s", prompt)
	}
	list := FormatSkillList(skills, []string{dir})
	if !strings.Contains(list, "/demo-skill") || !strings.Contains(list, "用 CLI 管理设备") {
		t.Fatalf("unexpected skill list: %s", list)
	}
}

func TestRuntimeExpandSlash(t *testing.T) {
	rt := &Runtime{Skills: []Skill{{Name: "demo-skill", Body: "执行演示步骤"}}}
	if expanded, name, ok := rt.ExpandSlash("/demo-skill 你好"); !ok || name != "demo-skill" || !strings.Contains(expanded, "执行演示步骤") || !strings.Contains(expanded, "你好") {
		t.Fatalf("expand /demo-skill failed: ok=%v name=%q expanded=%q", ok, name, expanded)
	}
	if expanded, _, ok := rt.ExpandSlash("/skill demo-skill 查一下"); !ok || !strings.Contains(expanded, "查一下") {
		t.Fatalf("expand /skill failed: %q", expanded)
	}
	if _, _, ok := rt.ExpandSlash("/unknown x"); ok {
		t.Fatal("unknown slash should not expand")
	}
}
