package core

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// toolDedupState caches same-turn read-only tool observations so a model that
// re-issues an identical Read or a redundant contained Glob gets a short hint
// instead of a repeated result. Any successful mutating tool clears the state.
type toolDedupState struct {
	workspace string
	sessionID string

	mu           sync.Mutex
	readSeen     map[string]bool
	readInFlight map[string]bool
	globs        []globRecord

	// bashSeen records the exact command text of Bash calls that already ran
	// this turn together with the hash of their result, so a model that
	// re-issues the identical command gets a short hint instead of looping.
	// cortex's own loop detector is disabled in factory.go (its Bash key
	// collapses every "cd <dir> && ..." into one bucket), so this is the
	// remaining guard for a repeating Bash call.
	bashSeen map[string]string

	// globMu serializes Glob check/execute/record so two Glob calls emitted in
	// the same parallel batch still deduplicate deterministically.
	globMu sync.Mutex
}

type globRecord struct {
	pattern string
	base    string
	files   map[string]bool
}

func newToolDedupState(workspace, sessionID string) *toolDedupState {
	return &toolDedupState{
		workspace:    workspace,
		sessionID:    sessionID,
		readSeen:     map[string]bool{},
		readInFlight: map[string]bool{},
		bashSeen:     map[string]string{},
	}
}

// matchesSession reports whether the dedup state belongs to the tool call's
// session. Subagent sessions have their own conversation context and must not
// receive "content is above" hints cached from the parent session.
func (d *toolDedupState) matchesSession(sessionID string) bool {
	if d == nil {
		return false
	}
	return sessionID == "" || d.sessionID == "" || d.sessionID == sessionID
}

func (d *toolDedupState) insideWorkspace(abs string) bool {
	if d == nil || strings.TrimSpace(d.workspace) == "" {
		return false
	}
	ws := filepath.Clean(d.workspace)
	if a, err := filepath.Abs(ws); err == nil {
		ws = a
	}
	rel, err := filepath.Rel(ws, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func toolResultIsError(out any) bool {
	if m, ok := out.(map[string]interface{}); ok {
		if v, ok := m["ok"].(bool); ok && !v {
			return true
		}
		// Bash reports failure as a non-zero exit_code with a nil error.
		if v, ok := m["exit_code"]; ok {
			switch code := v.(type) {
			case int:
				if code != 0 {
					return true
				}
			case int64:
				if code != 0 {
					return true
				}
			case float64:
				if code != 0 {
					return true
				}
			}
		}
	}
	return false
}

func (d *toolDedupState) normPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "."
	}
	if !filepath.IsAbs(p) && strings.TrimSpace(d.workspace) != "" {
		p = filepath.Join(d.workspace, p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

func (d *toolDedupState) readKey(args map[string]any) (key, display, norm string, ok bool) {
	path, _ := args["file_path"].(string)
	if strings.TrimSpace(path) == "" {
		path, _ = args["path"].(string)
	}
	if strings.TrimSpace(path) == "" {
		return "", "", "", false
	}
	display = path
	norm = d.normPath(path)
	offset, _ := args["offset"]
	limit, _ := args["limit"]
	return fmt.Sprintf("%s|%v|%v", norm, offset, limit), display, norm, true
}

// before reports a hit and returns the short hint to show the model.
func (d *toolDedupState) before(name string, args map[string]any) (hint string, hit bool) {
	switch name {
	case "Read":
		return d.beforeRead(args)
	case "Glob":
		return d.beforeGlob(args)
	case "Bash":
		return d.beforeBash(args)
	default:
		return "", false
	}
}

// after records a successful execution and returns the (possibly merged) result.
// Any non-read-only tool conservatively invalidates the cache even when it
// returns an error, because partially executed commands (e.g. Bash) may still
// have modified workspace files. Recoverable tool errors are wrapped by the
// cortex nonFatalTool into {"ok":false}, so callers must also inspect out.
func (d *toolDedupState) after(name string, args map[string]any, out any, err error) any {
	switch name {
	case "Read":
		d.afterRead(args, out, err)
	case "Glob":
		return d.afterGlob(args, out, err)
	case "Grep":
		// Read-only, does not invalidate cached file contents.
	case "Bash":
		// A shell command may have changed any file, so cached reads/globs are
		// dropped. The command itself is recorded afterwards so a repeat is
		// still caught even though the cache was just cleared.
		d.invalidate()
		d.afterBash(args, out, err)
	default:
		d.invalidate()
	}
	return out
}

func (d *toolDedupState) beforeRead(args map[string]any) (string, bool) {
	key, display, norm, ok := d.readKey(args)
	if !ok || !d.insideWorkspace(norm) {
		// External paths must always go through the path-approval wrapper.
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.readSeen[key] {
		return fmt.Sprintf("File %s was already read this turn and has not changed; the content is above. Use it directly instead of reading again.", display), true
	}
	if d.readInFlight[key] {
		return fmt.Sprintf("File %s is already being read this turn; use the returned content directly.", display), true
	}
	d.readInFlight[key] = true
	return "", false
}

func (d *toolDedupState) afterRead(args map[string]any, out any, err error) {
	key, _, norm, ok := d.readKey(args)
	if !ok || !d.insideWorkspace(norm) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.readInFlight, key)
	if err == nil && !toolResultIsError(out) {
		d.readSeen[key] = true
	}
}

func (d *toolDedupState) globPatternSafe(pattern string) bool {
	if pattern == "" || filepath.IsAbs(pattern) || strings.HasPrefix(pattern, "~") {
		return false
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func (d *toolDedupState) beforeGlob(args map[string]any) (string, bool) {
	pattern, _ := args["pattern"].(string)
	pattern = normalizeGlobPattern(pattern)
	if !d.globPatternSafe(pattern) {
		return "", false
	}
	base, _ := args["path"].(string)
	baseNorm := d.normPath(base)
	if !d.insideWorkspace(baseNorm) {
		return "", false
	}
	cur := globRecord{pattern: pattern, base: baseNorm}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, prev := range d.globs {
		if globCovers(prev, cur) {
			return fmt.Sprintf("This file listing is already covered by an earlier Glob(pattern=%s) result this turn; use the existing listing instead of enumerating again.", prev.pattern), true
		}
	}
	return "", false
}

func globOutputLines(out any) []string {
	s, ok := out.(string)
	if !ok {
		return nil
	}
	var lines []string
	for _, ln := range strings.Split(s, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	return lines
}

func (d *toolDedupState) afterGlob(args map[string]any, out any, err error) any {
	if err != nil || toolResultIsError(out) {
		return out
	}
	pattern, _ := args["pattern"].(string)
	pattern = normalizeGlobPattern(pattern)
	if !d.globPatternSafe(pattern) {
		return out
	}
	base, _ := args["path"].(string)
	baseNorm := d.normPath(base)
	if !d.insideWorkspace(baseNorm) {
		return out
	}
	cur := globRecord{pattern: pattern, base: baseNorm, files: map[string]bool{}}
	for _, ln := range globOutputLines(out) {
		cur.files[ln] = true
	}
	d.mu.Lock()
	exclude := map[string]bool{}
	for _, prev := range d.globs {
		// A broader Glob issued after a narrower one is merged: lines already
		// listed by the narrower pattern are omitted from the second result.
		if prev.pattern != cur.pattern && globCovers(cur, prev) {
			for f := range prev.files {
				exclude[f] = true
			}
		}
	}
	curFull := cur.files
	// Store the full result so later narrow queries can consult it.
	d.globs = append(d.globs, cur)
	d.mu.Unlock()
	if len(exclude) == 0 {
		return out
	}
	kept := make([]string, 0, len(curFull))
	omitted := 0
	for _, ln := range globOutputLines(out) {
		if exclude[ln] {
			omitted++
			continue
		}
		kept = append(kept, ln)
	}
	if omitted == 0 {
		return out
	}
	note := fmt.Sprintf("(glob merged: %d files already listed in the previous turn were omitted)", omitted)
	if len(kept) == 0 {
		return note
	}
	return strings.Join(kept, "\n") + "\n" + note
}

func (d *toolDedupState) bashCommand(args map[string]any) string {
	cmd, _ := args["command"].(string)
	return strings.TrimSpace(cmd)
}

// beforeBash stops a model from re-running the exact same shell command that
// already produced a result this turn. Only the full command text is used as
// the key (never a prefix), so distinct commands that merely start with the
// same two words are never conflated.
func (d *toolDedupState) beforeBash(args map[string]any) (string, bool) {
	cmd := d.bashCommand(args)
	if cmd == "" {
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, seen := d.bashSeen[cmd]; seen {
		return fmt.Sprintf("This exact command already ran this turn and its output is above:\n$ %s\nUse the existing output instead of re-running it. If it did not give you what you need, change the command or explain what is still missing.", cmd), true
	}
	return "", false
}

// afterBash records the command so a repeat is caught. Commands that failed are
// not recorded: a transient error may legitimately be retried.
func (d *toolDedupState) afterBash(args map[string]any, out any, err error) {
	if err != nil || toolResultIsError(out) {
		return
	}
	cmd := d.bashCommand(args)
	if cmd == "" {
		return
	}
	d.mu.Lock()
	d.bashSeen[cmd] = "seen"
	d.mu.Unlock()
}

func (d *toolDedupState) invalidate() {
	d.mu.Lock()
	d.readSeen = map[string]bool{}
	d.readInFlight = map[string]bool{}
	d.globs = nil
	d.bashSeen = map[string]string{}
	d.mu.Unlock()
}

func normalizeGlobPattern(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "./")
	return p
}

func isMatchAllGlob(p string) bool {
	switch p {
	case "*", "**", "**/*", "**/**":
		return true
	}
	return false
}

func globBaseContains(prev, next string) bool {
	if prev == next {
		return true
	}
	rel, err := filepath.Rel(prev, next)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func globCovers(prev, cur globRecord) bool {
	if !globBaseContains(prev.base, cur.base) {
		return false
	}
	pp, cp := prev.pattern, cur.pattern
	if pp == "" || isMatchAllGlob(pp) || pp == cp {
		return true
	}
	// "**/*.go" covers "**/*_test.go" and other *suffix*.go patterns.
	if strings.HasPrefix(pp, "**/*") && strings.HasPrefix(cp, "**/*") {
		psuf := strings.TrimPrefix(pp, "**/*")
		csuf := strings.TrimPrefix(cp, "**/*")
		if psuf != "" && !strings.ContainsAny(csuf, "/") && strings.HasSuffix(csuf, psuf) {
			return true
		}
	}
	// "dir/**/*" covers any recursive pattern under "dir/".
	if idx := strings.Index(pp, "**/"); idx >= 0 && strings.HasSuffix(pp, "*") {
		prefix := pp[:idx]
		if prefix != "" && strings.HasPrefix(cp, prefix) {
			return true
		}
	}
	return false
}
