package tui

import (
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/tui/styles"
)

// setupStep is one field of the /setup wizard that configures the LLM in-app instead of
// requiring the user to hand-edit config.toml before majortom can start.
type setupStep int

const (
	setupProvider setupStep = iota
	setupBaseURL
	setupModel
	setupAPIKey
	setupDone
)

// setupWizard holds the in-progress /setup state.
type setupWizard struct {
	step   setupStep
	values []string
	errMsg string
}

var setupStepTitles = map[setupStep]string{
	setupProvider: "Provider (openai / anthropic)",
	setupBaseURL:  "Base URL (e.g. https://api.openai.com/v1)",
	setupModel:    "Model (e.g. gpt-4o-mini)",
	setupAPIKey:   "API key (leave empty to keep the current one)",
}

func newSetupWizard(rt *agent.Runtime) *setupWizard {
	w := &setupWizard{values: make([]string, 4)}
	if rt != nil {
		w.values[setupProvider] = rt.Config.Provider
		w.values[setupBaseURL] = rt.Config.BaseURL
		w.values[setupModel] = rt.Config.Model
	}
	return w
}

// NeedsSetup reports whether the runtime still has no usable model configuration.
func (w *setupWizard) NeedsSetup() bool {
	return strings.TrimSpace(w.values[setupModel]) == ""
}

// handleSetupKey drives the wizard while it is active. It returns true when the key was consumed.
func (m *model) handleSetupKey(msg tea.KeyMsg) bool {
	w := m.setup
	if w == nil {
		return false
	}
	switch msg.Type {
	case tea.KeyEsc:
		m.setup = nil
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Setup cancelled."})
		m.refreshBottom()
		return true
	case tea.KeyBackspace:
		if v := w.values[w.step]; v != "" {
			r := []rune(v)
			w.values[w.step] = string(r[:len(r)-1])
		}
		w.errMsg = ""
		m.refreshBottom()
		return true
	case tea.KeyCtrlU:
		w.values[w.step] = ""
		m.refreshBottom()
		return true
	case tea.KeyRunes:
		w.values[w.step] += string(msg.Runes)
		w.errMsg = ""
		m.refreshBottom()
		return true
	case tea.KeyEnter:
		m.advanceSetup()
		return true
	}
	return true
}

// advanceSetup validates the current field and moves to the next step, saving on the last one.
func (m *model) advanceSetup() {
	w := m.setup
	if w == nil {
		return
	}
	value := strings.TrimSpace(w.values[w.step])
	switch w.step {
	case setupProvider:
		if value == "" {
			value = "openai"
		}
		p := strings.ToLower(value)
		if p != "openai" && p != "anthropic" {
			w.errMsg = fmt.Sprintf("unsupported provider %q (openai / anthropic)", value)
			m.refreshBottom()
			return
		}
		w.values[setupProvider] = p
		if strings.TrimSpace(w.values[setupBaseURL]) == "" {
			w.values[setupBaseURL] = defaultBaseURLFor(p)
		} else {
			w.values[setupBaseURL] = agent.NormalizeProviderURL(p, w.values[setupBaseURL])
		}
	case setupBaseURL:
		if value == "" {
			value = defaultBaseURLFor(w.values[setupProvider])
		}
		w.values[setupBaseURL] = agent.NormalizeProviderURL(w.values[setupProvider], value)
	case setupModel:
		if value == "" {
			w.errMsg = "model cannot be empty"
			m.refreshBottom()
			return
		}
		w.values[setupModel] = value
	case setupAPIKey:
		w.values[setupAPIKey] = value
		m.finishSetup()
		return
	}
	w.step++
	w.errMsg = ""
	m.refreshBottom()
}

// finishSetup applies the collected values to the runtime and persists them to config.toml.
func (m *model) finishSetup() {
	w := m.setup
	if w == nil {
		return
	}
	provider, baseURL := w.values[setupProvider], w.values[setupBaseURL]
	modelName, apiKey := w.values[setupModel], w.values[setupAPIKey]
	up := appdto.SettingsUpdate{
		Provider: &provider,
		BaseURL:  &baseURL,
		Model:    &modelName,
	}
	if apiKey != "" {
		up.APIKey = &apiKey
	}
	res, err := m.rt.SaveSettings(up)
	if err != nil {
		w.errMsg = err.Error()
		m.refreshBottom()
		return
	}
	m.setup = nil
	note := fmt.Sprintf("LLM configured: %s / %s (%s)", provider, modelName, baseURL)
	if res.Saved {
		note += " — saved to " + res.ConfigPath
	}
	m.messages = append(m.messages, chatMessage{Role: "system", Content: note})
	m.refreshBottom()
}

func defaultBaseURLFor(provider string) string {
	if provider == "anthropic" {
		return "https://api.anthropic.com"
	}
	return "https://api.openai.com/v1"
}

// setupHint returns the one-line onboarding hint shown when no model is configured.
func setupHint() string {
	return "No LLM is configured yet. Run /setup (or /provider, /model, /key) to configure it here."
}

// persistLLMField writes one LLM setting to config.toml and reports the outcome in the chat.
func (m *model) persistLLMField(key string, set func(*appdto.SettingsUpdate, string), value string) {
	up := appdto.SettingsUpdate{}
	set(&up, value)
	res, err := m.rt.SaveSettings(up)
	if err != nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		return
	}
	note := key + " updated"
	if res.Saved {
		note += " and saved to " + res.ConfigPath
	}
	m.messages = append(m.messages, chatMessage{Role: "system", Content: note})
}

// renderSetupWizard renders the /setup wizard panel: one field at a time.
func renderSetupWizard(w setupWizard, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	title := "Setup LLM"
	header := pad + s.Dialog.Title.Render(title) + "  " + s.Subtle.Render(truncateDisplay("enter next · esc cancel", contentWidth-lipgloss.Width(title)-4))
	lines := []string{header, rule}
	for step := setupProvider; step <= setupAPIKey; step++ {
		if step > w.step {
			break
		}
		label := setupStepTitles[step]
		if step < w.step {
			lines = append(lines, pad+s.Subtle.Render(truncateDisplay(fmt.Sprintf("✓ %s: %s", label, w.values[step]), contentWidth)))
			continue
		}
		lines = append(lines, pad+s.Dialog.NormalItem.Render(truncateDisplay("> "+label, contentWidth)))
		value := w.values[step]
		if step == setupAPIKey {
			value = strings.Repeat("*", len([]rune(value)))
		}
		lines = append(lines, pad+"  "+s.Dialog.SelectedItem.Render(truncateDisplay(value+"▏", contentWidth-2)))
	}
	if w.errMsg != "" {
		lines = append(lines, pad+s.Subtle.Render(truncateDisplay("error: "+w.errMsg, contentWidth)))
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}
