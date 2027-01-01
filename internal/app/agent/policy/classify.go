package policy

import (
	"context"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// ActionClassifyRequest describes an action that auto mode / the auto
// permission profile is about to approve without asking the user.
type ActionClassifyRequest struct {
	Tool           string `json:"tool"`
	Command        string `json:"command,omitempty"`
	Path           string `json:"path,omitempty"`
	ContentPreview string `json:"content_preview,omitempty"`
	ArgsPreview    string `json:"args_preview,omitempty"`
	Cwd            string `json:"cwd,omitempty"`
	Workspace      string `json:"workspace,omitempty"`
}

// Verdicts returned by a host classifier (see BridgeHost.ClassifyAction).
const (
	ClassifyAllow = "allow"
	ClassifyAsk   = "ask"
	ClassifyDeny  = "deny"
)

// classifierAskBlocks reports whether an "ask" verdict should fall back to a
// manual confirmation. It defaults to true (the conservative behavior); the
// host may flip it so auto mode really auto-approves prompt actions and only
// keeps the deny verdict as a hard stop.
func (b *ApprovalBridge) classifierAskBlocks() bool {
	if b == nil || b.Host.ClassifierAskBlocks == nil {
		return true
	}
	return b.Host.ClassifierAskBlocks()
}

// classifyAutoAction asks the host classifier about an action that would
// otherwise be auto-approved. classified is false when no classifier is wired
// (legacy auto-approve behavior); an error or unknown verdict fails closed as
// deny so auto mode never auto-approves an unclassified prompt action.
func (b *ApprovalBridge) classifyAutoAction(ctx context.Context, req ActionClassifyRequest) (verdict, reason string, classified bool) {
	if b == nil || b.Host.ClassifyAction == nil {
		return ClassifyAllow, "", false
	}
	v, r, err := b.Host.ClassifyAction(ctx, req)
	if err != nil {
		return ClassifyDeny, "permission classifier unavailable: " + err.Error(), true
	}
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case ClassifyAllow, ClassifyAsk, ClassifyDeny:
		return v, strings.TrimSpace(r), true
	default:
		return ClassifyDeny, fmt.Sprintf("permission classifier returned unknown verdict %q", v), true
	}
}

// writeContentPreview builds the bounded content preview sent to the classifier.
func writeContentPreview(toolName string, args map[string]any) string {
	if toolName == "Edit" {
		return fmt.Sprintf("old content preview:\n%s\nnew content preview:\n%s",
			util.ClipRunes(stringArg(args, "old_string"), 1200),
			util.ClipRunes(stringArg(args, "new_string"), 1200))
	}
	return util.ClipRunes(stringArg(args, "content"), 2400)
}
