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

// TestSaveSummaryRedactsSecrets guards the leak path where a credential in the
// transcript gets folded into the compaction summary and is then replayed into
// every later prompt for the rest of the session.
func TestSaveSummaryRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	id, err := NewSessionFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(dir, 10)
	ctx := WithSessionID(t.Context(), id)

	raw := "user pasted api_key=sk-abcdef1234567890 and Authorization: Bearer ghp_abcdefghijklmnop"
	if err := rs.SaveSummary(ctx, raw); err != nil {
		t.Fatal(err)
	}

	got, err := rs.GetSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-abcdef1234567890", "ghp_abcdefghijklmnop"} {
		if strings.Contains(got, secret) {
			t.Fatalf("summary kept secret %q: %q", secret, got)
		}
	}
	logRaw, err := os.ReadFile(filepath.Join(SessionsDir(dir), id+".summary.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-abcdef1234567890", "ghp_abcdefghijklmnop"} {
		if strings.Contains(string(logRaw), secret) {
			t.Fatalf("summary snapshot log kept secret %q:\n%s", secret, logRaw)
		}
	}
}
