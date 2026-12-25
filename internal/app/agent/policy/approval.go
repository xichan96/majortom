package policy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// ApprovalMode is the command approval mode:
//   - manual (default): allow runs automatically, prompt asks the user, forbidden shows a dialog that denies by default;
//   - auto: allow and prompt run automatically (auto-approved), forbidden is denied (suits unattended/continuous work).
type ApprovalMode string

const (
	ApprovalManual ApprovalMode = "manual"
	ApprovalAuto   ApprovalMode = "auto"
)

// NormalizeApprovalMode normalizes the approval mode; unknown values fall back to the safe manual.
func NormalizeApprovalMode(raw string) ApprovalMode {
	if strings.EqualFold(strings.TrimSpace(raw), string(ApprovalAuto)) {
		return ApprovalAuto
	}
	return ApprovalManual
}

// ApprovalPolicy wraps the command approval policy engine.
type ApprovalPolicy struct {
	mu          sync.RWMutex
	mode        ApprovalMode
	engine      *Engine
	rules       []Rule
	rulesPath   string
	configPath  string
	rulesMod    time.Time
	workspace   string
	configDir   string
	sessionPerm map[string]string
}

// NewApprovalPolicy loads the built-in rules plus an optional custom rule file and builds the policy.
func NewApprovalPolicy(mode, configPath, workspace string) (*ApprovalPolicy, error) {
	rules, customPath, err := LoadApprovalRules(configPath)
	if err != nil {
		return nil, err
	}
	cfgDir := config.MajortomHome()
	if strings.TrimSpace(configPath) != "" {
		cfgDir = filepath.Dir(configPath)
	}
	ap := &ApprovalPolicy{
		mode:        NormalizeApprovalMode(mode),
		engine:      NewEngine(rules),
		rules:       rules,
		rulesPath:   customPath,
		configPath:  configPath,
		workspace:   workspace,
		configDir:   cfgDir,
		sessionPerm: map[string]string{},
	}
	if customPath != "" {
		if st, err := os.Stat(customPath); err == nil {
			ap.rulesMod = st.ModTime()
		}
	}
	return ap, nil
}

// LoadApprovalRules loads the built-in rules and merges custom ones (same id overrides built-in).
// The custom rule file comes from MAJORTOM_APPROVAL_RULES or <configDir>/approval.yaml.
func LoadApprovalRules(configPath string) ([]Rule, string, error) {
	base := append([]Rule(nil), DefaultRules()...)
	customPath := strings.TrimSpace(os.Getenv("MAJORTOM_APPROVAL_RULES"))
	if customPath == "" {
		cfgDir := config.MajortomHome()
		if strings.TrimSpace(configPath) != "" {
			cfgDir = filepath.Dir(configPath)
		}
		p := filepath.Join(cfgDir, "approval.yaml")
		if _, err := os.Stat(p); err == nil {
			customPath = p
		}
	}
	if customPath == "" {
		return base, "", nil
	}
	rs, err := LoadFile(customPath)
	if err != nil {
		return nil, customPath, err
	}
	index := make(map[string]int, len(base))
	for i, r := range base {
		index[r.ID] = i
	}
	out := base
	for _, r := range rs.Rules {
		r.Source = SourceCustom
		if i, ok := index[r.ID]; ok {
			out[i] = r
			continue
		}
		index[r.ID] = len(out)
		out = append(out, r)
	}
	if err := (&Ruleset{Rules: out}).Validate(); err != nil {
		return nil, customPath, err
	}
	return out, customPath, nil
}

// Mode returns the current approval mode.
func (p *ApprovalPolicy) Mode() ApprovalMode {
	if p == nil {
		return ApprovalManual
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.mode
}

// SetMode switches the approval mode (manual / auto).
func (p *ApprovalPolicy) SetMode(mode string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.mode = NormalizeApprovalMode(mode)
	p.mu.Unlock()
}

// RulesPath returns the custom rule file path (empty when no custom rules were loaded).
func (p *ApprovalPolicy) RulesPath() string {
	if p == nil {
		return ""
	}
	return p.rulesPath
}

// Workspace returns the default working directory of the approval policy.
func (p *ApprovalPolicy) Workspace() string {
	if p == nil {
		return ""
	}
	return p.workspace
}

// maybeReloadRules hot-reloads the custom rule file when it changes (no restart needed).
func (p *ApprovalPolicy) maybeReloadRules() {
	if p == nil || p.rulesPath == "" {
		return
	}
	st, err := os.Stat(p.rulesPath)
	if err != nil {
		return
	}
	p.mu.RLock()
	oldMod := p.rulesMod
	p.mu.RUnlock()
	if !st.ModTime().After(oldMod) {
		return
	}
	rules, customPath, err := LoadApprovalRules(p.configPath)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.engine = NewEngine(rules)
	p.rules = rules
	p.rulesPath = customPath
	p.rulesMod = st.ModTime()
	p.mu.Unlock()
}

// Evaluate evaluates one command.
func (p *ApprovalPolicy) Evaluate(command, cwd string) Result {
	if p == nil {
		return Result{Decision: DecisionPrompt, Reasons: []string{"approval policy not initialized"}}
	}
	p.maybeReloadRules()
	p.mu.RLock()
	engine := p.engine
	p.mu.RUnlock()
	if engine == nil {
		return Result{Decision: DecisionPrompt, Reasons: []string{"approval policy not initialized"}}
	}
	ws := p.workspace
	if strings.TrimSpace(cwd) != "" {
		ws = util.ExpandHomePath(strings.TrimSpace(cwd))
	}
	return engine.Evaluate(command, EvalOptions{WorkspaceDir: ws})
}

// FormatPolicyResult formats the verdict for the approval dialog / denial message.
func FormatPolicyResult(res Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "policy decision: %s", res.Decision.String())
	for _, hit := range res.Matched {
		fmt.Fprintf(&b, "\n  · rule %s (%s)", hit.ID, hit.Decision.String())
		if hit.Justification != "" {
			fmt.Fprintf(&b, ": %s", hit.Justification)
		}
	}
	for _, r := range res.Reasons {
		fmt.Fprintf(&b, "\n  · reason: %s", r)
	}
	return b.String()
}

// ExportRulesSummary returns a summary of the rule list (for the /policy command).
func (p *ApprovalPolicy) ExportRulesSummary() string {
	if p == nil {
		return "(approval policy disabled)"
	}
	p.maybeReloadRules()
	p.mu.RLock()
	rules := append([]Rule(nil), p.rules...)
	path := p.rulesPath
	p.mu.RUnlock()
	var b strings.Builder
	fmt.Fprintf(&b, "approval mode: %s (manual=prompt/forbidden need confirmation; auto=allow/prompt run automatically, forbidden is denied)\n", p.Mode())
	if path != "" {
		fmt.Fprintf(&b, "custom rule file: %s (same id overrides built-in, hot-reloaded)\n", path)
	} else {
		b.WriteString("custom rule file: not configured (you can create ~/.majortom/approval.yaml)\n")
	}
	fmt.Fprintf(&b, "active rules (%d):\n", len(rules))
	for _, r := range rules {
		fmt.Fprintf(&b, "  %-28s %-9s", r.ID, r.Decision.String())
		if r.Justification != "" {
			fmt.Fprintf(&b, " — %s", util.ClipUTF8(r.Justification, 80))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ErrNoApprovalPolicy means the policy is not initialized.
var ErrNoApprovalPolicy = errors.New("approval policy not initialized")

// ---------- approval memory (scope: once/session/workspace/always) ----------

func (p *ApprovalPolicy) permKey(res Result, command string) string {
	if len(res.Matched) > 0 {
		ids := make([]string, 0, len(res.Matched))
		for _, h := range res.Matched {
			ids = append(ids, h.ID)
		}
		sort.Strings(ids)
		return "cmd:" + strings.Join(ids, ",")
	}
	fields := strings.Fields(command)
	if len(fields) > 0 {
		return "cmd:" + fields[0]
	}
	return "cmd:unknown"
}

func readPermFile(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func writePermFile(path string, perms map[string]string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	raw, err := json.MarshalIndent(perms, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, raw, 0o600)
	}
}

func (p *ApprovalPolicy) alwaysPermPath() string {
	return filepath.Join(p.configDir, "permissions.json")
}

// workspacePermPathFor returns <workspace>/.majortom/permissions.json for cwd, falling back to
// the policy's startup workspace when cwd is empty (a session can switch its workspace via /cd,
// so the workspace-scoped permission file must follow the session's current directory).
func (p *ApprovalPolicy) workspacePermPathFor(cwd string) string {
	ws := strings.TrimSpace(cwd)
	if ws == "" {
		ws = strings.TrimSpace(p.workspace)
	}
	if ws == "" {
		return ""
	}
	return filepath.Join(util.ExpandHomePath(ws), ".majortom", "permissions.json")
}

// rememberedFor reports whether key is already allowed for the session, the workspace cwd
// ("" = the policy's startup workspace), or always.
func (p *ApprovalPolicy) rememberedFor(sessionID, key, cwd string) bool {
	p.mu.RLock()
	scope := p.sessionPerm[sessionScopeKey(sessionID, key)]
	p.mu.RUnlock()
	if scope != "" {
		return true
	}
	if wp := p.workspacePermPathFor(cwd); wp != "" && readPermFile(wp)[key] != "" {
		return true
	}
	return readPermFile(p.alwaysPermPath())[key] != ""
}

// sessionScopeKey namespaces a "session" scoped permission by session id: one policy is shared by
// every session the process serves, and an approval granted in one session must not leak into
// another.
func sessionScopeKey(sessionID, key string) string {
	if strings.TrimSpace(sessionID) == "" {
		return key
	}
	return sessionID + "\x00" + key
}

// rememberIn records an approval for session / workspace (cwd, "" = startup workspace) / always.
func (p *ApprovalPolicy) rememberIn(sessionID, key, scope, cwd string) {
	switch scope {
	case "session":
		p.mu.Lock()
		p.sessionPerm[sessionScopeKey(sessionID, key)] = scope
		p.mu.Unlock()
	case "workspace":
		wp := p.workspacePermPathFor(cwd)
		if wp == "" {
			return
		}
		m := readPermFile(wp)
		m[key] = scope
		writePermFile(wp, m)
	case "always":
		m := readPermFile(p.alwaysPermPath())
		m[key] = scope
		writePermFile(p.alwaysPermPath(), m)
	}
}

// ---------- approval request types (implemented by the host UI as Approver) ----------

// ApprovalRequest describes an operation that needs user confirmation.
type ApprovalRequest struct {
	Title         string
	Device        string
	Detail        string
	DefaultDeny   bool // dangerous/forbidden operation: the UI selects deny by default
	AllowRemember bool // whether session/workspace/always remember choices are offered
	// CallID is the tool call id associated with this approval (empty for
	// shell commands outside a traced tool call).
	CallID string
}

// ApprovalDecision is the approval result with a memory scope (scope: once/session/workspace/always).
type ApprovalDecision struct {
	Allowed bool
	Scope   string
}

// ScopedApprover is an approver that supports memory scopes; falls back to Approver when not implemented.
type ScopedApprover interface {
	ApproveScoped(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error)
}

// Approver decides whether to allow a write operation.
type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (bool, error)
}

// CLIPrompt asks the user for confirmation in the terminal; non-interactive defaults to deny (AllowAutoApprove when set).
type CLIPrompt struct {
	In          *bufio.Reader
	Out         io.Writer
	Interactive bool
	AutoApprove bool
}

// IsAutoApprove lets the approval policy check whether --yes is in effect.
func (p *CLIPrompt) IsAutoApprove() bool { return p != nil && p.AutoApprove }

// ApproveScoped implements ScopedApprover: supports once/session/workspace/always.
func (p *CLIPrompt) ApproveScoped(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalDecision{}, err
	}
	if p.AutoApprove && !req.DefaultDeny {
		fmt.Fprintf(p.Out, "  [auto-approved] %s: %s\n", req.Title, req.Device)
		return ApprovalDecision{Allowed: true, Scope: "once"}, nil
	}
	if !p.Interactive || p.In == nil {
		fmt.Fprintf(p.Out, "  [denied] %s (non-interactive mode; add --yes to auto-approve)\n", req.Title)
		return ApprovalDecision{Allowed: false, Scope: "once"}, nil
	}
	fmt.Fprintln(p.Out, "────────────────────────────────────────")
	fmt.Fprintf(p.Out, "confirmation required: %s\n", req.Title)
	if req.Device != "" {
		fmt.Fprintf(p.Out, "device: %s\n", req.Device)
	}
	if strings.TrimSpace(req.Detail) != "" {
		fmt.Fprintln(p.Out, req.Detail)
	}
	if req.AllowRemember {
		fmt.Fprint(p.Out, "allow? [y]once / [s]always this session / [a]always / [N]deny: ")
	} else {
		fmt.Fprint(p.Out, "execute? [y/N]: ")
	}
	line, err := p.In.ReadString('\n')
	if err != nil && len(line) == 0 {
		fmt.Fprintln(p.Out)
		return ApprovalDecision{Allowed: false, Scope: "once"}, nil
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if req.AllowRemember {
		switch ans {
		case "y", "yes":
			return ApprovalDecision{Allowed: true, Scope: "once"}, nil
		case "s", "session":
			return ApprovalDecision{Allowed: true, Scope: "session"}, nil
		case "a", "always":
			return ApprovalDecision{Allowed: true, Scope: "always"}, nil
		}
		return ApprovalDecision{Allowed: false, Scope: "once"}, nil
	}
	return ApprovalDecision{Allowed: ans == "y" || ans == "yes", Scope: "once"}, nil
}

// Approve implements Approver.
func (p *CLIPrompt) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if p.AutoApprove {
		fmt.Fprintf(p.Out, "  [auto-approved] %s: %s\n", req.Title, req.Device)
		return true, nil
	}
	if !p.Interactive || p.In == nil {
		fmt.Fprintf(p.Out, "  [denied] %s (non-interactive mode; add --yes to auto-approve)\n", req.Title)
		return false, nil
	}
	fmt.Fprintln(p.Out, "────────────────────────────────────────")
	fmt.Fprintf(p.Out, "confirmation required: %s\n", req.Title)
	if req.Device != "" {
		fmt.Fprintf(p.Out, "device: %s\n", req.Device)
	}
	if strings.TrimSpace(req.Detail) != "" {
		fmt.Fprintln(p.Out, req.Detail)
	}
	fmt.Fprint(p.Out, "execute? [y/N]: ")
	line, err := p.In.ReadString('\n')
	if err != nil && len(line) == 0 {
		fmt.Fprintln(p.Out)
		return false, nil
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}
