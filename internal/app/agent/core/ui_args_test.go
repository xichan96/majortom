package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolArgsForUIClipsLongStrings(t *testing.T) {
	// A normal payload passes through as parseable JSON.
	raw := toolArgsForUI(map[string]interface{}{"file_path": "a.go", "offset": 1})
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("args not valid JSON: %v (%s)", err, raw)
	}
	if got["file_path"] != "a.go" {
		t.Fatalf("file_path = %v", got["file_path"])
	}

	// A huge content field is clipped (not dropped) so the payload stays valid JSON and small.
	huge := strings.Repeat("x", 64<<10)
	raw = toolArgsForUI(map[string]interface{}{"file_path": "a.go", "content": huge})
	if len(raw) > maxUIArgsBytes {
		t.Fatalf("raw args not clipped: %d bytes", len(raw))
	}
	got = nil
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("clipped args not valid JSON: %v", err)
	}
	content, _ := got["content"].(string)
	if !strings.Contains(content, "truncated") || !strings.Contains(content, "65536") {
		t.Fatalf("content clip marker missing: %q", content)
	}
}

func TestToolArgsForUIEmpty(t *testing.T) {
	if got := toolArgsForUI(nil); got != "" {
		t.Fatalf("empty input should produce empty string, got %q", got)
	}
}
