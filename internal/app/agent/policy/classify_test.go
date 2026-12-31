package policy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xichan96/cortex/agent/approval"
)

func TestBridgeAutoClassifierCommandVerdicts(t *testing.T) {
	b, ap, rec := newTestBridge(t, "auto")
	ctx := context.Background()
	var calls int
	var last ActionClassifyRequest
	verdict, reason := "allow", "routine git commit"
	var classifyErr error
	b.Host.ClassifyAction = func(_ context.Context, req ActionClassifyRequest) (string, string, error) {
		calls++
		last = req
		return verdict, reason, classifyErr
	}

	// Prompt command: classifier allows -> auto-run, no human prompt.
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); !ok {
		t.Fatalf("classifier allow should approve: %s", msg)
	}
	if calls != 1 || last.Tool != "Bash" || last.Command != "git commit -m test" || last.Cwd != "/tmp/ws" {
		t.Fatalf("unexpected classifier call: calls=%d req=%+v", calls, last)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("classifier allow must not prompt: %+v", rec.calls)
	}

	// Classifier deny blocks the command with its reason.
	verdict, reason = "deny", "pushes to production branch"
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); ok || !strings.Contains(msg, "pushes to production branch") {
		t.Fatalf("classifier deny should block: ok=%v msg=%s", ok, msg)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("classifier deny must not prompt: %+v", rec.calls)
	}

	// Classifier ask falls back to manual confirmation.
	verdict, reason = "ask", "risky but maybe intended"
	rec.calls = nil
	rec.approve = true
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); !ok {
		t.Fatalf("classifier ask should fall back to approver: %s", msg)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("classifier ask should prompt once, got %d", len(rec.calls))
	}

	// Classifier error fails closed as deny without prompting.
	classifyErr = errors.New("gateway timeout")
	rec.calls = nil
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); ok || !strings.Contains(msg, "classifier unavailable") {
		t.Fatalf("classifier error should fail closed: ok=%v msg=%s", ok, msg)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("classifier error must not prompt: %+v", rec.calls)
	}
	classifyErr = nil

	// Unknown verdict fails closed too.
	verdict = "maybe"
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); ok {
		t.Fatal("unknown classifier verdict must not auto-approve")
	}
	verdict = "allow"

	// Rule-allowed and forbidden commands never reach the classifier.
	calls = 0
	if ok, msg := b.AuthorizeShell(ctx, "ls /tmp", ""); !ok {
		t.Fatalf("allow rule should pass: %s", msg)
	}
	if ok, _ := b.AuthorizeShell(ctx, "rm -rf /", ""); ok {
		t.Fatal("forbidden rule must stay denied in auto mode")
	}
	if calls != 0 {
		t.Fatalf("classifier called for rule-decided commands: %d", calls)
	}

	// Manual mode does not classify: prompt goes to the approver.
	ap.SetMode("manual")
	rec.calls = nil
	rec.approve = true
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok {
		t.Fatal("manual mode should ask approver")
	}
	if calls != 0 || len(rec.calls) != 1 {
		t.Fatalf("manual mode should not classify: classifier=%d approver=%d", calls, len(rec.calls))
	}

	// readonly denies without classifying; auto profile and full keep their meaning.
	ap.SetMode("auto")
	b.Host.PermissionProfile = func() string { return "readonly" }
	if ok, _ := b.AuthorizeShell(ctx, "git commit -m test", ""); ok {
		t.Fatal("readonly should deny prompt command")
	}
	if calls != 0 {
		t.Fatalf("readonly must not classify, got %d calls", calls)
	}
	b.Host.PermissionProfile = func() string { return "auto" }
	verdict = "allow"
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", ""); !ok || calls != 1 {
		t.Fatalf("auto profile should classify prompt command: ok=%v calls=%d msg=%s", ok, calls, msg)
	}
	b.Host.PermissionProfile = func() string { return "full" }
	calls = 0
	if ok, _ := b.AuthorizeShell(ctx, "rm -rf /", ""); !ok || calls != 0 {
		t.Fatalf("full profile must bypass classification: calls=%d", calls)
	}
}

func TestBridgeAutoClassifierWriteVerdicts(t *testing.T) {
	b, _, rec := newTestBridge(t, "auto")
	ctx := context.Background()
	payload, _ := json.Marshal(map[string]any{"file_path": "/tmp/out.txt", "content": "hello"})
	var calls int
	var last ActionClassifyRequest
	verdict := "allow"
	b.Host.ClassifyAction = func(_ context.Context, req ActionClassifyRequest) (string, string, error) {
		calls++
		last = req
		return verdict, "write judgement", nil
	}
	req := approval.BridgeRequest{ID: "w1", Kind: approval.KindApproval, SessionID: "s1", Title: "Write", Payload: payload}

	if resp, err := b.Request(ctx, req); err != nil || !resp.Approved {
		t.Fatalf("classifier allow write: %+v err=%v", resp, err)
	}
	if calls != 1 || last.Tool != "Write" || last.Path != "/tmp/out.txt" || !strings.Contains(last.ContentPreview, "hello") {
		t.Fatalf("unexpected write classify request: calls=%d req=%+v", calls, last)
	}

	verdict = "deny"
	if _, err := b.Request(ctx, req); err == nil || !strings.Contains(err.Error(), "denied writing /tmp/out.txt") {
		t.Fatalf("classifier deny write should fail: %v", err)
	}

	verdict = "ask"
	rec.calls = nil
	rec.approve = true
	if resp, err := b.Request(ctx, req); err != nil || !resp.Approved {
		t.Fatalf("classifier ask write should fall back to approver: %+v err=%v", resp, err)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("classifier ask write should prompt once, got %d", len(rec.calls))
	}

	// Manual mode never classifies writes.
	ap := b.Policy
	ap.SetMode("manual")
	calls = 0
	rec.calls = nil
	if _, err := b.Request(ctx, req); err != nil {
		t.Fatalf("manual write approval: %v", err)
	}
	if calls != 0 || len(rec.calls) != 1 {
		t.Fatalf("manual mode should not classify writes: classifier=%d approver=%d", calls, len(rec.calls))
	}
}

// TestBridgeClassifierAskDoesNotBlock pins the auto mode contract: with
// ClassifierAskBlocks=false an ask verdict auto-runs and is audited as
// flagged_classifier, while deny and forbidden policy rules still hard-stop.
func TestBridgeClassifierAskDoesNotBlock(t *testing.T) {
	b, _, rec := newTestBridge(t, "auto")
	ctx := context.Background()
	var audit []string
	b.Host.Audit = func(tool, decision, detail string, isErr bool) {
		audit = append(audit, decision)
	}
	b.Host.ClassifierAskBlocks = func() bool { return false }
	verdict, reason := "ask", "sudo restart of a service"
	b.Host.ClassifyAction = func(_ context.Context, _ ActionClassifyRequest) (string, string, error) {
		return verdict, reason, nil
	}

	// ask no longer prompts and is recorded as a flag.
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); !ok {
		t.Fatalf("ask must auto-run when ask does not block: %s", msg)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("ask must not prompt when ask does not block: %+v", rec.calls)
	}
	if len(audit) != 1 || audit[0] != "flagged_classifier" {
		t.Fatalf("ask should be audited as flagged_classifier, got %v", audit)
	}

	// deny still blocks with its reason.
	verdict, reason = "deny", "pushes to production branch"
	if ok, msg := b.AuthorizeShell(ctx, "git commit -m test", "/tmp/ws"); ok || !strings.Contains(msg, "pushes to production branch") {
		t.Fatalf("deny must still block: ok=%v msg=%s", ok, msg)
	}

	// A forbidden policy rule stays denied regardless of the classifier.
	verdict = "allow"
	if ok, _ := b.AuthorizeShell(ctx, "rm -rf /", ""); ok {
		t.Fatal("forbidden rule must stay denied in auto mode")
	}

	// Writes follow the same contract.
	payload, _ := json.Marshal(map[string]any{"file_path": "/tmp/out.txt", "content": "hello"})
	req := approval.BridgeRequest{ID: "w1", Kind: approval.KindApproval, SessionID: "s1", Title: "Write", Payload: payload}
	verdict, reason = "ask", "writes outside the workspace"
	rec.calls = nil
	if resp, err := b.Request(ctx, req); err != nil || !resp.Approved {
		t.Fatalf("ask write must auto-run when ask does not block: resp=%+v err=%v", resp, err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("ask write must not prompt when ask does not block: %+v", rec.calls)
	}
	verdict = "deny"
	if _, err := b.Request(ctx, req); err == nil {
		t.Fatal("deny write must still fail")
	}
}
