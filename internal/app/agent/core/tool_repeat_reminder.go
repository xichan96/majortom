package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Default repeat-reminder thresholds: the 3rd consecutive identical call gets a
// short reminder, the 5th and 8th a stronger one. These are advisories only —
// the call still executes and its result is untouched.
var defaultRepeatReminderThresholds = []int{3, 5, 8}

// defaultRepeatReminderExclude lists tools that never take part in a repeat
// chain: they are transparent, so they neither count nor break the chain.
// `todo`/`update_plan` are cheap bookkeeping calls a model legitimately repeats.
var defaultRepeatReminderExclude = []string{"todo", "update_plan"}

// defaultRepeatReminderRestartAfter lists tools whose successful call resets
// the chain and does not count itself: waiting on a job or asking the user is
// a deliberate pause, not a loop.
var defaultRepeatReminderRestartAfter = []string{"job_output", "background_task", "question"}

// repeatReminderConfig is the per-turn repeat-reminder policy. It mirrors the
// config keys repeat_reminder_thresholds / _include / _exclude / _restart_after.
type repeatReminderConfig struct {
	thresholds   []int
	include      []string
	exclude      []string
	restartAfter []string
}

// repeatChain tracks the consecutive identical tool calls of one turn.
type repeatChain struct {
	mu         sync.Mutex
	key        string
	count      int
	notified   int // index of the last threshold already reported
	cfg        repeatReminderConfig
	configured bool
}

func newRepeatChain() *repeatChain {
	return &repeatChain{cfg: repeatReminderConfig{
		thresholds:   append([]int(nil), defaultRepeatReminderThresholds...),
		exclude:      append([]string(nil), defaultRepeatReminderExclude...),
		restartAfter: append([]string(nil), defaultRepeatReminderRestartAfter...),
	}}
}

// setRepeatReminderConfig installs the per-turn policy. Empty slices fall back
// to the built-in defaults so a partially configured config still behaves.
func (d *toolDedupState) setRepeatReminderConfig(cfg repeatReminderConfig) {
	if d == nil || d.repeat == nil {
		return
	}
	normalized := repeatReminderConfig{
		thresholds:   append([]int(nil), cfg.thresholds...),
		include:      append([]string(nil), cfg.include...),
		exclude:      append([]string(nil), cfg.exclude...),
		restartAfter: append([]string(nil), cfg.restartAfter...),
	}
	if len(normalized.thresholds) == 0 {
		normalized.thresholds = append([]int(nil), defaultRepeatReminderThresholds...)
	}
	if len(normalized.exclude) == 0 {
		normalized.exclude = append([]string(nil), defaultRepeatReminderExclude...)
	}
	if len(normalized.restartAfter) == 0 {
		normalized.restartAfter = append([]string(nil), defaultRepeatReminderRestartAfter...)
	}
	sort.Ints(normalized.thresholds)
	d.repeat.mu.Lock()
	d.repeat.cfg = normalized
	d.repeat.configured = true
	d.repeat.mu.Unlock()
}

func containsFold(list []string, name string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), name) {
			return true
		}
	}
	return false
}

// canonicalArgs renders tool arguments with recursively sorted map keys so two
// calls that differ only in key order share one repeat key.
func canonicalArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	b, err := json.Marshal(canonicalValue(args))
	if err != nil {
		return fmt.Sprintf("%v", args)
	}
	return string(b)
}

func canonicalValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = canonicalValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = canonicalValue(val)
		}
		return out
	default:
		return v
	}
}

// observeRepeat records one executed (or hint-blocked) tool call and returns a
// reminder when the consecutive-identical count reaches a threshold. It never
// blocks the call and never rewrites its result: the caller only appends the
// text to the model's context.
func (d *toolDedupState) observeRepeat(name string, args map[string]any, succeeded bool) string {
	if d == nil || d.repeat == nil || name == "" {
		return ""
	}
	d.repeat.mu.Lock()
	defer d.repeat.mu.Unlock()
	cfg := d.repeat.cfg
	if containsFold(cfg.exclude, name) {
		// Transparent: neither counts nor breaks the chain.
		return ""
	}
	if containsFold(cfg.restartAfter, name) {
		if succeeded {
			d.repeat.key, d.repeat.count, d.repeat.notified = "", 0, 0
		}
		return ""
	}
	if len(cfg.include) > 0 && !containsFold(cfg.include, name) {
		return ""
	}
	key := name + ":" + canonicalArgs(args)
	if key != d.repeat.key {
		d.repeat.key = key
		d.repeat.count = 1
		d.repeat.notified = 0
		return ""
	}
	d.repeat.count++
	count := d.repeat.count
	// Report each threshold once, in order. Thresholds passed over in a single
	// jump (e.g. 3 and 5 both crossed) collapse into the latest one.
	escalated := false
	for d.repeat.notified < len(cfg.thresholds) && count >= cfg.thresholds[d.repeat.notified] {
		d.repeat.notified++
		escalated = true
	}
	if !escalated {
		return ""
	}
	return repeatReminderText(name, count, args, d.repeat.notified > 1)
}

func repeatReminderText(name string, count int, args map[string]any, escalated bool) string {
	preview := clipRunes(canonicalArgs(args), 500)
	if !escalated {
		return fmt.Sprintf("You have called %s with identical arguments %d times in a row. If it is not producing new information, change the approach instead of repeating it.", name, count)
	}
	return fmt.Sprintf("You have now called %s with identical arguments %d times in a row (args: %s). Repeating it again will not help: change the approach, or stop and explain what is blocking you.", name, count, preview)
}
