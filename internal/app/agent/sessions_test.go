package agent

import (
	"bufio"
	"context"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

func TestSessionSaveListResume(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	sl := NewSessionLog(st)
	if sl == nil {
		t.Fatal("nil session log")
	}
	id := sl.ID()
	if id == "" {
		t.Fatal("empty session id")
	}
	history := []Msg{
		{Role: "user", Content: "检查 web-01 磁盘"},
		{Role: "assistant", Content: "先看看", ToolCalls: []ToolCall{{ID: "c1", Name: "Bash", Arguments: []byte(`{"command":"df -h"}`)}}},
		{Role: "tool", ToolCallID: "c1", ToolName: "Bash", Content: "/dev/sda1 80%"},
		{Role: "assistant", Content: "磁盘 80%，需要注意"},
	}
	sl.SaveHistory(history)
	sl.Close()

	sessions := store.ListSessions(st.Dir, 10)
	if len(sessions) != 1 || sessions[0].ID != id || sessions[0].Turns != 1 {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
	if !strings.Contains(sessions[0].Preview, "检查 web-01 磁盘") {
		t.Fatalf("unexpected preview: %q", sessions[0].Preview)
	}
	list := store.FormatSessionList(sessions, id)
	if !strings.Contains(list, id) || !strings.Contains(list, "[current]") {
		t.Fatalf("unexpected list: %s", list)
	}
	ref, err := store.ResolveSessionRef(st.Dir, "1")
	if err != nil || ref != id {
		t.Fatalf("resolve by index: %q %v", ref, err)
	}
	if _, err := store.ResolveSessionRef(st.Dir, "../etc"); err == nil {
		t.Fatal("expected invalid id error")
	}
	rt := &Runtime{Store: st, SessionLog: NewSessionLog(st), Agent: &Agent{}}
	data, err := rt.ResumeSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Messages) != len(history) || len(rt.Agent.History) != len(history) {
		t.Fatalf("history not restored: %+v", rt.Agent.History)
	}
	if rt.SessionLog.ID() != id || rt.ActiveSessionID() != id {
		t.Fatalf("session not switched: %s / %s", rt.SessionLog.ID(), rt.ActiveSessionID())
	}
	if _, err := store.LoadSession(st.Dir, "no-such"); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestApprovalPrompt(t *testing.T) {
	var out strings.Builder
	p := &CLIPrompt{In: bufioReader("y\n"), Out: &out, Interactive: false}
	ok, err := p.Approve(contextTODO(), ApprovalRequest{Title: "执行", Device: "web-01"})
	if err != nil || ok {
		t.Fatalf("non-interactive should deny: ok=%v err=%v", ok, err)
	}
	p = &CLIPrompt{In: bufioReader("y\n"), Out: &out, Interactive: true}
	ok, _ = p.Approve(contextTODO(), ApprovalRequest{Title: "执行", Device: "web-01"})
	if !ok {
		t.Fatal("interactive y should approve")
	}
}

func bufioReader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
func contextTODO() context.Context       { return context.Background() }
