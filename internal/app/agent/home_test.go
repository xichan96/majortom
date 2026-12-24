package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureMajortomHomeScaffold(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MAJORTOM_HOME", "")
	t.Setenv("MAJORTOM_CONFIG", "")
	t.Setenv("MAJORTOM_DATA_DIR", "")

	wantHome := filepath.Join(home, ".majortom")
	if got := MajortomHome(); got != wantHome {
		t.Fatalf("MajortomHome() = %q, want %q", got, wantHome)
	}
	if got := DefaultConfigPath(); got != filepath.Join(wantHome, "config.toml") {
		t.Fatalf("DefaultConfigPath() = %q, want ~/.majortom/config.toml", got)
	}

	if err := EnsureMajortomHome(); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"AGENTS.md",
		"skills", "agents", "rules", "hooks",
		"hosts", "runbooks", "incidents", "corrections", "sessions",
	} {
		if !pathExists(filepath.Join(wantHome, rel)) {
			t.Fatalf("missing %s in ~/.majortom", rel)
		}
	}

	cfg, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != wantHome {
		t.Fatalf("unexpected config data_dir=%q", cfg.DataDir)
	}

	// 再次调用保持幂等
	if err := EnsureMajortomHome(); err != nil {
		t.Fatal(err)
	}
}

func TestMajortomHomeSkillsRolesAndRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MAJORTOM_HOME", "")
	t.Setenv("MAJORTOM_CONFIG", "")
	t.Setenv("MAJORTOM_SKILLS", "")
	t.Setenv("MAJORTOM_ROLES", "")

	majortom := filepath.Join(home, ".majortom")
	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(majortom, "skills", "demo-skill", "SKILL.md"), "---\nname: demo-skill\ndescription: 演示\n---\n执行演示步骤")
	write(filepath.Join(majortom, "agents", "netops.md"), "---\nname: netops\ndescription: 网络\n---\n你是网络专家")
	write(filepath.Join(majortom, "rules", "extra.md"), "extra home rule")
	cfgPath := filepath.Join(majortom, "config.toml")
	rt := &Runtime{Config: Config{DataDir: majortom}, ConfigPath: cfgPath, Store: &Store{Dir: majortom}, Agent: &Agent{}, Toolbox: &Toolbox{}}
	if skills := rt.RefreshSkills(); len(skills) == 0 || skills[0].Name != "demo-skill" {
		t.Fatalf("skill in ~/.majortom/skills not discovered: %+v", skills)
	}
	if _, ok := FindSkill(rt.Skills, "demo-skill"); !ok {
		t.Fatalf("demo-skill missing: %+v", rt.Skills)
	}
	if all := DiscoverRoles(cfgPath); func() bool {
		r, ok := FindRole(all, "netops")
		return ok && strings.Contains(r.Prompt, "网络专家")
	}() == false {
		t.Fatalf("role in ~/.majortom/agents not discovered: %+v", all)
	}
	st := BuildInstructions(cfgPath, Config{}, t.TempDir())
	if !strings.Contains(st.Prompt, "extra home rule") {
		t.Fatalf("rule in ~/.majortom/rules not discovered:\n%s", st.Prompt)
	}
}

func TestMajortomHomeEnvOverride(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-home")
	t.Setenv("MAJORTOM_HOME", custom)
	if got := MajortomHome(); got != custom {
		t.Fatalf("MajortomHome() = %q, want %q", got, custom)
	}
	if err := EnsureMajortomHome(); err != nil {
		t.Fatal(err)
	}
	if !pathExists(filepath.Join(custom, "skills")) || !pathExists(filepath.Join(custom, "AGENTS.md")) {
		t.Fatalf("custom MAJORTOM_HOME not scaffolded: %s", custom)
	}
}

// MAJORTOM_* 环境变量覆盖配置。
func TestEnvOverride(t *testing.T) {
	t.Setenv("MAJORTOM_MODEL", "majortom-model")
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "majortom-model" {
		t.Fatalf("MAJORTOM_MODEL override failed: %q", cfg.Model)
	}
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
