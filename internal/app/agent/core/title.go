package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	agenttypes "github.com/xichan96/cortex/agent/types"
	cortexconfig "github.com/xichan96/cortex/session/config"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// Session title generation (docs/designs/harness-borrowing.md §3.5).
//
// A session's title is a last-writer-wins field with a source: the deterministic
// fallback (derived from the first user message) is written first, then an
// asynchronous lightweight model call may upgrade it to a provider title. A user
// rename pins the title (source=user) and no generated title can overwrite it.
// The auxiliary model call never enters the conversation history.

const (
	// titleMaxInputBytes caps the user messages sent to the title model.
	titleMaxInputBytes = 4000
	// titleMaxOutputTokens caps the title reply.
	titleMaxOutputTokens = 64
	// titleTimeout bounds the whole auxiliary request.
	titleTimeout = 15 * time.Second
	// maxSessionTitleRunes caps a generated or user-assigned title (ellipsis included).
	maxSessionTitleRunes = 80
	// titleRetryDelay is the first backoff before retrying a failed title call.
	titleRetryDelay = 2 * time.Second
	// titleMaxAttempts bounds the retries of one generation.
	titleMaxAttempts = 2
)

// titleSystemPrompt asks for a short, plain-text title in the user's language.
const titleSystemPrompt = `You name chat sessions. Reply with ONE line of plain text, at most 60 characters, in the same language as the user's message. No quotes, no markdown, no trailing punctuation, no explanation.`

// fallbackSessionTitle derives the deterministic title of a session from its
// first user message: the same unwrapping and skill-prompt folding the session
// list preview uses, so a session is never nameless.
func fallbackSessionTitle(data store.SessionData) string {
	for _, m := range data.Messages {
		if m.Role != "user" {
			continue
		}
		if p := store.SessionPreview(m.Content); p != "" {
			return p
		}
	}
	return ""
}

// titleInput collects the first user messages of a session, bounded in bytes.
func titleInput(data store.SessionData, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = titleMaxInputBytes
	}
	var b strings.Builder
	for _, m := range data.Messages {
		if m.Role != "user" {
			continue
		}
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(text)
		if b.Len() >= maxBytes {
			break
		}
	}
	out := b.String()
	if len(out) > maxBytes {
		out = out[:maxBytes]
	}
	return out
}

// sanitizeGeneratedTitle turns a model reply into a single-line title: the first
// non-empty line, markdown emphasis and wrapping quotes stripped, whitespace
// collapsed and the rune count capped.
func sanitizeGeneratedTitle(reply string) string {
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimLeft(line, "#-*• \t")
		line = strings.Trim(line, "`\"'“”‘’*_ ")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		if r := []rune(line); len(r) > maxSessionTitleRunes {
			line = string(r[:maxSessionTitleRunes-1]) + "…"
		}
		return line
	}
	return ""
}

// generateTitle calls the lightweight model for a title of the given user text.
// It returns an error when the model is unavailable or the reply is unusable, so
// the caller can keep the deterministic fallback.
func (rt *Runtime) generateTitle(ctx context.Context, input string) (string, error) {
	if rt == nil {
		return "", errors.New("title: runtime not initialized")
	}
	cfg := rt.Config
	model := strings.TrimSpace(cfg.TitleModel)
	if model == "" {
		model = strings.TrimSpace(cfg.Model)
	}
	if model == "" {
		return "", errors.New("title: no model configured")
	}
	if strings.TrimSpace(input) == "" {
		return "", errors.New("title: empty input")
	}
	maxTokens := cfg.TitleMaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = titleMaxOutputTokens
	}
	ccfg := lightweightLLMConfig(cfg, model, maxTokens)
	llm, err := cortexconfig.CreateLLMProvider(ccfg)
	if err != nil {
		return "", err
	}
	timeout := time.Duration(cfg.TitleTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = titleTimeout
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := llm.ChatWithTools(tctx, []agenttypes.Message{
		{Role: "system", Content: titleSystemPrompt},
		{Role: "user", Content: input},
	}, nil)
	if err != nil {
		return "", err
	}
	title := sanitizeGeneratedTitle(resp.Content)
	if title == "" {
		return "", errors.New("title: model returned an empty title")
	}
	return title, nil
}

// maybeGenerateSessionTitle schedules title generation for the active session
// after a turn. It is a no-op for automated runs, subagent sessions, disabled
// config and sessions already pinned by a user rename.
func (rt *Runtime) maybeGenerateSessionTitle() {
	if rt == nil || rt.Store == nil || !rt.Config.TitleGeneration || rt.Automated() {
		return
	}
	if rt.isSubagentSession() {
		return
	}
	sessionID := rt.ActiveSessionID()
	if sessionID == "" {
		return
	}
	data, err := store.LoadSession(rt.Store.Dir, sessionID)
	if err != nil || data.TitleSource == store.TitleSourceUser {
		return
	}
	input := titleInput(data, rt.Config.TitleMaxInputBytes)
	if input == "" {
		return
	}
	// The deterministic fallback is written before the model call so the list
	// shows a meaningful name immediately, even if the provider is slow or fails.
	fallback := fallbackSessionTitle(data)
	if fallback != "" && data.TitleSource == "" {
		if stored, ok, err := store.SaveGeneratedSessionTitle(rt.Store.Dir, sessionID, fallback, store.TitleSourceFallback, ""); err == nil && ok {
			rt.emitSessionTitle(sessionID, stored)
		}
	}
	go rt.generateSessionTitleAsync(sessionID, input)
}

// generateSessionTitleAsync upgrades a fallback title to a provider title. It
// retries once on failure and gives up silently: the fallback title stays.
func (rt *Runtime) generateSessionTitleAsync(sessionID, input string) {
	ctx, cancel := context.WithTimeout(context.Background(), titleTimeout*time.Duration(titleMaxAttempts)+titleRetryDelay)
	defer cancel()
	for attempt := 0; attempt < titleMaxAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(titleRetryDelay):
			}
		}
		title, err := rt.generateTitle(ctx, input)
		if err != nil {
			continue
		}
		stored, ok, err := store.SaveGeneratedSessionTitle(rt.Store.Dir, sessionID, title, store.TitleSourceProvider, "")
		if err != nil || !ok {
			return
		}
		rt.emitSessionTitle(sessionID, stored)
		return
	}
}

// emitSessionTitle publishes a title change so hosts can update their session
// list without re-fetching it.
func (rt *Runtime) emitSessionTitle(sessionID, title string) {
	if rt == nil || rt.Agent == nil || strings.TrimSpace(title) == "" {
		return
	}
	rt.Agent.emit(Event{Type: "session_title", Content: title, SessionID: sessionID})
}

// RefreshSessionTitle regenerates the title of a session on demand (the Web
// "refresh title" action). It writes the fallback first and then asks the model;
// a user-pinned title is left alone unless force is set.
func (rt *Runtime) RefreshSessionTitle(ctx context.Context, sessionID string, force bool) (string, error) {
	if rt == nil || rt.Store == nil {
		return "", errors.New("note store not initialized")
	}
	data, err := store.LoadSession(rt.Store.Dir, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) || strings.Contains(err.Error(), "session not found") {
			return "", fmt.Errorf("%w: %s", store.ErrSessionNotFound, sessionID)
		}
		return "", err
	}
	if data.TitleSource == store.TitleSourceUser && !force {
		return data.Title, nil
	}
	if force {
		// RenameSession pins the title (source=user) even when clearing it, so a
		// forced refresh clears the pin by renaming to a generated fallback first.
		if _, err := store.RenameSession(rt.Store.Dir, sessionID, ""); err != nil {
			return "", err
		}
		data.TitleSource = ""
		data.Title = ""
	}
	input := titleInput(data, rt.Config.TitleMaxInputBytes)
	if input == "" {
		return "", errors.New("session has no user message to title")
	}
	fallback := fallbackSessionTitle(data)
	if fallback != "" {
		if _, _, err := store.SaveGeneratedSessionTitle(rt.Store.Dir, sessionID, fallback, store.TitleSourceFallback, ""); err != nil {
			return "", err
		}
	}
	title, err := rt.generateTitle(ctx, input)
	if err != nil {
		return fallback, nil
	}
	stored, ok, err := store.SaveGeneratedSessionTitle(rt.Store.Dir, sessionID, title, store.TitleSourceProvider, "")
	if err != nil {
		return "", err
	}
	if !ok {
		// A concurrent user rename won; report what is stored now.
		if cur, lerr := store.LoadSession(rt.Store.Dir, sessionID); lerr == nil {
			return cur.Title, nil
		}
		return fallback, nil
	}
	rt.emitSessionTitle(sessionID, stored)
	return stored, nil
}

// isSubagentSession reports whether this runtime is a subagent session, whose
// titles are not generated (the parent session owns the visible name). Task
// sessions are named "task-<id>" and are filtered from the session list.
func (rt *Runtime) isSubagentSession() bool {
	if rt == nil {
		return false
	}
	return strings.HasPrefix(rt.ActiveSessionID(), "task-")
}
