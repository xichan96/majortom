package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
)

// newUnconfiguredRuntime builds a runtime with no model configured (fresh install).
// It returns the runtime and the config.toml path it writes to.
func newUnconfiguredRuntime(t *testing.T) (*agent.Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MAJORTOM_HOME", filepath.Join(dir, "home"))
	t.Setenv("MAJORTOM_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	cfg := agent.Config{
		Provider: "openai", BaseURL: "https://api.openai.com/v1", Model: "",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: filepath.Join(dir, "data"),
		CompressThreshold: 100000,
	}
	cfgPath := filepath.Join(dir, "config.toml")
	rt, err := agent.NewRuntime(agent.Options{
		Config: cfg, ConfigPath: cfgPath, Workspace: dir, Out: io.Discard,
	})
	if err != nil {
		t.Fatalf("NewRuntime without model: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt, cfgPath
}

func typeString(m *model, s string) {
	for _, r := range s {
		m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// TestSetupWizardOpensWhenModelMissing verifies a fresh install lands in the in-app wizard.
func TestSetupWizardOpensWhenModelMissing(t *testing.T) {
	rt, _ := newUnconfiguredRuntime(t)
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	if m.setup == nil {
		t.Fatal("setup wizard should open when no model is configured")
	}
	if m.setup.step != setupProvider {
		t.Fatalf("wizard should start at the provider step, got %v", m.setup.step)
	}
	if view := m.View(); !strings.Contains(view, "Setup LLM") {
		t.Fatalf("view should render the wizard panel:\n%s", view)
	}

	// Esc cancels without changing the config.
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.setup != nil {
		t.Fatal("esc should close the wizard")
	}
	if rt.Config.Model != "" {
		t.Fatalf("cancel must not set a model, got %q", rt.Config.Model)
	}
}

// TestSetupWizardConfiguresAndPersists walks the wizard and checks the runtime + config.toml.
func TestSetupWizardConfiguresAndPersists(t *testing.T) {
	rt, cfgPath := newUnconfiguredRuntime(t)
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	// provider: accept the prefilled openai
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	// base_url: accept the prefilled default
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	// model
	typeString(m, "gpt-4o-mini")
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	// api_key
	typeString(m, "sk-test-123")
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})

	if m.setup != nil {
		t.Fatalf("wizard should finish after the api key step, still at %v (%s)", m.setup.step, m.setup.errMsg)
	}
	if rt.Config.Model != "gpt-4o-mini" || rt.Config.APIKey != "sk-test-123" {
		t.Fatalf("runtime config not applied: %+v", rt.Config)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	if !strings.Contains(string(raw), "gpt-4o-mini") {
		t.Fatalf("config.toml should persist the model:\n%s", raw)
	}
	last := m.messages[len(m.messages)-1].Content
	if !strings.Contains(last, "LLM configured") {
		t.Fatalf("expected a confirmation message, got %q", last)
	}
}

// TestSetupWizardRejectsEmptyModel keeps the wizard open on an empty model.
func TestSetupWizardRejectsEmptyModel(t *testing.T) {
	rt, _ := newUnconfiguredRuntime(t)
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}) // provider
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}) // base_url
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}) // empty model
	if m.setup == nil || m.setup.step != setupModel {
		t.Fatalf("empty model should keep the wizard on the model step")
	}
	if m.setup.errMsg == "" {
		t.Fatal("empty model should report an error")
	}
}

// TestKeyAndBaseURLCommands verifies the single-field slash commands persist to config.toml.
func TestKeyAndBaseURLCommands(t *testing.T) {
	rt, _ := newUnconfiguredRuntime(t)
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.setup = nil

	if handled, _ := m.handleLocalCommand("/key sk-abc"); !handled {
		t.Fatal("/key should be handled")
	}
	if rt.Config.APIKey != "sk-abc" {
		t.Fatalf("api key not applied: %q", rt.Config.APIKey)
	}
	if handled, _ := m.handleLocalCommand("/baseurl https://example.com/v1"); !handled {
		t.Fatal("/baseurl should be handled")
	}
	if rt.Config.BaseURL != "https://example.com/v1" {
		t.Fatalf("base url not applied: %q", rt.Config.BaseURL)
	}
	if handled, _ := m.handleLocalCommand("/setup"); !handled || m.setup == nil {
		t.Fatal("/setup should open the wizard")
	}
}
