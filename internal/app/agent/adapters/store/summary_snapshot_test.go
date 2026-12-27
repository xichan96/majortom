package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoutingStoreSummarySnapshotLog(t *testing.T) {
	dir := t.TempDir()
	id, err := NewSessionFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(dir, 10)
	ctx := WithSessionID(t.Context(), id)

	if err := rs.SaveSummary(ctx, "first summary"); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, "second summary"); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(SessionsDir(dir), id+".summary.log")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("summary log not written: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"first summary", "[clear]", "second summary"} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary log missing %q:\n%s", want, text)
		}
	}

	if err := DeleteSession(dir, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("summary log not removed with session: %v", err)
	}
}
