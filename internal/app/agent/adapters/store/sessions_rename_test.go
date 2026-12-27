package store

import (
	"errors"
	"strings"
	"testing"
)

func TestRenameSessionKeepsHistoryAndOrder(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{ID: id, Messages: []Msg{{Role: "user", Content: "检查磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	before := ListSessions(s.Dir, 10)
	if len(before) != 1 || before[0].Title != "" || before[0].DisplayTitle() != "检查磁盘" {
		t.Fatalf("unexpected list before rename: %+v", before)
	}

	got, err := RenameSession(s.Dir, id, "  磁盘  巡检  ")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if got != "磁盘 巡检" {
		t.Fatalf("title not normalised: %q", got)
	}
	after := ListSessions(s.Dir, 10)
	if len(after) != 1 || after[0].Title != "磁盘 巡检" || after[0].DisplayTitle() != "磁盘 巡检" {
		t.Fatalf("unexpected list after rename: %+v", after)
	}
	// 改名不改历史、不改 Updated：重命名不该把会话顶到列表最前。
	if !after[0].Updated.Equal(before[0].Updated) {
		t.Fatalf("rename touched Updated: %v -> %v", before[0].Updated, after[0].Updated)
	}
	data, err := LoadSession(s.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Messages) != 1 || data.Messages[0].Content != "检查磁盘" {
		t.Fatalf("history lost after rename: %+v", data.Messages)
	}
	if !strings.Contains(FormatSessionList(after, id), "磁盘 巡检") {
		t.Fatalf("list does not show title: %s", FormatSessionList(after, id))
	}

	// 清空标题回退到派生预览。
	if got, err := RenameSession(s.Dir, id, "   "); err != nil || got != "" {
		t.Fatalf("clear title: %q %v", got, err)
	}
	if cleared := ListSessions(s.Dir, 10); len(cleared) != 1 || cleared[0].Title != "" || cleared[0].DisplayTitle() != "检查磁盘" {
		t.Fatalf("title not cleared: %+v", cleared)
	}

	// 改名落盘：绕过缓存直接读文件也能看到 title。
	if _, err := RenameSession(s.Dir, id, "持久化"); err != nil {
		t.Fatal(err)
	}
	FlushAllSessions()
	raw, err := readSessionFile(sessionPathForTest(t, s.Dir, id), id)
	if err != nil {
		t.Fatal(err)
	}
	if raw.Title != "持久化" {
		t.Fatalf("title not persisted: %q", raw.Title)
	}
}

func TestRenameSessionTruncatesLongTitle(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RenameSession(s.Dir, id, strings.Repeat("长", maxSessionTitleRunes+30))
	if err != nil {
		t.Fatal(err)
	}
	if r := []rune(got); len(r) != maxSessionTitleRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("long title not truncated: %d %q", len(r), got)
	}
}

func TestRenameSessionRejectsBadInput(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenameSession(s.Dir, "../etc/passwd", "x"); err == nil {
		t.Fatal("expected error for invalid session id")
	}
	if _, err := RenameSession(s.Dir, "no-such-session", "x"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing session: %v", err)
	}
}

func sessionPathForTest(t *testing.T, root, id string) string {
	t.Helper()
	p, err := sessionFilePath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
