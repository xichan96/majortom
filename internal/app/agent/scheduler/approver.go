package scheduler

import (
	"context"

	"github.com/xichan96/majortom/internal/app/agent/policy"
)

// allowAllApprover is the non-interactive approver mounted on scheduled-task runtimes.
// It never prompts: a scheduled run has no browser attached, so the WebSocket approver
// would block until timeout (docs/adr/0004-scheduled-tasks.md §2).
//
// It is only ever installed on a per-session runtime created for one task run; the host
// runtime keeps its own approver, so interactive approvals are unaffected.
type allowAllApprover struct{}

var _ policy.Approver = allowAllApprover{}

// Approve allows every request.
func (allowAllApprover) Approve(ctx context.Context, _ policy.ApprovalRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}
