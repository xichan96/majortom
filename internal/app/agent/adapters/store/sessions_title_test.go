package store

import "testing"

func TestSaveGeneratedSessionTitleRespectsUserPin(t *testing.T) {
	s, err := NewStore(t.TempDir())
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

	// 无标题时，fallback 标题可以写入。
	got, ok, err := SaveGeneratedSessionTitle(s.Dir, id, "检查磁盘", TitleSourceFallback, "")
	if err != nil || !ok || got != "检查磁盘" {
		t.Fatalf("fallback title = %q ok=%v err=%v", got, ok, err)
	}
	data, err := LoadSession(s.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if data.Title != "检查磁盘" || data.TitleSource != TitleSourceFallback || data.TitleUpdatedAt == "" {
		t.Fatalf("stored title state = %+v", data)
	}

	// provider 标题可以覆盖 fallback。
	got, ok, err = SaveGeneratedSessionTitle(s.Dir, id, "磁盘巡检", TitleSourceProvider, "")
	if err != nil || !ok || got != "磁盘巡检" {
		t.Fatalf("provider title = %q ok=%v err=%v", got, ok, err)
	}

	// 用户改名后（pin），生成的标题不能覆盖。
	if _, err := RenameSession(s.Dir, id, "我的名字"); err != nil {
		t.Fatal(err)
	}
	got, ok, err = SaveGeneratedSessionTitle(s.Dir, id, "模型标题", TitleSourceProvider, "")
	if err != nil {
		t.Fatal(err)
	}
	if ok || got != "我的名字" {
		t.Fatalf("generated title overwrote a user pin: %q ok=%v", got, ok)
	}
	data, err = LoadSession(s.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if data.Title != "我的名字" || data.TitleSource != TitleSourceUser {
		t.Fatalf("pinned title changed: %+v", data)
	}
}

func TestSaveGeneratedSessionTitleChecksExpectedSource(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{ID: id, Messages: []Msg{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SaveGeneratedSessionTitle(s.Dir, id, "fallback", TitleSourceFallback, ""); err != nil {
		t.Fatal(err)
	}
	// 期望来源不匹配时拒绝写入（另一个生成任务已抢先写入）。
	if _, ok, err := SaveGeneratedSessionTitle(s.Dir, id, "stale", TitleSourceProvider, TitleSourceUser); err != nil || ok {
		t.Fatalf("mismatched expected source wrote: ok=%v err=%v", ok, err)
	}
	if _, ok, err := SaveGeneratedSessionTitle(s.Dir, id, "fresh", TitleSourceProvider, TitleSourceFallback); err != nil || !ok {
		t.Fatalf("matching expected source rejected: ok=%v err=%v", ok, err)
	}
}

func TestSaveGeneratedSessionTitleNormalizesAndSkipsEmpty(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{ID: id, Messages: []Msg{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := SaveGeneratedSessionTitle(s.Dir, id, "   ", TitleSourceProvider, ""); err != nil || ok || got != "" {
		t.Fatalf("empty title written: %q ok=%v err=%v", got, ok, err)
	}
	got, ok, err := SaveGeneratedSessionTitle(s.Dir, id, "  磁盘   巡检  ", TitleSourceProvider, "")
	if err != nil || !ok || got != "磁盘 巡检" {
		t.Fatalf("title not normalised: %q ok=%v err=%v", got, ok, err)
	}
}

func TestSessionPreviewExported(t *testing.T) {
	if got := SessionPreview("检查磁盘"); got != "检查磁盘" {
		t.Fatalf("SessionPreview = %q", got)
	}
}
