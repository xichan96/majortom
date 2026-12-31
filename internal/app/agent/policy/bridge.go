package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/approval"
	cortexpolicy "github.com/xichan96/cortex/session/policy"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// BridgeHost is the narrow interface between the approval bridge and the host runtime.
type BridgeHost struct {
	Approver          func() Approver
	PermissionProfile func() string
	// ApprovalMode returns the session-level approval mode (manual / auto). When nil the
	// bridge falls back to the shared policy's mode; a per-session runtime sets it so one
	// session switching modes cannot change another session's decisions.
	ApprovalMode func() string
	PlanMode     func() bool
	// SessionID identifies the session the bridge belongs to ("session" scoped permissions are
	// remembered per session); optional, "" falls back to a single shared bucket.
	SessionID func() string
	// Workspace returns the session's current working directory (a session can switch it with
	// /cd); optional, "" falls back to the shared policy's startup workspace.
	Workspace func() string
	// BeforeApproval runs the before_approval hook: block=true denies, allow=true lets it through.
	BeforeApproval func(ctx context.Context, req ApprovalRequest) (block bool, allow *bool, reason string)
	// ClassifyAction, when set, is consulted before auto mode / the auto
	// permission profile auto-approves an action the rule engine marked prompt.
	// It returns allow (auto-run), ask (fall back to manual confirmation) or
	// deny (block). A nil callback keeps the legacy auto-approve behavior.
	ClassifyAction func(ctx context.Context, req ActionClassifyRequest) (verdict, reason string, err error)
	// ClassifierAskBlocks controls whether an "ask" verdict blocks the action and
	// waits for a human. When it returns false the action runs and the ask is
	// recorded as an audit flag instead, so auto mode really auto-approves prompt
	// actions while the deny verdict stays a hard stop. Nil keeps the
	// conservative behavior (ask falls back to manual confirmation).
	ClassifierAskBlocks func() bool
	// GrantTool, when set, explicitly pre-approves an extension tool (from
	// config.toml approve_tools). It is never consulted for builtin tools.
	GrantTool func(toolName string) bool
	// RestrictedTool marks tools that must keep a manual confirmation even in
	// auto-approve contexts (extension tools: manifest permissions are untrusted
	// and --yes must not blanket-approve them).
	RestrictedTool func(toolName string) bool
	Audit          func(tool, decision, detail string, isErr bool)
	// ObservePolicy/ObserveApproval are optional: record policy decisions and manual approval wait time.
	// callID is the tool call id when the bridge knows it (empty for command checks).
	ObservePolicy   func(name string, dur time.Duration, status string, callID string)
	ObserveApproval func(name string, dur time.Duration, status string, callID string)
}

// ApprovalBridge wires majortom's approval policy, permission profiles, and host UI into the cortex tool approval
// pipeline: it implements both cortex's approval.Bridge and CommandPolicy.
type ApprovalBridge struct {
	Policy *ApprovalPolicy
	Host   BridgeHost
}

var (
	_ approval.Bridge            = (*ApprovalBridge)(nil)
	_ cortexpolicy.CommandPolicy = (*ApprovalBridge)(nil)
)

func (b *ApprovalBridge) approver() Approver {
	if b == nil || b.Host.Approver == nil {
		return nil
	}
	return b.Host.Approver()
}

func (b *ApprovalBridge) profile() string {
	if b == nil || b.Host.PermissionProfile == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(b.Host.PermissionProfile())) {
	case "ro", "readonly":
		return "ro"
	case "ask", "auto":
		return strings.ToLower(strings.TrimSpace(b.Host.PermissionProfile()))
	case "yolo", "full":
		return "yolo"
	}
	return ""
}

func (b *ApprovalBridge) planMode() bool {
	return b != nil && b.Host.PlanMode != nil && b.Host.PlanMode()
}

// approvalMode returns the session-level approval mode, falling back to the shared policy's
// mode when the host does not track one.
func (b *ApprovalBridge) approvalMode() ApprovalMode {
	if b != nil && b.Host.ApprovalMode != nil {
		if m := strings.ToLower(strings.TrimSpace(b.Host.ApprovalMode())); m != "" {
			return NormalizeApprovalMode(m)
		}
	}
	if b == nil || b.Policy == nil {
		return ApprovalManual
	}
	return b.Policy.Mode()
}

// sessionID returns the session the bridge serves (empty when the host does not track one).
func (b *ApprovalBridge) sessionID() string {
	if b == nil || b.Host.SessionID == nil {
		return ""
	}
	return b.Host.SessionID()
}

// workspace returns the session's current working directory, or "" when the host does not track one.
func (b *ApprovalBridge) workspace() string {
	if b == nil || b.Host.Workspace == nil {
		return ""
	}
	return strings.TrimSpace(b.Host.Workspace())
}

// effectiveCwd prefers the caller-supplied directory and falls back to the session workspace, so
// policy evaluation and workspace-scoped permissions follow a /cd switch.
func (b *ApprovalBridge) effectiveCwd(cwd string) string {
	if strings.TrimSpace(cwd) != "" {
		return cwd
	}
	return b.workspace()
}

func (b *ApprovalBridge) audit(tool, decision, detail string, isErr bool) {
	if b != nil && b.Host.Audit != nil {
		b.Host.Audit(tool, decision, detail, isErr)
	}
}

// Check implements cortex's session/policy.CommandPolicy: decide by policy before Bash runs.
func (b *ApprovalBridge) Check(ctx context.Context, sessionID, command string) (cortexpolicy.CommandDecision, string) {
	start := time.Now()
	decision, reason := b.commandDecision(ctx, command, "")
	if b != nil && b.Host.ObservePolicy != nil {
		b.Host.ObservePolicy("command_check", time.Since(start), decision, "")
	}
	switch decision {
	case "allow":
		return cortexpolicy.CommandAllow, reason
	case "ask":
		return cortexpolicy.CommandAsk, reason
	default:
		return cortexpolicy.CommandDeny, reason
	}
}

// commandDecision returns allow / ask / deny plus an explanation.
func (b *ApprovalBridge) commandDecision(ctx context.Context, command, cwd string) (string, string) {
	if b == nil || b.Policy == nil {
		return "ask", "approval policy not initialized"
	}
	cwd = b.effectiveCwd(cwd)
	if b.planMode() {
		return "deny", "Plan mode is active, command execution is not allowed: " + util.ClipUTF8(command, 120) + "; use read-only tools to investigate and call update_plan to submit a plan, then wait for /plan approve"
	}
	res := b.Policy.Evaluate(command, cwd)
	profile := b.profile()
	switch profile {
	case "yolo":
		return "allow", ""
	case "ro":
		if res.Decision == DecisionAllow {
			return "allow", ""
		}
		msg := "The read-only permission profile (ro) denies commands that need confirmation or are forbidden:\n" + FormatPolicyResult(res)
		b.audit("Bash", "denied_readonly", command, true)
		return "deny", msg
	case "ask":
		// The ask profile forces manual confirmation even in auto mode.
	default:
		if profile == "auto" || (b.approvalMode() == ApprovalAuto && profile != "ask") {
			if res.Decision == DecisionForbidden {
				msg := "Under the auto permission profile forbidden commands are still denied:\n" + FormatPolicyResult(res)
				b.audit("Bash", "denied_forbidden", command, true)
				return "deny", msg
			}
			if res.Decision == DecisionPrompt {
				verdict, reason, classified := b.classifyAutoAction(ctx, ActionClassifyRequest{
					Tool: "Bash", Command: command, Cwd: cwd, Workspace: b.workspace(),
				})
				if classified {
					switch verdict {
					case ClassifyAllow:
						b.audit("Bash", "allowed_classifier", command, false)
						return "allow", ""
					case ClassifyAsk:
						if !b.classifierAskBlocks() {
							b.audit("Bash", "flagged_classifier", command+" — "+reason, false)
							return "allow", ""
						}
						// Riskier than auto mode should handle: fall through to
						// the manual confirmation path below.
					default:
						msg := "The permission classifier denied the command"
						if reason != "" {
							msg += ": " + reason
						}
						b.audit("Bash", "denied_classifier", command+" — "+reason, true)
						return "deny", msg + "\n" + FormatPolicyResult(res)
					}
				} else {
					return "allow", ""
				}
			} else {
				return "allow", ""
			}
		}
	}
	if res.Decision == DecisionAllow {
		return "allow", ""
	}
	key := b.Policy.permKey(res, command)
	if b.Policy.rememberedFor(b.sessionID(), key, cwd) {
		return "allow", ""
	}
	if res.Decision == DecisionForbidden {
		if aa, ok := b.approver().(interface{ IsAutoApprove() bool }); ok && aa.IsAutoApprove() {
			return "deny", "The command is marked forbidden by the approval policy; --yes does not auto-approve it:\n" + FormatPolicyResult(res)
		}
	}
	return "ask", ""
}

// shellRequest builds the Bash approval request.
func (b *ApprovalBridge) shellRequest(command, cwd string) (ApprovalRequest, string) {
	cwd = b.effectiveCwd(cwd)
	res := b.Policy.Evaluate(command, cwd)
	detail := fmt.Sprintf("command: %s\n", command)
	if strings.TrimSpace(cwd) != "" {
		detail += fmt.Sprintf("working directory: %s\n", cwd)
	}
	defaultDeny := res.Decision == DecisionForbidden
	if defaultDeny {
		detail += "\nWarning: this command matches a forbidden rule and the policy recommends denying it; allow only if you fully understand the consequences.\n"
	}
	detail += "\n" + FormatPolicyResult(res)
	title := "run command on this machine"
	allowRemember := true
	if defaultDeny {
		title = "command marked forbidden by policy"
		allowRemember = false
	}
	key := ""
	if !defaultDeny {
		key = b.Policy.permKey(res, command)
	}
	return ApprovalRequest{
		Title: title, Device: "local", Detail: detail,
		DefaultDeny: defaultDeny, AllowRemember: allowRemember,
	}, key
}

// writeRequest builds the Write/Edit approval request.
func (b *ApprovalBridge) writeRequest(toolName string, args map[string]any) (ApprovalRequest, string, string) {
	path := stringArg(args, "file_path", "path")
	detail := ""
	if toolName == "Edit" {
		old := stringArg(args, "old_string")
		if old != "" {
			detail = fmt.Sprintf("old content preview:\n%s\nnew content preview:\n%s", util.ClipRunes(old, 600), util.ClipRunes(stringArg(args, "new_string"), 600))
		}
	} else {
		content := stringArg(args, "content")
		detail = fmt.Sprintf("size: %d bytes\ncontent preview:\n%s", len(content), util.ClipRunes(content, 1500))
	}
	full := fmt.Sprintf("path: %s\n%s\n\npolicy decision: prompt\n  · reason: write operations require manual confirmation", path, detail)
	key := "write:" + filepath.Dir(path)
	return ApprovalRequest{
		Title: "write local file", Device: "local", Detail: full, AllowRemember: true,
	}, key, path
}

// Request implements cortex's approval.Bridge.
func (b *ApprovalBridge) Request(ctx context.Context, req approval.BridgeRequest) (approval.BridgeResponse, error) {
	if req.Kind != approval.KindApproval {
		return approval.BridgeResponse{ID: req.ID, Cancelled: true}, nil
	}
	start := time.Now()
	callID := req.ID
	allowed, err := b.authorizeTool(ctx, req.Title, req.Payload, callID)
	if b != nil && b.Host.ObservePolicy != nil {
		status := "allowed"
		switch {
		case err != nil:
			status = "error"
		case !allowed:
			status = "denied"
		}
		b.Host.ObservePolicy("authorize_tool", time.Since(start), status, callID)
	}
	if err != nil {
		return approval.BridgeResponse{ID: req.ID}, err
	}
	return approval.BridgeResponse{ID: req.ID, Approved: allowed}, nil
}

func (b *ApprovalBridge) authorizeTool(ctx context.Context, toolName string, payload json.RawMessage, callID string) (bool, error) {
	var args map[string]any
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &args)
	}
	if args == nil {
		args = map[string]any{}
	}
	if b == nil || b.Policy == nil {
		return false, ErrNoApprovalPolicy
	}
	if b.planMode() && isPlanBlockedTool(toolName) {
		return false, errors.New("Plan mode is active, mutating tools are not allowed: " + toolName + "; use read-only tools to investigate and call update_plan to submit a plan, then wait for /plan approve")
	}
	switch toolName {
	case "Bash", "command", "execute_command":
		return b.authorizeCommand(ctx, stringArg(args, "command"), stringArg(args, "cwd"), callID)
	case "Write", "Edit":
		return b.authorizeWrite(ctx, toolName, args, callID)
	default:
		// Explicit config grants may pre-approve extension tools; everything
		// else goes through manual approval by default (fail-closed).
		if b.Host.GrantTool != nil && b.Host.GrantTool(toolName) {
			detail := fmt.Sprintf("tool: %s\nargs: %s", toolName, util.ClipUTF8(string(payload), 1500))
			b.audit(toolName, "allowed_by_grant", detail, false)
			return true, nil
		}
		detail := fmt.Sprintf("tool: %s\nargs: %s", toolName, util.ClipUTF8(string(payload), 1500))
		req := ApprovalRequest{Title: "run tool " + toolName, Device: "local", Detail: detail, AllowRemember: true}
		if b.Host.RestrictedTool != nil && b.Host.RestrictedTool(toolName) {
			req.DefaultDeny = true
		}
		decided, allowed, err := b.ask(ctx, req, callID)
		if err != nil {
			b.audit(toolName, "error", detail, true)
			return false, err
		}
		_ = decided
		return allowed, nil
	}
}

func isPlanBlockedTool(name string) bool {
	switch name {
	case "Bash", "Write", "Edit", "apply_patch", "ApplyPatch", "command", "execute_command":
		return true
	}
	return false
}

func stringArg(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (b *ApprovalBridge) authorizeCommand(ctx context.Context, command, cwd, callID string) (bool, error) {
	cwd = b.effectiveCwd(cwd)
	decision, reason := b.commandDecision(ctx, command, cwd)
	switch decision {
	case "allow":
		return true, nil
	case "deny":
		return false, errors.New(reason)
	}
	req, key := b.shellRequest(command, cwd)
	if req.DefaultDeny {
		if aa, ok := b.approver().(interface{ IsAutoApprove() bool }); ok && aa.IsAutoApprove() {
			return false, errors.New("The command is marked forbidden by the approval policy; --yes does not auto-approve it:\n" + req.Detail)
		}
	}
	decided, allowed, err := b.ask(ctx, req, callID)
	if err != nil {
		return false, err
	}
	if allowed && key != "" && decided.Scope != "" {
		b.Policy.rememberIn(b.sessionID(), key, decided.Scope, cwd)
	}
	return allowed, nil
}

func (b *ApprovalBridge) authorizeWrite(ctx context.Context, toolName string, args map[string]any, callID string) (bool, error) {
	if b == nil || b.Policy == nil {
		return false, errors.New("approval policy not initialized")
	}
	profile := b.profile()
	switch profile {
	case "yolo":
		return true, nil
	case "ro":
		path := stringArg(args, "file_path", "path")
		b.audit(toolName, "denied_readonly", path, true)
		return false, errors.New("The read-only permission profile (ro) forbids writing files.")
	}
	if profile == "auto" || (b.approvalMode() == ApprovalAuto && profile != "ask") {
		path := stringArg(args, "file_path", "path")
		verdict, reason, classified := b.classifyAutoAction(ctx, ActionClassifyRequest{
			Tool: toolName, Path: path, ContentPreview: writeContentPreview(toolName, args),
			Cwd: b.workspace(), Workspace: b.workspace(),
		})
		if !classified {
			return true, nil
		}
		switch verdict {
		case ClassifyAllow:
			b.audit(toolName, "allowed_classifier", path, false)
			return true, nil
		case ClassifyAsk:
			if !b.classifierAskBlocks() {
				b.audit(toolName, "flagged_classifier", path+" — "+reason, false)
				return true, nil
			}
			// Riskier than auto mode should handle: fall through to manual confirmation.
		default:
			msg := "The permission classifier denied writing " + path
			if reason != "" {
				msg += ": " + reason
			}
			b.audit(toolName, "denied_classifier", path+" — "+reason, true)
			return false, errors.New(msg)
		}
	}
	req, key, path := b.writeRequest(toolName, args)
	if b.Policy.rememberedFor(b.sessionID(), key, b.workspace()) {
		return true, nil
	}
	decided, allowed, err := b.ask(ctx, req, callID)
	if err != nil {
		return false, err
	}
	if allowed && decided.Scope != "" {
		b.Policy.rememberIn(b.sessionID(), key, decided.Scope, b.workspace())
	}
	_ = path
	return allowed, nil
}

func (b *ApprovalBridge) ask(ctx context.Context, req ApprovalRequest, callID string) (ApprovalDecision, bool, error) {
	if req.CallID == "" {
		req.CallID = callID
	}
	start := time.Now()
	status := "error"
	defer func() {
		if b != nil && b.Host.ObserveApproval != nil {
			b.Host.ObserveApproval(req.Title, time.Since(start), status, callID)
		}
	}()
	// before_approval Hook
	if b.Host.BeforeApproval != nil {
		block, allow, reason := b.Host.BeforeApproval(ctx, req)
		if block {
			status = "blocked_by_hook"
			msg := "A hook blocked the approval: " + reason
			b.audit("approval", "blocked_by_hook", req.Title+" "+req.Device+" "+reason, true)
			return ApprovalDecision{}, false, errors.New(msg)
		}
		if allow != nil && *allow {
			status = "allowed_by_hook"
			b.audit("approval", "allowed_by_hook", req.Title+" "+req.Device, false)
			return ApprovalDecision{Allowed: true, Scope: "once"}, true, nil
		}
	}
	ap := b.approver()
	if ap == nil {
		status = "error"
		b.audit("approval", "error", req.Title+" "+req.Device+" has no approver configured", true)
		return ApprovalDecision{}, false, errors.New("no approver configured")
	}
	var dec ApprovalDecision
	var err error
	if sa, ok := ap.(ScopedApprover); ok {
		dec, err = sa.ApproveScoped(ctx, req)
	} else {
		var ok bool
		ok, err = ap.Approve(ctx, req)
		dec = ApprovalDecision{Allowed: ok, Scope: "once"}
	}
	decision := "denied"
	if dec.Allowed {
		decision = "allowed"
	}
	if err != nil {
		decision = "error"
	}
	status = decision
	b.audit("approval", decision, req.Title+" "+req.Device+" "+req.Detail, err != nil)
	return dec, dec.Allowed, err
}

// AuthorizeShell is the approval entry point used when running a shell command directly (the TUI/Web ! command).
func (b *ApprovalBridge) AuthorizeShell(ctx context.Context, command, cwd string) (bool, string) {
	cwd = b.effectiveCwd(cwd)
	decision, reason := b.commandDecision(ctx, command, cwd)
	switch decision {
	case "allow":
		return true, ""
	case "deny":
		return false, reason
	}
	req, key := b.shellRequest(command, cwd)
	if req.DefaultDeny {
		if aa, ok := b.approver().(interface{ IsAutoApprove() bool }); ok && aa.IsAutoApprove() {
			return false, "The command is marked forbidden by the approval policy; --yes does not auto-approve it:\n" + req.Detail
		}
	}
	dec, allowed, err := b.ask(ctx, req, "")
	if err != nil {
		return false, err.Error()
	}
	if allowed && key != "" && dec.Scope != "" {
		b.Policy.rememberIn(b.sessionID(), key, dec.Scope, cwd)
	}
	if !allowed {
		if req.DefaultDeny {
			return false, "The user denied this forbidden command (not executed):\n" + req.Detail
		}
		return false, "The user denied this command. Explain the reason, or ask the user to run it manually."
	}
	return true, ""
}
