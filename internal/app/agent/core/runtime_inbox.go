package core

import "strings"

// setPendingInbox stores the inbox entries to inject into the next session
// system prompt (consumed once by RunTurn).
func (rt *Runtime) setPendingInbox(entries []inboxEntry) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.pendingInbox = append([]inboxEntry(nil), entries...)
	rt.mu.Unlock()
}

func (rt *Runtime) registerSessionRuntime(sessionID string, child *Runtime) {
	if rt == nil || child == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	rt.mu.Lock()
	if rt.sessionRuntimes == nil {
		rt.sessionRuntimes = map[string]*Runtime{}
	}
	rt.sessionRuntimes[sessionID] = child
	rt.mu.Unlock()
}

func (rt *Runtime) unregisterSessionRuntime(sessionID string, child *Runtime) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	if rt.sessionRuntimes[sessionID] == child {
		delete(rt.sessionRuntimes, sessionID)
	}
	rt.mu.Unlock()
}

func (rt *Runtime) findSessionRuntime(sessionID string) *Runtime {
	if rt == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	host := rt
	if rt.borrowed && rt.parent != nil {
		host = rt.parent
	}
	host.mu.Lock()
	child := host.sessionRuntimes[sessionID]
	host.mu.Unlock()
	if child != nil {
		return child
	}
	if host.ActiveSessionID() == sessionID {
		return host
	}
	return nil
}

// trySteerTaskNotification attempts to deliver a background notification into
// an active turn of sessionID. It returns false when no turn is active or the
// steer fails, so the caller can persist it in the session inbox instead.
func (rt *Runtime) trySteerTaskNotification(sessionID, text string) bool {
	if rt == nil || strings.TrimSpace(text) == "" {
		return false
	}
	target := rt.findSessionRuntime(sessionID)
	if target == nil || target.CurrentTurnID() == "" {
		return false
	}
	target.mu.Lock()
	sess := target.cortexSession
	target.mu.Unlock()
	if sess == nil {
		return false
	}
	if err := sess.TrySteer(cortexInput(text, nil)); err != nil {
		return false
	}
	return true
}
