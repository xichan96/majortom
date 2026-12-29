package tui

import (
	"bytes"
	"strings"
	"testing"
)

func TestResumeCommand(t *testing.T) {
	cases := []struct {
		name     string
		session  string
		server   string
		expected string
	}{
		{"local", "sess-1", "", "majortom --session sess-1"},
		{"remote", "sess-1", "http://127.0.0.1:8787", "majortom tui --server http://127.0.0.1:8787 --session sess-1"},
		{"remote trailing slash", "sess-1", "http://127.0.0.1:8787/", "majortom tui --server http://127.0.0.1:8787 --session sess-1"},
		{"empty session", "  ", "http://127.0.0.1:8787", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ResumeCommand(c.session, c.server); got != c.expected {
				t.Fatalf("ResumeCommand(%q, %q) = %q, want %q", c.session, c.server, got, c.expected)
			}
		})
	}
}

func TestPrintResumeHint(t *testing.T) {
	var buf bytes.Buffer
	printResumeHint(&buf, "majortom --session sess-1")
	if !strings.Contains(buf.String(), "majortom --session sess-1") {
		t.Fatalf("hint output missing command: %q", buf.String())
	}

	buf.Reset()
	printResumeHint(&buf, "")
	if buf.Len() != 0 {
		t.Fatalf("empty command should print nothing, got %q", buf.String())
	}

	printResumeHint(nil, "majortom --session sess-1")
}
