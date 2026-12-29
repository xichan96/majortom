package core

import (
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/policy"
)

// NewIsolatedRuntime builds a per-session runtime for one isolated agent turn
// (scheduled agent.task or background_task). It creates the session when
// sessionID is empty, applies the model/permission/max_steps overrides on the
// copied config, installs the approver, and marks the runtime automated or
// conversational. Shared by scheduler.runAgentTask and background_task so
// timeout/permission/session behavior cannot drift.
func (host *Runtime) NewIsolatedRuntime(sessionID, modelName, permissionProfile string, maxSteps int, approver policy.Approver, automated bool) (*Runtime, error) {
	if strings.TrimSpace(sessionID) == "" {
		id, err := NewEmptySession(host.Store)
		if err != nil {
			return nil, err
		}
		sessionID = id
	}
	srt, err := NewSessionRuntime(host, sessionID)
	if err != nil {
		return nil, err
	}
	if m := strings.TrimSpace(modelName); m != "" {
		srt.Config.Model = m
	}
	if maxSteps > 0 {
		srt.Config.MaxSteps = maxSteps
	}
	if p := normalizePermissionProfile(permissionProfile); p != "" {
		srt.Config.RolePermissions = nil
		srt.Config.WorkspacePermissions = nil
		srt.Config.PermissionProfile = p
	}
	if approver != nil {
		srt.SetApprover(approver)
	}
	srt.SetAutomated(automated)
	srt.ApplyPermissionProfile()
	return srt, nil
}
