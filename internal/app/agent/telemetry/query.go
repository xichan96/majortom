package telemetry

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
)

// maxTurnSpans is the per-turn span cap; a variable so tests can lower it.
var maxTurnSpans = MaxTurnSpans

// Query limits (docs/internals/inspector.md §4.1).
const (
	// DefaultTurnLimit is the number of complete turns returned when the caller
	// does not ask for a specific count.
	DefaultTurnLimit = 10
	// MaxTurnLimit caps the requested turn count.
	MaxTurnLimit = 100
	// MaxTurnSpans caps the spans kept for one turn.
	MaxTurnSpans = 2000
	// scanChunkBytes is the reverse-scan read size.
	scanChunkBytes = 256 << 10
	// maxScanBytes caps how much of the trace file one query may read.
	maxScanBytes = 32 << 20
)

// TurnTrace is one turn's trace, self-contained: the metadata, the summary and
// the spans needed to render it without consulting the raw file again.
type TurnTrace struct {
	TurnID       string       `json:"turn_id"`
	Turn         int64        `json:"turn"`
	StartedAtUS  int64        `json:"started_at_us"`
	EndedAtUS    int64        `json:"ended_at_us"`
	Status       string       `json:"status"`
	Complete     bool         `json:"complete"`
	Ongoing      bool         `json:"ongoing"`
	Legacy       bool         `json:"legacy,omitempty"`
	Truncated    bool         `json:"truncated,omitempty"`
	DroppedSpans int          `json:"dropped_spans,omitempty"`
	Summary      *TurnSummary `json:"summary,omitempty"`
	Spans        []Event      `json:"spans"`
}

// SessionTrace is the trace view of one session: the newest turns first, with
// the trailing incomplete turn included.
type SessionTrace struct {
	SessionID      string      `json:"session_id"`
	CaptureEnabled bool        `json:"capture_enabled"`
	Available      bool        `json:"available"`
	ScanTruncated  bool        `json:"scan_truncated,omitempty"`
	Turns          []TurnTrace `json:"turns"`
}

// LoadSessionTraces reads the trace file of one session. It reverse-scans the
// file in chunks, stopping at the (limit+1)-th turn summary of the session so
// the oldest selected turn keeps the spans written before its summary. The
// result is cached by (path, mtime, size, session, limit).
func LoadSessionTraces(path, sessionID string, limit int) (SessionTrace, error) {
	out := SessionTrace{SessionID: sessionID, Turns: []TurnTrace{}}
	if limit <= 0 {
		limit = DefaultTurnLimit
	}
	if limit > MaxTurnLimit {
		limit = MaxTurnLimit
	}
	path = strings.TrimSpace(path)
	sessionID = strings.TrimSpace(sessionID)
	if path == "" || sessionID == "" {
		return out, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	key := traceCacheKey{path: path, mtimeUS: info.ModTime().UnixMicro(), size: info.Size(), sessionID: sessionID, limit: limit}
	if cached, ok := traceCacheGet(key); ok {
		return cached, nil
	}
	events, truncated, err := reverseScanSession(path, sessionID, limit)
	if err != nil {
		return out, err
	}
	out = buildSessionTrace(sessionID, events, limit)
	out.ScanTruncated = truncated
	out.Available = true
	traceCachePut(key, out)
	return out, nil
}

// reverseScanSession reads the file backwards in chunks and returns the events
// of one session belonging to its newest turns. It stops once the (limit+1)-th
// turn summary of that session is seen: everything collected before that point
// belongs to the newest limit complete turns plus the trailing incomplete one.
// Other sessions' events are ignored and never move the boundary.
func reverseScanSession(path, sessionID string, limit int) ([]Event, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	size := info.Size()
	if size == 0 {
		return nil, false, nil
	}
	var (
		chunks    [][]byte // raw chunks, newest first
		offset    = size
		scanned   int64
		truncated bool
	)
	for offset > 0 {
		n := int64(scanChunkBytes)
		if n > offset {
			n = offset
		}
		if scanned+n > maxScanBytes {
			n = maxScanBytes - scanned
			truncated = true
		}
		if n <= 0 {
			truncated = true
			break
		}
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, offset-n); err != nil && err != io.EOF {
			return nil, false, err
		}
		chunks = append(chunks, buf)
		offset -= n
		scanned += n
		if truncated {
			break
		}
	}
	// Reassemble oldest-first so lines parse in file order, then walk backwards
	// from the end so the boundary is decided on the newest summaries.
	raw := joinChunksOldestFirst(chunks)
	lines := splitLines(raw)
	var events []Event
	summaries := 0
	for i := len(lines) - 1; i >= 0; i-- {
		ev, ok := parseEventLine(lines[i])
		if !ok || ev.Session != sessionID {
			continue
		}
		events = append(events, ev)
		if ev.Kind == KindTurn && ev.Summary != nil {
			summaries++
			if summaries > limit {
				break
			}
		}
	}
	// events were collected newest-first; restore file order.
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, truncated, nil
}

func joinChunksOldestFirst(chunks [][]byte) []byte {
	if len(chunks) == 1 {
		return chunks[0]
	}
	total := 0
	for _, c := range chunks {
		total += len(c)
	}
	out := make([]byte, 0, total)
	for i := len(chunks) - 1; i >= 0; i-- {
		out = append(out, chunks[i]...)
	}
	return out
}

func splitLines(raw []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' {
			lines = append(lines, raw[start:i])
			start = i + 1
		}
	}
	if start < len(raw) {
		lines = append(lines, raw[start:])
	}
	return lines
}

func parseEventLine(line []byte) (Event, bool) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return Event{}, false
	}
	var ev Event
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		// A malformed trailing line (a torn write) must not fail the query.
		return Event{}, false
	}
	return ev, true
}

// buildSessionTrace groups the session's events into turns. v1 spans are
// normalized in memory and flagged legacy; the file itself is never rewritten.
func buildSessionTrace(sessionID string, events []Event, limit int) SessionTrace {
	out := SessionTrace{SessionID: sessionID, Turns: []TurnTrace{}}
	legacy := isLegacySession(events)
	groups := map[string]*turnGroup{}
	var order []string
	// legacyBoundary tracks the newest turn summary seen so far while walking
	// the file in order: events without a turn_id are attributed to it.
	legacyBoundary := ""
	for i := range events {
		ev := events[i]
		if ev.Session != sessionID {
			continue
		}
		if ev.Kind == KindTurn && ev.Summary != nil {
			key := ev.TurnID
			if key == "" {
				legacyBoundary = legacyKey(sessionID, ev.Turn, ev.TSUS)
				key = legacyBoundary
			}
			g := groups[key]
			if g == nil {
				g = &turnGroup{key: key}
				groups[key] = g
				order = append(order, key)
			}
			g.summary = ev.Summary
			g.turnEvent = &ev
			continue
		}
		key := ev.TurnID
		if key == "" {
			if legacyBoundary != "" {
				key = legacyBoundary
			} else {
				// No summary seen yet (file head without a turn event): the
				// group is derived from the display turn number.
				key = legacyKey(sessionID, ev.Turn, 0)
			}
		}
		g := groups[key]
		if g == nil {
			g = &turnGroup{key: key}
			groups[key] = g
			order = append(order, key)
		}
		ev = normalizeLegacyEvent(ev, legacy)
		g.spans = append(g.spans, ev)
	}
	// A legacy file writes the turn summary last, so the spans of a turn are
	// collected before its boundary is known. Re-key a summary-less group onto
	// the summary group of the same display turn when there is exactly one.
	mergeLegacyGroups(groups, &order)
	turns := make([]TurnTrace, 0, len(order))
	for _, key := range order {
		g := groups[key]
		tt := g.toTurnTrace(legacy)
		turns = append(turns, tt)
	}
	// Newest first: the file order is oldest-first, so reverse by start time.
	sort.SliceStable(turns, func(i, j int) bool {
		if turns[i].StartedAtUS != turns[j].StartedAtUS {
			return turns[i].StartedAtUS > turns[j].StartedAtUS
		}
		return turns[i].Turn > turns[j].Turn
	})
	complete := 0
	kept := make([]TurnTrace, 0, len(turns))
	for _, tt := range turns {
		if tt.Complete {
			if complete >= limit {
				continue
			}
			complete++
		}
		kept = append(kept, tt)
	}
	out.Turns = kept
	return out
}

// mergeLegacyGroups folds a summary-less legacy group into the group of the
// turn summary that follows it in the file (same display turn number).
func mergeLegacyGroups(groups map[string]*turnGroup, order *[]string) {
	// Index the complete legacy groups by display turn.
	byTurn := map[int64][]string{}
	for _, key := range *order {
		g := groups[key]
		if g.summary != nil && g.summary.Turn != 0 {
			byTurn[g.summary.Turn] = append(byTurn[g.summary.Turn], key)
		}
	}
	kept := (*order)[:0]
	for _, key := range *order {
		g := groups[key]
		if g.summary != nil || len(g.spans) == 0 {
			kept = append(kept, key)
			continue
		}
		turn := g.spans[0].Turn
		candidates := byTurn[turn]
		if len(candidates) != 1 {
			kept = append(kept, key)
			continue
		}
		target := groups[candidates[0]]
		target.spans = append(g.spans, target.spans...)
		delete(groups, key)
	}
	*order = kept
}

func legacyKey(sessionID string, turn, tsUS int64) string {
	return fmt.Sprintf("legacy:%s:%d:%d", sessionID, turn, tsUS)
}

// isLegacySession reports whether any event of the session predates schema 2.
func isLegacySession(events []Event) bool {
	for i := range events {
		if events[i].Schema == 0 {
			return true
		}
	}
	return false
}

// normalizeLegacyEvent rewrites a v1 span's timestamps into the v2 semantics
// (ts_us = span start). The file is untouched; only the in-memory copy changes.
func normalizeLegacyEvent(ev Event, legacy bool) Event {
	if !legacy || ev.Schema >= SchemaVersion {
		return ev
	}
	switch ev.Kind {
	case KindToolExec:
		// v1 wrote execStart - pre; add pre back to get the real exec start.
		ev.TSUS += ev.PreUS
	case KindApproval, KindPolicy, KindMCP, KindStorage:
		// v1 wrote the end (write) time; move back to the start.
		ev.TSUS -= ev.DurUS
	}
	return ev
}

// turnGroup accumulates one turn while the events are grouped.
type turnGroup struct {
	key       string
	summary   *TurnSummary
	turnEvent *Event
	spans     []Event
}

func (g *turnGroup) toTurnTrace(legacy bool) TurnTrace {
	tt := TurnTrace{TurnID: g.key, Legacy: legacy, Spans: []Event{}}
	if g.summary != nil {
		tt.Turn = g.summary.Turn
		tt.Status = g.summary.Status
		tt.Summary = g.summary
		tt.Complete = true
	}
	if g.turnEvent != nil {
		tt.StartedAtUS = g.turnEvent.TSUS
		tt.EndedAtUS = g.turnEvent.TSUS + g.turnEvent.DurUS
	}
	spans := append([]Event(nil), g.spans...)
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].TSUS < spans[j].TSUS })
	if !tt.Complete {
		tt.Status = "unknown"
		if len(spans) > 0 {
			tt.StartedAtUS = spans[0].TSUS
			tt.EndedAtUS = spans[0].TSUS + spans[0].DurUS
			for _, sp := range spans[1:] {
				if end := sp.TSUS + sp.DurUS; end > tt.EndedAtUS {
					tt.EndedAtUS = end
				}
			}
		}
	}
	kept, dropped := truncateSpans(spans, maxTurnSpans)
	if dropped > 0 {
		tt.Truncated = true
		tt.DroppedSpans = dropped
	}
	tt.Spans = kept
	return tt
}

// spanPriority orders span kinds by how important they are to keep when a turn
// exceeds the span cap (higher = keep first).
func spanPriority(kind string) int {
	switch kind {
	case KindLLM:
		return 6
	case KindTool, KindToolExec:
		return 5
	case KindApproval:
		return 4
	case KindMCP:
		return 3
	case KindPolicy:
		return 2
	case KindStorage:
		return 1
	default:
		return 0
	}
}

// truncateSpans keeps at most limit spans, dropping whole tool groups (a tool
// span and its matching tool_exec always travel together) and preferring the
// newest groups. It returns the kept spans in their original order plus the
// number of dropped spans.
func truncateSpans(spans []Event, limit int) ([]Event, int) {
	if limit <= 0 || len(spans) <= limit {
		return spans, 0
	}
	groups := groupSpans(spans)
	// Sort groups by priority (high first), then by recency (newest first), so
	// the drop loop removes the least valuable groups first.
	idx := make([]int, len(groups))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ga, gb := groups[idx[a]], groups[idx[b]]
		if pa, pb := ga.priority, gb.priority; pa != pb {
			return pa > pb
		}
		return ga.startUS > gb.startUS
	})
	total := len(spans)
	kept := map[int]bool{}
	for _, gi := range idx {
		g := groups[gi]
		if total <= limit {
			break
		}
		for _, si := range g.indexes {
			kept[si] = false
			total--
		}
		g.dropped = true
	}
	out := make([]Event, 0, total)
	for i, sp := range spans {
		if drop, ok := kept[i]; ok && !drop {
			continue
		}
		out = append(out, sp)
	}
	return out, len(spans) - len(out)
}

// spanGroup is one keep/drop unit: a tool span plus its matching tool_exec, or
// a single span of any other kind.
type spanGroup struct {
	indexes  []int
	priority int
	startUS  int64
	dropped  bool
}

func groupSpans(spans []Event) []spanGroup {
	var groups []spanGroup
	toolIdx := map[string]int{}
	for i, sp := range spans {
		if sp.Kind == KindTool {
			key := sp.CallID + "|" + sp.Name
			if gi, ok := toolIdx[key]; ok {
				groups[gi].indexes = append(groups[gi].indexes, i)
				continue
			}
			toolIdx[key] = len(groups)
			groups = append(groups, spanGroup{indexes: []int{i}, priority: spanPriority(sp.Kind), startUS: sp.TSUS})
			continue
		}
		if sp.Kind == KindToolExec {
			key := sp.CallID + "|" + sp.Name
			if gi, ok := toolIdx[key]; ok {
				groups[gi].indexes = append(groups[gi].indexes, i)
				continue
			}
			// A tool_exec without a tool span is still its own group.
			groups = append(groups, spanGroup{indexes: []int{i}, priority: spanPriority(sp.Kind), startUS: sp.TSUS})
			continue
		}
		groups = append(groups, spanGroup{indexes: []int{i}, priority: spanPriority(sp.Kind), startUS: sp.TSUS})
	}
	return groups
}

// ---------- query cache ----------

type traceCacheKey struct {
	path      string
	mtimeUS   int64
	size      int64
	sessionID string
	limit     int
}

type traceCacheEntry struct {
	key   traceCacheKey
	value SessionTrace
}

var traceCache = struct {
	mu      sync.Mutex
	entries []traceCacheEntry
}{}

const traceCacheMax = 16

func traceCacheGet(key traceCacheKey) (SessionTrace, bool) {
	traceCache.mu.Lock()
	defer traceCache.mu.Unlock()
	for i, e := range traceCache.entries {
		if e.key == key {
			// Refresh recency (LRU): move to the front.
			if i > 0 {
				traceCache.entries = append([]traceCacheEntry{e}, append(traceCache.entries[:i:i], traceCache.entries[i+1:]...)...)
			}
			return e.value, true
		}
	}
	return SessionTrace{}, false
}

func traceCachePut(key traceCacheKey, value SessionTrace) {
	traceCache.mu.Lock()
	defer traceCache.mu.Unlock()
	for i, e := range traceCache.entries {
		if e.key == key {
			traceCache.entries = append(traceCache.entries[:i], traceCache.entries[i+1:]...)
			break
		}
	}
	traceCache.entries = append([]traceCacheEntry{{key: key, value: value}}, traceCache.entries...)
	if len(traceCache.entries) > traceCacheMax {
		traceCache.entries = traceCache.entries[:traceCacheMax]
	}
}

// ResetTraceCache clears the query cache (tests).
func ResetTraceCache() {
	traceCache.mu.Lock()
	traceCache.entries = nil
	traceCache.mu.Unlock()
}
