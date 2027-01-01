package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cortextypes "github.com/xichan96/cortex/agent/types"
	"github.com/xichan96/cortex/session/chatstore"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/appdto"
)

// ---------- session file I/O ----------

func sanitizeSessionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("session ID must not be empty")
	}
	if strings.ContainsAny(id, `/\\.`) || strings.Contains(id, "..") {
		return "", errors.New("invalid session ID")
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return "", fmt.Errorf("invalid session ID character: %q", r)
		}
	}
	return id, nil
}

// SessionsDir returns the sessions directory for the given data directory.
func SessionsDir(root string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return filepath.Join(root, "sessions")
}

func sessionFilePath(root, id string) (string, error) {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return "", err
	}
	dir := SessionsDir(root)
	if dir == "" {
		return "", errors.New("note store not initialized")
	}
	return filepath.Join(dir, clean+".json"), nil
}

func readSessionFile(path, id string) (SessionData, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SessionData{}, fmt.Errorf("session not found: %s", id)
		}
		return SessionData{}, err
	}
	var data SessionData
	if err := json.Unmarshal(raw, &data); err != nil {
		return SessionData{}, fmt.Errorf("failed to parse session: %w", err)
	}
	if data.ID == "" {
		data.ID = id
	}
	return data, nil
}

func writeSessionFile(path string, data SessionData) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if data.Updated == "" {
		data.Updated = time.Now().Format(time.RFC3339)
	}
	// Compact JSON: session files are machine state; avoiding indentation cuts
	// write size and marshal time on the per-step append path.
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NewSessionFile creates a new empty session file and returns its ID.
func NewSessionFile(root string) (string, error) {
	return cachedNewSessionFile(root)
}

// LoadSession reads the persisted data of the given session.
func LoadSession(root, id string) (SessionData, error) {
	return cachedLoadSession(root, id)
}

// SaveSession atomically writes the session data (the caller refreshes the Updated field as needed).
func SaveSession(root string, data SessionData) error {
	if data.Messages == nil {
		data.Messages = []Msg{}
	}
	return cachedSaveSession(root, data)
}

// SaveSessionGoal updates only the Goal field of the session, keeping the message history.
func SaveSessionGoal(root, id string, goal *appdto.GoalState) error {
	return cachedSaveSessionGoal(root, id, goal)
}

// TouchSession marks the session as updated now and makes its current in-memory state visible to
// ListSessions. A turn's messages reach the cache before they reach disk, so a freshly started
// session would otherwise be missing from the list until the turn ends.
func TouchSession(root, id string) error {
	return cachedTouchSession(root, id)
}

// AttachSessionThinking stores the reasoning stream of the turn that just finished on the
// session's trailing assistant messages. The cortex memory provider persists the message body
// but not the reasoning, so without this the thinking field could never be indexed
// (docs/designs/harness-borrowing.md §3.2). Messages that already carry thinking are left
// alone, so a retry does not duplicate the text.
func AttachSessionThinking(root, id, thinking string) {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return
	}
	thinking = strings.TrimSpace(thinking)
	if thinking == "" {
		return
	}
	data, err := LoadSession(root, clean)
	if err != nil {
		return
	}
	changed := false
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := &data.Messages[i]
		if m.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(m.Thinking) != "" {
			break
		}
		m.Thinking = thinking
		changed = true
	}
	if !changed {
		return
	}
	_ = SaveSession(root, data)
}

// SaveSessionWorkspace updates only the Workspace field of the session, keeping the message history.
func SaveSessionWorkspace(root, id, workspace string) error {
	return cachedSaveSessionWorkspace(root, id, workspace)
}

// SaveSessionTodos stores the session's task list (the todo tool snapshot), keeping the message
// history. An empty list clears the stored checklist.
func SaveSessionTodos(root, id string, tasks []appdto.TodoTask) error {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return err
	}
	if !SessionExists(root, clean) {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
	}
	return cachedSaveSessionTodos(root, clean, tasks)
}

// SaveSessionPermissionPreset updates only the PermissionPreset field of the session, keeping the
// message history. An empty preset clears the per-session choice so the session falls back to the
// runtime default.
func SaveSessionPermissionPreset(root, id, preset string) error {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return err
	}
	if !SessionExists(root, clean) {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
	}
	return cachedSaveSessionPermissionPreset(root, clean, strings.TrimSpace(preset))
}

// maxSessionTitleRunes caps a user-assigned session title (ellipsis included).
const maxSessionTitleRunes = 80

// Title sources recorded in SessionData.TitleSource.
const (
	TitleSourceUser     = "user"
	TitleSourceFallback = "fallback"
	TitleSourceProvider = "provider"
)

// SaveGeneratedSessionTitle stores a generated (fallback or provider) title unless the session
// has been pinned by a user rename. expectedSource is the source the caller observed before
// generating: an empty expectedSource accepts any non-user state, so a title generated for a
// session that already has a fallback title can still be upgraded to the provider title.
// It returns the stored title and whether it was written.
func SaveGeneratedSessionTitle(root, id, title, source, expectedSource string) (string, bool, error) {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return "", false, err
	}
	if !SessionExists(root, clean) {
		return "", false, fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
	}
	title = normalizeSessionTitle(title)
	if title == "" {
		return "", false, nil
	}
	return cachedSaveGeneratedSessionTitle(root, clean, title, source, expectedSource)
}

// normalizeSessionTitle collapses whitespace and caps a title at maxSessionTitleRunes.
func normalizeSessionTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > maxSessionTitleRunes {
		title = string(r[:maxSessionTitleRunes-1]) + "…"
	}
	return title
}

// RenameSession sets the user-visible title of a session; an empty title clears it so the list
// falls back to the derived preview. History and the Updated timestamp stay untouched, so
// renaming does not reorder the session list. It returns the normalised title.
func RenameSession(root, id, title string) (string, error) {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return "", err
	}
	if !SessionExists(root, clean) {
		return "", fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
	}
	title = normalizeSessionTitle(title)
	// 清空标题（title == ""）是取消 pin：来源也清空，后续自动生成可以重新接管。
	source := TitleSourceUser
	if title == "" {
		source = ""
	}
	if err := cachedSaveSessionTitle(root, clean, title, source); err != nil {
		if errors.Is(err, ErrSessionNotFound) || strings.Contains(err.Error(), "session not found") {
			return "", fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
		}
		return "", err
	}
	return title, nil
}

// SessionExists reports whether a session file exists.
func SessionExists(root, id string) bool {
	path, err := sessionFilePath(root, id)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// ErrSessionNotFound is returned when the requested session has no persisted file.
var ErrSessionNotFound = errors.New("session not found")

// DeleteSession removes a session's persisted files (JSON history and Markdown log) and drops its
// cached state, so a pending write-behind flush cannot resurrect the deleted file.
func DeleteSession(root, id string) error {
	clean, err := sanitizeSessionID(id)
	if err != nil {
		return err
	}
	path, err := sessionFilePath(root, clean)
	if err != nil {
		return err
	}
	evictSessionCache(path)
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrSessionNotFound, clean)
		}
		// Unexpected I/O failure: the file is still there, so let it stay usable.
		unforgetSessionCache(path)
		return err
	}
	sessionIndexForget(root, clean)
	searchIndexForget(root, clean)
	if err := os.Remove(strings.TrimSuffix(path, ".json") + ".md"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(strings.TrimSuffix(path, ".json") + ".summary.log"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SessionPreview builds the one-line preview shown in the session list. Expanded skill
// prompts (`<skill name="x">…`) are folded back to `/<name> <request>` so the list shows what
// the user asked for instead of the skill body (or a bare "(skill invocation)").
func SessionPreview(content string) string {
	return sessionPreview(content)
}

// sessionPreview builds the one-line preview shown in the session list. Expanded skill
// prompts (`<skill name="x">…`) are folded back to `/<name> <request>` so the list shows what
// the user asked for instead of the skill body (or a bare "(skill invocation)").
func sessionPreview(content string) string {
	content = strings.TrimSpace(content)
	if text, ok := inputEnvelopeText(content); ok {
		content = text
	}
	if name, request, ok := splitSkillPrompt(content); ok {
		content = "/" + name
		if request != "" {
			content += " " + request
		}
	}
	content = strings.Join(strings.Fields(content), " ")
	r := []rune(content)
	if len(r) > 60 {
		content = string(r[:60]) + "…"
	}
	return content
}

// inputEnvelopeText unwraps the `Input: {...}` envelope cortex's memory adapter writes for
// messages that carry structured parts (text + images). Without unwrapping, the session list
// preview shows raw JSON (or just the truncated blob) instead of what the user typed.
func inputEnvelopeText(content string) (string, bool) {
	const prefix = "Input: "
	if !strings.HasPrefix(content, prefix) {
		return "", false
	}
	var env struct {
		Input string `json:"input"`
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(content, prefix)), &env) != nil {
		return "", false
	}
	parts := make([]string, 0, len(env.Parts)+1)
	for _, p := range env.Parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			parts = append(parts, p.Text)
		}
	}
	if strings.TrimSpace(env.Input) != "" {
		parts = append(parts, env.Input)
	}
	if len(parts) == 0 {
		// 只有图片的消息：别把整段 base64 JSON 当预览。
		if strings.Contains(content, `"image_data"`) {
			return "[image]", true
		}
		return "", false
	}
	return strings.Join(parts, " "), true
}

// splitSkillPrompt extracts the skill name and the trailing user request from an expanded
// skill prompt. The request trailer exists in two spellings (English and older Chinese prompts);
// the last occurrence wins so sample text inside the skill body is not mistaken for it.
func splitSkillPrompt(content string) (name, request string, ok bool) {
	const marker = `<skill name="`
	idx := strings.Index(content, marker)
	if idx < 0 {
		return "", "", false
	}
	rest := content[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end <= 0 {
		return "", "", false
	}
	name = rest[:end]
	for _, req := range []string{"User request: ", "用户请求："} {
		if at := strings.LastIndex(content, req); at >= 0 {
			request = strings.TrimSpace(content[at+len(req):])
			break
		}
	}
	return name, request, true
}

// ListSessions lists recent sessions (newest update first). The summaries come from the
// sidecar index (session_index.go), so listing does not deserialise every session history.
func ListSessions(root string, limit int) []SessionMeta {
	return listSessionsIndexed(root, limit)
}

// FormatSessionList formats the session list.
func FormatSessionList(sessions []SessionMeta, currentID string) string {
	if len(sessions) == 0 {
		return "(no past sessions)"
	}
	var b strings.Builder
	b.WriteString("Recent sessions (use /resume <index|session id> to resume):\n")
	for i, s := range sessions {
		cur := ""
		if s.ID == currentID {
			cur = "  [current]"
		}
		ts := "-"
		if !s.Updated.IsZero() {
			ts = s.Updated.Local().Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(&b, "  %d. %s  %s  %d turns  %s%s\n", i+1, s.ID, ts, s.Turns, s.DisplayTitle(), cur)
	}
	return strings.TrimRight(b.String(), "\n")
}

func parsePositiveInt(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(r-'0')
	}
	if n <= 0 {
		return 0, errors.New("not a positive integer")
	}
	return n, nil
}

// ResolveSessionRef resolves an index or session ID to a session ID.
func ResolveSessionRef(root, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("specify a session index or session ID")
	}
	if n, err := parsePositiveInt(ref); err == nil {
		sessions := ListSessions(root, 20)
		if n < 1 || n > len(sessions) {
			return "", fmt.Errorf("session index out of range (1-%d)", len(sessions))
		}
		return sessions[n-1].ID, nil
	}
	return sanitizeSessionID(ref)
}

// ---------- chatstore.Provider (cortex engine history persistence) ----------

type sessionIDKey struct{}

// WithSessionID stores the session ID in ctx so the RoutingStore can route to the matching session file.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionIDKey{}, sessionID)
}

// SessionFor extracts the session identifier from ctx.
func SessionFor(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(sessionIDKey{}).(string)
	return id, ok && id != ""
}

// ObserveFunc observes one session persistence operation.
type ObserveFunc func(op string, dur time.Duration, bytes int, isError bool)

// RoutingStore persists cortex's chatstore.Provider into ~/.majortom/sessions/<id>.json.
type RoutingStore struct {
	root   string
	window int
	mu     sync.Mutex
	stats  chatstore.Stats
	// Observe optionally receives persistence metrics (nil = disabled).
	Observe ObserveFunc
}

var (
	_ chatstore.Provider     = (*RoutingStore)(nil)
	_ chatstore.SummaryStore = (*RoutingStore)(nil)
)

// NewRoutingStore builds the shared history store. window<=0 falls back to 100.
func NewRoutingStore(root string, window int) *RoutingStore {
	if window <= 0 {
		window = 100
	}
	return &RoutingStore{root: root, window: window}
}

func (r *RoutingStore) observe(op string, start time.Time, bytes int, err error) {
	if r == nil || r.Observe == nil {
		return
	}
	r.Observe(op, time.Since(start), bytes, err != nil)
}

func (r *RoutingStore) update(ctx context.Context, op string, fn func(*SessionData)) error {
	start := time.Now()
	id, ok := SessionFor(ctx)
	if !ok {
		r.observe(op, start, 0, nil)
		return nil
	}
	entry, err := cacheEntryFor(r.root, id)
	if err != nil {
		r.observe(op, start, 0, err)
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.lastUsed = time.Now()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.data = SessionData{ID: id, Messages: []Msg{}}
		entry.loaded = true
	}
	fn(&entry.data)
	entry.markDirtyLocked()
	r.observe(op, start, 0, nil)
	return nil
}

func cortexToMsg(m cortextypes.Message) Msg {
	out := Msg{
		Role:       m.Role,
		Content:    m.Content,
		ToolCallID: m.ToolCallID,
		ToolName:   m.Name,
	}
	if m.Usage.TotalTokens > 0 || m.Usage.PromptTokens > 0 {
		out.Usage = &Usage{
			PromptTokens:     m.Usage.PromptTokens,
			CompletionTokens: m.Usage.CompletionTokens,
			TotalTokens:      m.Usage.TotalTokens,
		}
	}
	for _, tc := range m.ToolCalls {
		args, _ := json.Marshal(tc.Function.Arguments)
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: args})
	}
	for _, part := range m.Parts {
		switch p := part.(type) {
		case cortextypes.ImageDataPart:
			out.Attachments = append(out.Attachments, Attachment{
				MimeType: p.MIMEType,
				Data:     base64.StdEncoding.EncodeToString(p.Data),
			})
		case cortextypes.TextPart:
			if out.Content == "" {
				out.Content = p.Text
			}
		}
	}
	return out
}

func msgToCortex(m Msg) cortextypes.Message {
	out := cortextypes.Message{
		Role:       m.Role,
		Content:    m.Content,
		Name:       m.ToolName,
		ToolCallID: m.ToolCallID,
	}
	if len(m.Attachments) > 0 {
		parts := []cortextypes.MessagePart{cortextypes.TextPart{Text: m.Content}}
		for _, at := range m.Attachments {
			if data, err := base64.StdEncoding.DecodeString(at.Data); err == nil {
				parts = append(parts, cortextypes.ImageDataPart{Data: data, MIMEType: at.MimeType})
			}
		}
		out.Parts = parts
		out.Content = ""
	}
	for _, tc := range m.ToolCalls {
		var args map[string]interface{}
		if len(tc.Arguments) > 0 {
			_ = json.Unmarshal(tc.Arguments, &args)
		}
		if args == nil {
			args = map[string]interface{}{}
		}
		out.ToolCalls = append(out.ToolCalls, cortextypes.ToolCall{
			ID: tc.ID, Type: "function",
			Function: cortextypes.ToolFunction{Name: tc.Name, Arguments: args},
		})
	}
	if u := m.Usage; u != nil {
		out.Usage = cortextypes.Usage{
			PromptTokens:     u.PromptTokens,
			CompletionTokens: u.CompletionTokens,
			TotalTokens:      u.TotalTokens,
		}
	}
	return out
}

// CortexToMsg and MsgToCortex are exposed to core for history synchronization.
func CortexToMsg(m cortextypes.Message) Msg { return cortexToMsg(m) }
func MsgToCortex(m Msg) cortextypes.Message { return msgToCortex(m) }

func (r *RoutingStore) AddMessage(ctx context.Context, msg chatstore.Message) error {
	m := cortexToMsg(msg)
	if err := r.update(ctx, "session_add_message", func(d *SessionData) {
		// Stamp the turn identity inside the storage lock that appends the
		// message, so a concurrent EndSessionTurn cannot tear the pair apart.
		if id, ok := SessionFor(ctx); ok {
			m.TurnID = CurrentSessionTurnID(id)
		}
		d.Messages = append(d.Messages, m)
	}); err != nil {
		return err
	}
	r.mu.Lock()
	r.stats.MessageCount++
	r.stats.TotalTokens += chatstore.EstimateTokens(msg.Content)
	r.mu.Unlock()
	return nil
}

func (r *RoutingStore) GetMessages(ctx context.Context, limit int) ([]chatstore.Message, error) {
	start := time.Now()
	id, ok := SessionFor(ctx)
	if !ok {
		r.observe("session_get_messages", start, 0, nil)
		return nil, nil
	}
	entry, err := cacheEntryFor(r.root, id)
	if err != nil {
		r.observe("session_get_messages", start, 0, err)
		return nil, err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.lastUsed = time.Now()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.data = SessionData{ID: id, Messages: []Msg{}}
		entry.loaded = true
	}
	// Conversion (tool JSON args etc.) is cached until the next mutation.
	if entry.cortexCache == nil {
		converted := make([]chatstore.Message, len(entry.data.Messages))
		for i, m := range entry.data.Messages {
			converted[i] = msgToCortex(m)
		}
		entry.cortexCache = converted
	}
	// limit <= 0 means the full stored history, matching the SQLite provider
	// and what Hybrid.Compress expects when it passes 0 to build a summary.
	// Applying the message window here hid the user/assistant turns of a long
	// turn whose tool results alone exceeded the window: compaction then
	// summarized only tool messages and dropped the actual conversation, so a
	// follow-up like "yes" had no question to answer. Engine prompt size is
	// bounded by cortex's compression threshold and token-budget trimming.
	msgs := entry.cortexCache
	if limit > 0 && len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	out := make([]chatstore.Message, len(msgs))
	copy(out, msgs)
	r.observe("session_get_messages", start, len(out), nil)
	return out, nil
}

func (r *RoutingStore) GetSummary(ctx context.Context) (string, error) {
	start := time.Now()
	id, ok := SessionFor(ctx)
	if !ok {
		r.observe("session_get_summary", start, 0, nil)
		return "", nil
	}
	entry, err := cacheEntryFor(r.root, id)
	if err != nil {
		r.observe("session_get_summary", start, 0, err)
		return "", err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		r.observe("session_get_summary", start, 0, nil)
		return "", nil
	}
	sum := entry.data.Summary
	r.observe("session_get_summary", start, len(sum), nil)
	return sum, nil
}

func (r *RoutingStore) LoadSummary(ctx context.Context) (string, error) {
	if id := chatstore.SummarySessionFromContext(ctx); id != "" {
		ctx = WithSessionID(ctx, id)
	}
	return r.GetSummary(ctx)
}

func (r *RoutingStore) SaveSummary(ctx context.Context, summary string) error {
	if id := chatstore.SummarySessionFromContext(ctx); id != "" {
		ctx = WithSessionID(ctx, id)
	}
	// The summary is persisted and then replayed into every later prompt, so a
	// credential that leaked into the transcript would keep leaking for the rest
	// of the session. Redact once, here, before it reaches the session file, the
	// summary snapshot log, and the model.
	summary = audit.RedactSecrets(summary)
	err := r.update(ctx, "session_save_summary", func(d *SessionData) { d.Summary = summary })
	if err == nil {
		if id, ok := SessionFor(ctx); ok {
			r.appendSummarySnapshot(id, summary)
			// Persist immediately: a summary that only lives in the cache is lost on a
			// crash, and the next start would inject a stale (possibly wrong) summary.
			_ = FlushSession(r.root, id)
		}
	}
	return err
}

// ClearSummary drops the compaction summary while keeping the stored messages.
// Unlike SaveSummary("") it does not append a snapshot line, and it flushes the
// session so the cleared state survives a restart.
func (r *RoutingStore) ClearSummary(ctx context.Context) error {
	if id := chatstore.SummarySessionFromContext(ctx); id != "" {
		ctx = WithSessionID(ctx, id)
	}
	err := r.update(ctx, "session_clear_summary", func(d *SessionData) { d.Summary = "" })
	if err == nil {
		if id, ok := SessionFor(ctx); ok {
			_ = FlushSession(r.root, id)
		}
	}
	return err
}

// appendSummarySnapshot records every summary write (save or clear) to
// <session>.summary.log so the exact text injected into the model stays
// auditable even after a later compaction overwrites it.
func (r *RoutingStore) appendSummarySnapshot(id, summary string) {
	clean, err := sanitizeSessionID(id)
	if err != nil || strings.TrimSpace(r.root) == "" {
		return
	}
	dir := SessionsDir(r.root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, clean+".summary.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	label := "save"
	if strings.TrimSpace(summary) == "" {
		label = "clear"
	}
	fmt.Fprintf(f, "## %s [%s] size=%d\n\n%s\n\n", time.Now().Format(time.RFC3339), label, len(summary), summary)
}

func (r *RoutingStore) Compress(context.Context) error { return nil }

// Clear compacts the stored history the way Hybrid expects: the old messages are
// dropped and the summary is persisted separately by SaveSummary. It must not
// touch Summary — SaveSummary runs right after Clear and would otherwise race
// with (and lose to) this reset, leaving the session with neither messages nor
// summary.
func (r *RoutingStore) Clear(ctx context.Context) error {
	return r.update(ctx, "session_clear", func(d *SessionData) {
		d.Messages = []Msg{}
	})
}

func (r *RoutingStore) GetStats() chatstore.Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

func (r *RoutingStore) StoredMessageCount(ctx context.Context) (int, error) {
	start := time.Now()
	id, ok := SessionFor(ctx)
	if !ok {
		r.observe("session_stored_count", start, 0, nil)
		return 0, nil
	}
	entry, err := cacheEntryFor(r.root, id)
	if err != nil {
		r.observe("session_stored_count", start, 0, err)
		return 0, err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		r.observe("session_stored_count", start, 0, nil)
		return 0, nil
	}
	n := len(entry.data.Messages)
	r.observe("session_stored_count", start, n, nil)
	return n, nil
}
