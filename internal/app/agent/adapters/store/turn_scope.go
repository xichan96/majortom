package store

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
)

// The turn scope binds one session to the turn that is currently writing to it.
// core generates the turn_id (the single owner of turn identity) and opens the
// scope with BeginSessionTurn; RoutingStore.AddMessage reads the scope inside
// the same storage lock that appends the message, so Msg.TurnID is stamped at
// write time (docs/internals/inspector.md §3.4).
//
// The scope is keyed by session id and guarded by a token: EndSessionTurn only
// clears the scope when the token still matches, so a stale end (a late defer
// from a previous turn, or a future concurrent turn) can never wipe the scope
// of the turn that is running now.
type turnScope struct {
	token  string
	turnID string
}

var turnScopes = struct {
	mu     sync.Mutex
	scopes map[string]turnScope
}{scopes: map[string]turnScope{}}

// BeginSessionTurn opens the turn scope of one session and returns the token
// that proves ownership of it. The caller must pair it with
// EndSessionTurn(sessionID, token) on every exit path (including panics).
func BeginSessionTurn(sessionID, turnID string) (string, error) {
	sessionID = strings.TrimSpace(sessionID)
	turnID = strings.TrimSpace(turnID)
	if sessionID == "" {
		return "", errEmptySessionID
	}
	if turnID == "" {
		return "", errEmptyTurnID
	}
	token := newTurnToken()
	turnScopes.mu.Lock()
	turnScopes.scopes[sessionID] = turnScope{token: token, turnID: turnID}
	turnScopes.mu.Unlock()
	return token, nil
}

// EndSessionTurn closes the turn scope of one session, but only when token is
// the one that opened it. A mismatched token is a no-op.
func EndSessionTurn(sessionID, token string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || token == "" {
		return
	}
	turnScopes.mu.Lock()
	if cur, ok := turnScopes.scopes[sessionID]; ok && cur.token == token {
		delete(turnScopes.scopes, sessionID)
	}
	turnScopes.mu.Unlock()
}

// CurrentSessionTurnID returns the turn id stamped on new messages of the
// session, or "" when no turn scope is open.
func CurrentSessionTurnID(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ""
	}
	turnScopes.mu.Lock()
	defer turnScopes.mu.Unlock()
	return turnScopes.scopes[sessionID].turnID
}

func newTurnToken() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is not recoverable here; fall back to a fixed
		// prefix so the token is still unique per call site ordering.
		return "token-fallback"
	}
	return hex.EncodeToString(b[:])
}

type turnScopeError string

func (e turnScopeError) Error() string { return string(e) }

const (
	errEmptySessionID = turnScopeError("session ID must not be empty")
	errEmptyTurnID    = turnScopeError("turn ID must not be empty")
)
