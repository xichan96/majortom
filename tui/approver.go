package tui

import (
	"context"

	"github.com/xichan96/majortom/internal/app/agent"
)

type approvalReq struct {
	req  agent.ApprovalRequest
	resp chan agent.ApprovalDecision
}

// tuiApprover 把审批请求转发给 TUI 对话框并等待用户选择（支持 once/session/workspace/always）。
type tuiApprover struct {
	ch          chan approvalReq
	autoApprove bool
}

// IsAutoApprove 供审批策略判断 --yes 是否生效。
func (a *tuiApprover) IsAutoApprove() bool { return a != nil && a.autoApprove }

func (a *tuiApprover) Approve(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
	dec, err := a.ApproveScoped(ctx, req)
	return dec.Allowed, err
}

func (a *tuiApprover) ApproveScoped(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
	if err := ctx.Err(); err != nil {
		return agent.ApprovalDecision{}, err
	}
	if a.autoApprove && !req.DefaultDeny {
		return agent.ApprovalDecision{Allowed: true, Scope: "once"}, nil
	}
	ar := approvalReq{req: req, resp: make(chan agent.ApprovalDecision, 1)}
	select {
	case a.ch <- ar:
	case <-ctx.Done():
		return agent.ApprovalDecision{}, ctx.Err()
	}
	select {
	case dec := <-ar.resp:
		return dec, nil
	case <-ctx.Done():
		return agent.ApprovalDecision{}, ctx.Err()
	}
}
