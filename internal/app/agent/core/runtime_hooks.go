package core

import (
	"context"

	"github.com/xichan96/majortom/internal/app/agent/adapters/hooks"
)

// NotifyHook fires a notification-only lifecycle hook in the background. The
// result is discarded: notification hooks never block or alter the flow.
// Every payload carries the session id ("session") and "session_id" so a hook
// script can tell which conversation the notification belongs to.
func (rt *Runtime) NotifyHook(ctx context.Context, event string, payload map[string]any) {
	if rt == nil || rt.Hooks == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if _, ok := payload["role"]; !ok && rt.activeRoleName() != "" {
		payload["role"] = rt.activeRoleName()
	}
	sid := rt.ActiveSessionID()
	if sid == "" && rt.SessionLog != nil {
		sid = rt.SessionLog.ID()
	}
	if _, ok := payload["session"]; !ok && sid != "" {
		payload["session"] = sid
	}
	if _, ok := payload["session_id"]; !ok && sid != "" {
		payload["session_id"] = sid
	}
	if _, ok := payload["workspace"]; !ok {
		payload["workspace"] = rt.workspaceDir()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rt.Hooks.Notify(ctx, event, payload)
}

// RunHook lets the runtime fire a lifecycle hook.
func (rt *Runtime) RunHook(ctx context.Context, event string, payload map[string]any) hooks.HookResult {
	if rt == nil || rt.Hooks == nil {
		return hooks.HookResult{}
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if _, ok := payload["role"]; !ok && rt.activeRoleName() != "" {
		payload["role"] = rt.activeRoleName()
	}
	if _, ok := payload["session"]; !ok && rt.SessionLog != nil {
		payload["session"] = rt.SessionLog.ID()
	}
	if _, ok := payload["workspace"]; !ok {
		payload["workspace"] = rt.workspaceDir()
	}
	return rt.Hooks.Run(ctx, event, payload)
}
