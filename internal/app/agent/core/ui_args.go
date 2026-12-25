package core

import "strconv"

// maxUIArgsBytes caps the raw tool arguments sent to the web console. write_file/edit_file
// args can carry megabytes of content; clipping keeps the JSON valid while avoiding a huge
// WS frame — the structured summary still carries the real size.
const maxUIArgsBytes = 32 << 10

// toolArgsForUI returns the tool-call arguments as JSON for the web console, clipping very long
// string fields (content, old_string …) instead of dropping them, so the payload stays parseable.
func toolArgsForUI(input map[string]interface{}) string {
	if len(input) == 0 {
		return ""
	}
	raw := formatArgsMap(input)
	if len(raw) <= maxUIArgsBytes {
		return raw
	}
	clipped := make(map[string]interface{}, len(input))
	for k, v := range input {
		if s, ok := v.(string); ok && len(s) > 1024 {
			clipped[k] = clipRunes(s, 400) + " ... (truncated, " + strconv.Itoa(len(s)) + " bytes total)"
			continue
		}
		clipped[k] = v
	}
	return formatArgsMap(clipped)
}
