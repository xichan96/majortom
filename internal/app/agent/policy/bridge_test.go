package policy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/cortex/agent/approval"
)

type recordingApprover struct {
	calls   []ApprovalRequest
	approve bool
	scope   string
}

func (a *recordingApprover) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	a.calls = append(a.calls, req)
	return a.approve, nil
}

func (a *recordingApprover) ApproveScoped(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	a.calls = append(a.calls, req)
	scope := a.scope
	if scope == "" {
		scope = "once"
	}
	return ApprovalDecision{Allowed: a.approve, Scope: scope}, nil
}

func newTestBridge(t *testing.T, mode string) (*ApprovalBridge, *ApprovalPolicy, *recordingApprover) {
	t.Helper()
	dir := t.TempDir()
	ap, err := NewApprovalPolicy(mode, dir+"/config.toml", dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingApprover{approve: true}
	profile := ""
	plan := false
	b := &ApprovalBridge{
		Policy: ap,
		Host: BridgeHost{
			Approver:          func() Approver { return rec },
			PermissionProfile: func() string { return profile },
			PlanMode:          func() bool { return plan },
		},
	}
	_ = profile
	_ = plan
	// wrap pointers through closures using captured variables
	b.Host.PermissionProfile = func() string { return profile }
	b.Host.PlanMode = func() bool { return plan }
	return b, ap, rec
}

func TestBridgeCommandProfilesAndPrompt(t *testing.T) {
	b, ap, rec := newTestBridge(t, "manual")
	ctx := context.Background()

	// Read-only commands are allowed automatically, without asking
	if ok, reason := b.AuthorizeShell(ctx, "ls -la /tmp", ""); !ok {
		t.Fatalf("ls should be allowed: %s", reason)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("allow should not prompt: %+v", rec.calls)
	}

	// Manual prompt commands need confirmation
	if ok, reason := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatalf("git commit should be allowed after confirm: %s", reason)
	}
	if len(rec.calls) != 1 || !strings.Contains(rec.calls[0].Detail, "policy decision") {
		t.Fatalf("unexpected approval request: %+v", rec.calls)
	}

	// forbidden: manual mode denies by default and requires explicit confirmation
	rec.calls = nil
	rec.approve = false
	if ok, reason := b.AuthorizeShell(ctx, "rm -rf /", ""); ok || !strings.Contains(reason, "forbidden") {
		t.Fatalf("rm -rf / should be denied: ok=%v reason=%s", ok, reason)
	}
	if len(rec.calls) != 1 || !rec.calls[0].DefaultDeny || !strings.Contains(rec.calls[0].Detail, "policy decision: forbidden") {
		t.Fatalf("forbidden prompt should default deny: %+v", rec.calls)
	}

	// auto mode: prompt is auto-approved, forbidden is still denied
	ap.SetMode("auto")
	rec.calls = nil
	rec.approve = false
	if ok, reason := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatalf("auto mode should approve prompt: %s", reason)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("auto mode should not prompt: %+v", rec.calls)
	}
	if ok, reason := b.AuthorizeShell(ctx, "rm -rf /", ""); ok || !strings.Contains(reason, "forbidden") {
		t.Fatalf("auto mode should deny forbidden: ok=%v reason=%s", ok, reason)
	}

	// permission profiles readonly / full / ask
	ap.SetMode("manual")
	rec.approve = true
	b.Host.PermissionProfile = func() string { return "readonly" }
	if ok, _ := b.AuthorizeShell(ctx, "rm -rf /tmp/x", ""); ok {
		t.Fatal("readonly should deny prompt command")
	}
	if ok, _ := b.AuthorizeShell(ctx, "ls /tmp", ""); !ok {
		t.Fatal("readonly should allow read-only command")
	}
	b.Host.PermissionProfile = func() string { return "full" }
	if ok, reason := b.AuthorizeShell(ctx, "rm -rf /", ""); !ok {
		t.Fatalf("full should allow forbidden: %s", reason)
	}
	b.Host.PermissionProfile = func() string { return "auto" }
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatal("auto profile should approve prompt commands")
	}
	if ok, _ := b.AuthorizeShell(ctx, "rm -rf /", ""); ok {
		t.Fatal("auto profile should deny forbidden")
	}
}

func TestBridgeSessionScopedRememberIsolation(t *testing.T) {
	// One ApprovalPolicy is shared by every session the process serves: a "session" scoped
	// approval granted in session A must not be reused by session B.
	dir := t.TempDir()
	ap, err := NewApprovalPolicy("manual", dir+"/config.toml", dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingApprover{approve: true, scope: "session"}
	curSession := "sess-a"
	b := &ApprovalBridge{
		Policy: ap,
		Host: BridgeHost{
			Approver:          func() Approver { return rec },
			PermissionProfile: func() string { return "" },
			PlanMode:          func() bool { return false },
			SessionID:         func() string { return curSession },
		},
	}
	ctx := context.Background()

	// First call in session A prompts and remembers the approval for session A.
	if ok, reason := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatalf("session A first prompt: %s", reason)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("session A first call should prompt once, got %d", len(rec.calls))
	}
	// Session A second call is remembered: no prompt.
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatal("session A second call should be allowed")
	}
	if len(rec.calls) != 1 {
		t.Fatalf("session A remembered approval should not prompt again, got %d", len(rec.calls))
	}
	// Session B asks again: the approval must not leak across sessions.
	curSession = "sess-b"
	rec.approve = false
	rec.scope = "once"
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", ""); ok {
		t.Fatal("session B must not inherit session A's remembered approval")
	}
	if len(rec.calls) != 2 {
		t.Fatalf("session B should prompt, got %d calls", len(rec.calls))
	}
}

func TestBridgeWriteApprovalAndRemember(t *testing.T) {
	b, _, rec := newTestBridge(t, "manual")
	payload, _ := json.Marshal(map[string]any{"file_path": "a.txt", "content": "hi"})
	resp, err := b.Request(context.Background(), approval.BridgeRequest{
		ID: "req-1", Kind: approval.KindApproval, SessionID: "s1", Title: "Write", Payload: payload,
	})
	if err != nil || !resp.Approved {
		t.Fatalf("write approval: %+v err=%v", resp, err)
	}
	if len(rec.calls) != 1 || !strings.Contains(rec.calls[0].Detail, "a.txt") {
		t.Fatalf("unexpected write request: %+v", rec.calls)
	}
	// readonly denies writes
	b.Host.PermissionProfile = func() string { return "readonly" }
	if _, err := b.Request(context.Background(), approval.BridgeRequest{
		ID: "req-2", Kind: approval.KindApproval, SessionID: "s1", Title: "Edit", Payload: payload,
	}); err == nil {
		t.Fatal("readonly should deny write")
	}
	// plan mode blocks writes
	b.Host.PermissionProfile = func() string { return "full" }
	b.Host.PlanMode = func() bool { return true }
	if _, err := b.Request(context.Background(), approval.BridgeRequest{
		ID: "req-3", Kind: approval.KindApproval, SessionID: "s1", Title: "Write", Payload: payload,
	}); err == nil {
		t.Fatal("plan mode should block write")
	}
}

func TestBridgeObservationCarriesCallID(t *testing.T) {
	b, _, _ := newTestBridge(t, "manual")
	var policyCallID, approvalCallID string
	b.Host.ObservePolicy = func(name string, dur time.Duration, status, callID string) {
		if name == "authorize_tool" {
			policyCallID = callID
		}
	}
	b.Host.ObserveApproval = func(name string, dur time.Duration, status, callID string) {
		approvalCallID = callID
	}
	payload := json.RawMessage(`{"file_path":"/tmp/turn-id.txt","content":"x"}`)
	resp, err := b.Request(context.Background(), approval.BridgeRequest{
		ID: "call-42", Kind: approval.KindApproval, SessionID: "s1", Title: "Write", Payload: payload,
	})
	if err != nil || !resp.Approved {
		t.Fatalf("Request = %+v, %v", resp, err)
	}
	if policyCallID != "call-42" {
		t.Errorf("policy call id = %q, want call-42", policyCallID)
	}
	if approvalCallID != "call-42" {
		t.Errorf("approval call id = %q, want call-42", approvalCallID)
	}
}
