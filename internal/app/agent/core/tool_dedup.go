package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agentutils "github.com/xichan96/cortex/agent/utils"

	"github.com/xichan96/majortom/internal/app/agent/policy"
)

const (
	// loopDetectPeriod caps the cycle length we look for; a 2-call A/B
	// alternating loop is the most common pattern.
	loopDetectPeriod = 4
	// loopDetectRepeats is how many full identical cycles in a row trip the
	// guard. Combined with the smallest period it stops an A/B loop after 6
	// tool calls instead of running until the quota is gone.
	loopDetectRepeats = 3
	// loopHistorySize bounds the per-turn signature ring kept for detection.
	loopHistorySize = 64
	// hintWarnAt / hintStopAt bound calls that are repeatedly intercepted by a
	// guard/dedup hint instead of executing: the model gets a warning first,
	// then the turn stops if it keeps issuing the same blocked call.
	hintWarnAt = 3
	hintStopAt = 5
	// classifierErrorLimit stops the turn when the permission classifier is
	// unavailable repeatedly, so a broken gateway does not burn the quota.
	classifierErrorLimit = 3
	classifierWindowMin  = 50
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

	// loopMu guards recent, the exact tool-call signatures of this turn used
	// to detect repeated cycles (A-B-A-B, A-A-A, ...). Unlike bashSeen it is
	// never invalidated by a mutation: the observed runaway loop alternated
	// "add debug log" and "remove debug log", so every command changed files
	// and exact-repeat dedup alone never saw the same call twice in a row.
	loopMu      sync.Mutex
	recent      []string
	loopWarned  bool
	loopRepeats int
	loopPeriod  int
	// loopHardStop restores the old behavior where a period-1 exact repeat is
	// also handled by the cycle guard instead of the advisory reminder.
	loopHardStop bool
	hintSig      string
	hintStreak   int
	hintWarned   bool
	stopReason   string
	stopOutcome  TurnOutcome

	// Permission classifier circuit breaker state (per turn). The classifier
	// is consulted only in auto mode / the auto profile; too many denials or
	// repeated failures stop the turn instead of letting the model keep
	// trying variants forever.
	classifierMu      sync.Mutex
	classifierStreak  int
	classifierRecent  []bool
	classifierErrors  int
	classifierTripped bool

	// progress is the semantic progress monitor (cortex agent/utils): it keeps
	// a small window of recent tool calls/results for the periodic LLM check.
	progress *agentutils.ProgressMonitor

	// pollMu guards jobPolls, the per-shell streak of unchanged job_output
	// results used by the polling guard.
	pollMu   sync.Mutex
	jobPolls map[string]jobPollState

	// repeat is the advisory repeat-reminder chain: consecutive identical tool
	// calls are counted and a reminder is appended to the model context at the
	// configured thresholds. It never blocks a call.
	repeat *repeatChain
}

// toolCallSignature returns the exact identity of a tool call for cycle
// detection. Bash uses the full command text (never a prefix); other tools use
// their canonical JSON arguments.
func toolCallSignature(name string, args map[string]any) string {
	if name == "" {
		return ""
	}
	if name == "Bash" {
		if cmd, _ := args["command"].(string); strings.TrimSpace(cmd) != "" {
			return "Bash:" + strings.TrimSpace(cmd)
		}
	}
	if len(args) == 0 {
		return name
	}
	b, err := json.Marshal(args)
	if err != nil {
		return fmt.Sprintf("%s:%v", name, args)
	}
	return name + ":" + string(b)
}

// checkLoop records the current call and inspects the tail of the turn's call
// sequence for a short exact cycle repeated loopDetectRepeats times in a row.
//
// A first detection returns a warning and lets the model correct course (the
// same warn-then-stop policy as the progress judge): stopping a turn on the
// first repeated polling/retry sequence is a false positive. Only a cycle that
// persists after the warning returns an error, which the caller turns into a
// fatal tool error so the engine unwinds the iteration instead of feeding the
// same dead end back to the model.
func (d *toolDedupState) checkLoop(name string, args map[string]any) (warn string, err error) {
	if d == nil {
		return "", nil
	}
	sig := toolCallSignature(name, args)
	if sig == "" {
		return "", nil
	}
	d.loopMu.Lock()
	defer d.loopMu.Unlock()
	// An executed call breaks any streak of hint-blocked calls.
	d.hintSig, d.hintStreak, d.hintWarned = "", 0, false
	d.recent = append(d.recent, sig)
	if len(d.recent) > loopHistorySize {
		d.recent = append([]string(nil), d.recent[len(d.recent)-loopHistorySize:]...)
	}
	repeats := d.loopRepeats
	if repeats <= 0 {
		repeats = loopDetectRepeats
	}
	periodMax := d.loopPeriod
	if periodMax <= 0 {
		periodMax = loopDetectPeriod
	}
	n := len(d.recent)
	// Period 1 (the exact same call repeated) is owned by the advisory repeat
	// reminder chain (thresholds 3/5/8, reminder only). Keeping it here would
	// stop the turn on the 4th identical call and defeat the reminder.
	minPeriod := 2
	if d.loopHardStop {
		minPeriod = 1
	}
	for period := minPeriod; period <= periodMax; period++ {
		if n < period*repeats {
			continue
		}
		// Compare the last (repeats-1)*period entries with the entry one period
		// before each of them, so every one of the repeats cycles is verified
		// (not just the final cycle against the previous one).
		repeated := true
		for i := n - period*repeats + period; i < n; i++ {
			if d.recent[i] != d.recent[i-period] {
				repeated = false
				break
			}
		}
		if !repeated {
			continue
		}
		if !d.loopWarned {
			d.loopWarned = true
			return fmt.Sprintf("repeated tool-call cycle detected (%d-call sequence repeated %d times in a row); do not repeat it again. If you are waiting on an external job/CI, use Bash run_in_background=true with job_output or a bounded until-loop; otherwise change the approach or stop and explain what is blocking you.", period, repeats), nil
		}
		msg := fmt.Sprintf("repeated tool-call cycle detected (%d-call sequence repeated %d times in a row) after a warning; stopping the turn to avoid an infinite loop. Change the approach or split the task and retry", period, repeats)
		if d.stopReason == "" {
			d.stopReason = msg
			d.stopOutcome = TurnOutcomeLoopGuard
		}
		return "", fmt.Errorf("%s", msg)
	}
	// The tail is no longer a cycle: re-arm the warning for a future one.
	d.loopWarned = false
	return "", nil
}

// setLoopGuardLimits configures the per-turn cycle thresholds.
func (d *toolDedupState) setLoopGuardLimits(repeats, period int) {
	if d == nil {
		return
	}
	if repeats <= 0 {
		repeats = loopDetectRepeats
	}
	if period <= 0 {
		period = loopDetectPeriod
	}
	d.loopMu.Lock()
	d.loopRepeats = repeats
	d.loopPeriod = period
	d.loopMu.Unlock()
}

// setLoopGuardHardStop restores the pre-reminder behavior where an exact
// (period-1) repeat is also stopped by the cycle guard.
func (d *toolDedupState) setLoopGuardHardStop(hard bool) {
	if d == nil {
		return
	}
	d.loopMu.Lock()
	d.loopHardStop = hard
	d.loopMu.Unlock()
}

// recordHintCall tracks a call that was blocked by a guard/dedup hint instead
// of executing. The first repeats get the hint; the third identical blocked
// call warns the model; the fifth stops the turn.
func (d *toolDedupState) recordHintCall(name string, args map[string]any) (warn string, err error) {
	if d == nil {
		return "", nil
	}
	sig := toolCallSignature(name, args)
	if sig == "" {
		return "", nil
	}
	d.loopMu.Lock()
	defer d.loopMu.Unlock()
	if sig == d.hintSig {
		d.hintStreak++
	} else {
		d.hintSig = sig
		d.hintStreak = 1
		d.hintWarned = false
	}
	if d.hintStreak >= hintStopAt {
		msg := fmt.Sprintf("the same tool call was blocked by a guard/dedup hint %d times in a row (%s); stopping the turn to avoid an infinite loop. Change the approach or split the task and retry", d.hintStreak, clipRunes(sig, 160))
		if d.stopReason == "" {
			d.stopReason = msg
			d.stopOutcome = TurnOutcomeLoopGuard
		}
		return "", fmt.Errorf("%s", msg)
	}
	if d.hintStreak >= hintWarnAt && !d.hintWarned {
		d.hintWarned = true
		return fmt.Sprintf("the same tool call has been blocked %d times in a row (%s). Do not issue it again; change the approach or stop and explain what is blocking you.", d.hintStreak, clipRunes(sig, 160)), nil
	}
	return "", nil
}

// recordClassifierOutcome updates the per-turn permission-classifier circuit
// breaker. It returns a non-empty stop message when the turn must be aborted
// (too many denials or repeated classifier failures).
func (d *toolDedupState) recordClassifierOutcome(verdict string, failed bool, streakLimit, windowLimit int) (stopMsg string) {
	if d == nil {
		return ""
	}
	if streakLimit <= 0 {
		streakLimit = 3
	}
	if windowLimit <= 0 {
		windowLimit = 10
	}
	windowSize := classifierWindowMin
	if windowLimit*5 > windowSize {
		windowSize = windowLimit * 5
	}
	d.classifierMu.Lock()
	defer d.classifierMu.Unlock()
	if failed {
		d.classifierErrors++
		if d.classifierErrors >= classifierErrorLimit && !d.classifierTripped {
			d.classifierTripped = true
			msg := fmt.Sprintf("permission classifier unavailable %d times in a row; stopping the turn for safety", d.classifierErrors)
			d.setTurnStopOutcome(TurnOutcomeClassifier, msg)
			return msg
		}
		return ""
	}
	d.classifierErrors = 0
	if strings.EqualFold(strings.TrimSpace(verdict), policy.ClassifyDeny) {
		d.classifierStreak++
		d.classifierRecent = append(d.classifierRecent, true)
	} else {
		d.classifierStreak = 0
		d.classifierRecent = append(d.classifierRecent, false)
	}
	if len(d.classifierRecent) > windowSize {
		d.classifierRecent = append([]bool(nil), d.classifierRecent[len(d.classifierRecent)-windowSize:]...)
	}
	recentDenials := 0
	for _, denied := range d.classifierRecent {
		if denied {
			recentDenials++
		}
	}
	if !d.classifierTripped && (d.classifierStreak >= streakLimit || recentDenials >= windowLimit) {
		d.classifierTripped = true
		msg := fmt.Sprintf("permission classifier denied too many actions this turn (%d consecutive, %d in the last %d reviews); stopping the turn for user confirmation", d.classifierStreak, recentDenials, len(d.classifierRecent))
		d.setTurnStopOutcome(TurnOutcomeClassifier, msg)
		return msg
	}
	return ""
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
		loopRepeats:  loopDetectRepeats,
		loopPeriod:   loopDetectPeriod,
		readSeen:     map[string]bool{},
		readInFlight: map[string]bool{},
		bashSeen:     map[string]string{},
		progress:     agentutils.NewProgressMonitor(time.Now()),
		jobPolls:     map[string]jobPollState{},
		repeat:       newRepeatChain(),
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
	d.recordJudgeResult(name, args, out, err)
	switch name {
	case "Read":
		d.afterRead(args, out, err)
	case "Glob":
		return d.afterGlob(args, out, err)
	case "Grep", "job_output":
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
		if isPollingCommand(cmd) {
			return fmt.Sprintf("This polling/wait command already ran this turn and its output is above:\n$ %s\nIf you are waiting for a state change, use Bash run_in_background=true with job_output, or a bounded `until ...; do sleep 2; done`; do not repeat the same wait.", cmd), true
		}
		return fmt.Sprintf("This exact command already ran this turn and its output is above:\n$ %s\nUse the existing output instead of re-running it. If it did not give you what you need, change the command or explain what is still missing.", cmd), true
	}
	return "", false
}

// isPollingCommand reports whether a Bash command is a wait/status poll whose
// output may legitimately change between runs.
func isPollingCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, marker := range []string{"sleep ", "job_output", "gh run view", "gh run watch", "gh pr checks"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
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

// setTurnGoal records the user request the progress monitor compares recent
// tool calls against.
func (d *toolDedupState) setTurnGoal(goal string) {
	if d == nil || d.progress == nil {
		return
	}
	d.progress.SetGoal(goal)
}

// recordJudgeResult appends one tool call/result pair to the small recent
// window inspected by the progress monitor. It never triggers anything itself.
func (d *toolDedupState) recordJudgeResult(name string, args map[string]any, out any, err error) {
	if d == nil || d.progress == nil {
		return
	}
	resultText := ""
	if out != nil {
		resultText = formatToolOutput(out)
	}
	if strings.TrimSpace(resultText) == "" && err != nil {
		resultText = err.Error()
	}
	d.progress.Record(name, args, resultText, err != nil || toolResultIsError(out))
}

// beginJudge claims the next judge evaluation if enough tool calls have
// happened since the previous one. The snapshot is a copy, so the judge call
// runs without holding any lock.
func (d *toolDedupState) beginJudge() (agentutils.ProgressJudgeSnapshot, bool) {
	if d == nil || d.progress == nil {
		return agentutils.ProgressJudgeSnapshot{}, false
	}
	return d.progress.Begin()
}

// abortJudge releases the in-flight slot after a failed judge call so a later
// check can run again.
func (d *toolDedupState) abortJudge() {
	if d == nil || d.progress == nil {
		return
	}
	d.progress.Abort()
}

// finishJudge applies a verdict. A first "stop" is downgraded to a warning so
// the main model gets one chance to correct course; a second stop ends the
// turn.
func (d *toolDedupState) finishJudge(verdict, reason string) (agentutils.ProgressAction, string) {
	if d == nil || d.progress == nil {
		return agentutils.ProgressActionNone, ""
	}
	action, msg := d.progress.Finish(verdict, reason)
	if action == agentutils.ProgressActionStop {
		d.setTurnStopOutcome(TurnOutcomeProgressJudge, msg)
	}
	return action, msg
}

// turnStopReason returns the reason that aborted this turn (cycle guard or
// progress judge), if any.
func (d *toolDedupState) turnStopReason() string {
	if d == nil {
		return ""
	}
	d.loopMu.Lock()
	defer d.loopMu.Unlock()
	return d.stopReason
}

func (d *toolDedupState) setTurnStopOutcome(outcome TurnOutcome, msg string) {
	if d == nil || strings.TrimSpace(msg) == "" {
		return
	}
	d.loopMu.Lock()
	if d.stopReason == "" {
		d.stopReason = msg
		d.stopOutcome = outcome
	}
	d.loopMu.Unlock()
}

// turnStopOutcome returns the structured outcome that aborted this turn, or
// "" when no guard stopped it.
func (d *toolDedupState) turnStopOutcome() TurnOutcome {
	if d == nil {
		return ""
	}
	d.loopMu.Lock()
	defer d.loopMu.Unlock()
	return d.stopOutcome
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
