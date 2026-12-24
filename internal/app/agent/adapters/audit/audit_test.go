package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditAsyncBatchAndCloseFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l := NewAuditLogger(path)
	for i := 0; i < 100; i++ {
		l.Log(AuditEntry{Event: "tool", Tool: "Read", Detail: "ok"})
	}
	l.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n != 100 {
		t.Fatalf("audit lines = %d, want 100", n)
	}
	// Log after Close is ignored without panicking.
	l.Log(AuditEntry{Event: "late"})
}
