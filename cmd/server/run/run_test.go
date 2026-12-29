package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
)

func TestFirstRunNotice(t *testing.T) {
	notice := firstRunNotice("/tmp/x/config.toml", false)
	for _, want := range []string{"LLM 尚未配置", "/tmp/x/config.toml", "MAJORTOM_API_KEY", "majortom init"} {
		if !strings.Contains(notice, want) {
			t.Errorf("firstRunNotice missing %q:\n%s", want, notice)
		}
	}
	// On a TTY the notice points at the in-app wizard instead of hand-editing the file.
	tuiNotice := firstRunNotice("/tmp/x/config.toml", true)
	for _, want := range []string{"/setup", "/tmp/x/config.toml"} {
		if !strings.Contains(tuiNotice, want) {
			t.Errorf("firstRunNotice(inTUI) missing %q:\n%s", want, tuiNotice)
		}
	}
}

func TestParseFlagsAndConfig(t *testing.T) {
	f, err := parseFlags([]string{"--model", "m1", "--yes", "check", "web-01"})
	if err != nil {
		t.Fatal(err)
	}
	if f.model != "m1" || !f.yes || strings.Join(f.positional, " ") != "check web-01" {
		t.Fatalf("unexpected flags: %+v", f)
	}
	t.Setenv("MAJORTOM_MODEL", "env-model")
	cfg, err := agent.LoadConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "openai" || cfg.Model != "env-model" || cfg.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestProviderURLNormalization(t *testing.T) {
	cases := []struct {
		provider, in, want string
	}{
		{"openai", "https://api.openai.com/v1", "https://api.openai.com/v1"},
		{"anthropic", "https://api.openai.com/v1", "https://api.anthropic.com"},
		{"openai", "https://api.anthropic.com", "https://api.openai.com/v1"},
		{"anthropic", "http://8.138.43.126:8089/llm/v1", "http://8.138.43.126:8089/llm/anthropic/v1"},
		{"openai", "http://8.138.43.126:8089/llm/anthropic/v1", "http://8.138.43.126:8089/llm/v1"},
		{"anthropic", "https://example.com/llm/v1/", "https://example.com/llm/anthropic/v1"},
	}
	for _, c := range cases {
		if got := agent.NormalizeProviderURL(c.provider, c.in); got != c.want {
			t.Errorf("agent.NormalizeProviderURL(%q, %q) = %q, want %q", c.provider, c.in, got, c.want)
		}
	}
	// Auto-correct when the config has provider=anthropic but base_url still uses the gateway OpenAI prefix
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("provider = \"anthropic\"\nbase_url = \"http://127.0.0.1:8089/llm/v1\"\nmodel = \"m\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := agent.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "http://127.0.0.1:8089/llm/anthropic/v1" {
		t.Fatalf("normalized base_url = %q", cfg.BaseURL)
	}
}

func TestMaxStepsZeroMeansUnlimited(t *testing.T) {
	t.Setenv("MAJORTOM_MAX_STEPS", "")
	dir := t.TempDir()

	// Missing key defaults to unlimited (0).
	cfg, err := agent.LoadConfig(filepath.Join(dir, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSteps != 0 {
		t.Fatalf("default MaxSteps = %d, want 0 (unlimited)", cfg.MaxSteps)
	}

	// Explicit 0 in config.toml means unlimited and must not be coerced back to 24.
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("model = \"m\"\nmax_steps = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = agent.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSteps != 0 {
		t.Fatalf("config max_steps=0 => MaxSteps = %d, want 0 (unlimited)", cfg.MaxSteps)
	}

	// Negative values normalize to 0 (unlimited).
	if err := os.WriteFile(cfgPath, []byte("model = \"m\"\nmax_steps = -3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = agent.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSteps != 0 {
		t.Fatalf("config max_steps=-3 => MaxSteps = %d, want 0 (unlimited)", cfg.MaxSteps)
	}

	// Environment override accepts 0 as unlimited.
	t.Setenv("MAJORTOM_MAX_STEPS", "0")
	cfg, err = agent.LoadConfig(filepath.Join(dir, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSteps != 0 {
		t.Fatalf("MAJORTOM_MAX_STEPS=0 => MaxSteps = %d, want 0", cfg.MaxSteps)
	}
	t.Setenv("MAJORTOM_MAX_STEPS", "")

	// CLI flag accepts 0 and overrides the config; negative is rejected.
	f, err := parseFlags([]string{"--max-steps", "0", "task"})
	if err != nil {
		t.Fatalf("parseFlags(--max-steps 0): %v", err)
	}
	if !f.maxStepsSet || f.maxSteps != 0 {
		t.Fatalf("--max-steps 0 => %+v, want maxStepsSet=true maxSteps=0", f)
	}
	cfg.MaxSteps = 24
	applyFlagOverrides(&cfg, f)
	if cfg.MaxSteps != 0 {
		t.Fatalf("applyFlagOverrides(--max-steps 0) => %d, want 0", cfg.MaxSteps)
	}
	if _, err := parseFlags([]string{"--max-steps", "-1"}); err == nil {
		t.Fatal("parseFlags(--max-steps -1) should fail")
	}
}

func TestParseFlagsSession(t *testing.T) {
	f, err := parseFlags([]string{"--session", "sess-1"})
	if err != nil {
		t.Fatalf("parseFlags(--session): %v", err)
	}
	if f.resume != "sess-1" {
		t.Fatalf("resume = %q, want sess-1", f.resume)
	}
	f, err = parseFlags([]string{"--session=sess-2"})
	if err != nil {
		t.Fatalf("parseFlags(--session=): %v", err)
	}
	if f.resume != "sess-2" {
		t.Fatalf("inline resume = %q, want sess-2", f.resume)
	}
	if _, err := parseFlags([]string{"--session"}); err == nil {
		t.Fatal("parseFlags(--session) without value should fail")
	}
}
