package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/config"
)

func newBackgroundTaskTestRuntime(t *testing.T, srvURL string, mutate func(*config.Config)) *Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: srvURL, Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 0, MemoryWindow: 50, DataDir: dir,
		CompressThreshold:     100000,
		BackgroundTaskEnabled: true, BackgroundNotifyEnabled: true,
		PermissionProfile: "auto",
	}
	if mutate != nil {
		mutate(&cfg)
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestBackgroundTaskStartWaitStatusList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "slow task") {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}
		_, _ = io.WriteString(w, contentSSE("task result"))
	}))
	defer srv.Close()

	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", nil)
	tool := &backgroundTaskTool{rt: rt}
	out, err := tool.Execute(context.Background(), map[string]interface{}{
		"action": "start", "instruction": "do work",
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	m, _ := out.(map[string]interface{})
	taskID, _ := m["task_id"].(string)
	if taskID == "" {
		t.Fatalf("missing task_id: %+v", out)
	}
	// wait returns the terminal record.
	out, err = tool.Execute(context.Background(), map[string]interface{}{
		"action": "wait", "task_id": taskID, "wait_timeout_ms": 5000,
	})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	wm, _ := out.(map[string]interface{})
	if timedOut, _ := wm["timed_out"].(bool); timedOut {
		t.Fatalf("wait timed out: %+v", out)
	}
	rec, _ := wm["task"].(BackgroundTaskRecord)
	if rec.Status != TaskStatusDone || !strings.Contains(rec.Output, "task result") {
		t.Fatalf("unexpected record: %+v", rec)
	}
	// status / list
	out, err = tool.Execute(context.Background(), map[string]interface{}{"action": "status", "task_id": taskID})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st, ok := out.(BackgroundTaskRecord); !ok || st.ID != taskID || st.Status != TaskStatusDone {
		t.Fatalf("status = %+v", out)
	}
	out, err = tool.Execute(context.Background(), map[string]interface{}{"action": "list"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	lm, _ := out.(map[string]interface{})
	tasks, _ := lm["tasks"].([]BackgroundTaskRecord)
	if len(tasks) != 1 || tasks[0].ID != taskID {
		t.Fatalf("list = %+v", out)
	}
	// owner check: another session cannot read this task.
	if _, err := rt.taskMgr.Status("someone-else", taskID); err == nil {
		t.Fatal("cross-session status must fail")
	}
	// task session is hidden from user-facing session list.
	for _, s := range ListSessions(rt.Store, 50) {
		if strings.HasPrefix(s.ID, "task-") {
			t.Fatalf("task session leaked into session list: %s", s.ID)
		}
	}
}

func TestBackgroundTaskCancelAndPermissionNarrowing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "slow task") {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE("ok"))
	}))
	defer srv.Close()

	// Caller with readonly profile cannot request auto or full.
	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", func(c *config.Config) {
		c.PermissionProfile = "readonly"
	})
	tool := &backgroundTaskTool{rt: rt}
	if _, err := tool.Execute(context.Background(), map[string]interface{}{
		"action": "start", "instruction": "x", "permission_profile": "auto",
	}); err == nil || !strings.Contains(err.Error(), "cannot exceed") {
		t.Fatalf("permission escalation should fail, got %v", err)
	}
	if _, err := tool.Execute(context.Background(), map[string]interface{}{
		"action": "start", "instruction": "x", "permission_profile": "full",
	}); err == nil {
		t.Fatal("full profile should be rejected by default")
	}

	// Caller auto can narrow to readonly and cancel a running task.
	rt2 := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", func(c *config.Config) {
		c.PermissionProfile = "auto"
	})
	tool2 := &backgroundTaskTool{rt: rt2}
	out, err := tool2.Execute(context.Background(), map[string]interface{}{
		"action": "start", "instruction": "slow task", "permission_profile": "readonly",
	})
	if err != nil {
		t.Fatalf("start slow: %v", err)
	}
	m, _ := out.(map[string]interface{})
	taskID, _ := m["task_id"].(string)
	if m["permission_profile"] != "readonly" {
		t.Fatalf("profile not narrowed: %+v", out)
	}
	time.Sleep(100 * time.Millisecond)
	out, err = tool2.Execute(context.Background(), map[string]interface{}{"action": "cancel", "task_id": taskID})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	rec, _ := out.(BackgroundTaskRecord)
	if rec.Status != TaskStatusCancelled {
		t.Fatalf("cancel status = %q, want cancelled", rec.Status)
	}
}

func TestBackgroundTaskInboxDeliveredOnNextTurn(t *testing.T) {
	var sawNotification int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content interface{} `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(body, &req) == nil {
			for _, m := range req.Messages {
				if s, ok := m.Content.(string); ok && strings.Contains(s, "<background_notifications>") {
					atomic.StoreInt32(&sawNotification, 1)
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE("ok"))
	}))
	defer srv.Close()

	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", nil)
	sid := rt.ActiveSessionID()
	rt.deliverTaskNotification(sid, inboxEntry{
		Kind: "background_task", TaskID: "abc", Status: TaskStatusDone,
		Summary: "background task abc finished: status=done",
	})
	if got := rt.taskMgr.store.pendingInbox(sid); len(got) != 1 {
		t.Fatalf("pending inbox = %d, want 1", len(got))
	}
	if err := rt.Agent.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if atomic.LoadInt32(&sawNotification) != 1 {
		t.Fatal("next turn did not receive background notification context")
	}
	if got := rt.taskMgr.store.pendingInbox(sid); len(got) != 0 {
		t.Fatalf("inbox not marked delivered: %d", len(got))
	}
}

func TestBackgroundTaskRestartRecoveryAndRetention(t *testing.T) {
	dir := t.TempDir()
	st := newBackgroundTaskStore(dir)
	rec := BackgroundTaskRecord{
		ID: randomTaskID(), OriginSessionID: "origin-session", TaskSessionID: "task-dead",
		Instruction: "x", Status: TaskStatusRunning, OwnerPID: 99999999, CreatedAt: time.Now(),
	}
	if err := st.saveTask(rec); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		BackgroundTaskEnabled: true, BackgroundNotifyEnabled: true,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	updated, err := rt.taskMgr.store.loadTask(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != TaskStatusInterrupted {
		t.Fatalf("status = %q, want interrupted", updated.Status)
	}
	if got := rt.taskMgr.store.pendingInbox("origin-session"); len(got) != 1 {
		t.Fatalf("interrupted task notification missing: %d", len(got))
	}
}

func TestAutomatedRuntimeDisablesConversationTools(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		BackgroundTaskEnabled: true,
	}
	parent, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(parent.Close)
	sid, err := NewEmptySession(parent.Store)
	if err != nil {
		t.Fatal(err)
	}
	srt, err := parent.NewIsolatedRuntime(sid, "", "", 0, denyApprover{}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srt.Close)
	policy := srt.currentToolPolicy()
	denied := strings.Join(policy.Denied, ",")
	for _, name := range []string{"question", "background_task", "schedule_task", "delegate_to_agent"} {
		if !strings.Contains(denied, name) {
			t.Fatalf("automated runtime did not deny %s: %v", name, policy.Denied)
		}
	}
	for _, tls := range srt.sessionTools(sid) {
		if tls.Name() == "background_task" || tls.Name() == "schedule_task" {
			t.Fatalf("automated runtime exposes %s", tls.Name())
		}
	}
}

func TestBackgroundShellCompletionNotification(t *testing.T) {
	dir := t.TempDir()
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "Bash", `{"command":"sleep 0.3 && echo bg-done","run_in_background":true}`)
		}
		return contentSSE("done")
	})
	cfg := config.Config{
		Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		BackgroundNotifyEnabled: true, BackgroundTaskEnabled: true,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	if err := rt.Agent.RunTurn(context.Background(), "run background"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	sid := rt.ActiveSessionID()
	deadline := time.Now().Add(3 * time.Second)
	for {
		entries := rt.taskMgr.store.pendingInbox(sid)
		for _, e := range entries {
			if e.Kind == "background_shell" && strings.Contains(e.Summary, "background shell") {
				shells := rt.BackgroundShells(sid)
				if len(shells) != 1 {
					t.Fatalf("BackgroundShells = %+v, want 1 entry", shells)
				}
				if !strings.Contains(shells[0].Command, "bg-done") || shells[0].Status != "done" || !strings.Contains(shells[0].Output, "bg-done") {
					t.Fatalf("shell record = %+v, want done with command/output", shells[0])
				}
				if len(rt.BackgroundShells("other-session")) != 0 {
					t.Fatal("shells must be scoped to their origin session")
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("background shell completion notification not recorded; pending=%+v", entries)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestTaskStoreRejectsInvalidID(t *testing.T) {
	dir := t.TempDir()
	st := newBackgroundTaskStore(dir)
	if err := st.saveTask(BackgroundTaskRecord{ID: "../evil"}); err == nil {
		t.Fatal("invalid task id must be rejected")
	}
	// The task directory may be created only on valid writes; a leftover empty
	// directory is tolerated, so there is nothing to assert here.
	_, _ = os.Stat(filepath.Join(dir, "tasks"))
}

func TestBackgroundTaskQueueCancelAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "slow task") {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE("ok"))
	}))
	defer srv.Close()

	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", func(c *config.Config) {
		c.PermissionProfile = "auto"
		c.BackgroundTaskMaxConcurrent = 1
		c.BackgroundTaskMaxConcurrentGlobal = 1
		c.BackgroundTaskQueue = true
		c.BackgroundTaskDefaultTimeoutSeconds = 30
	})
	tool := &backgroundTaskTool{rt: rt}
	out, err := tool.Execute(context.Background(), map[string]interface{}{"action": "start", "instruction": "slow task 1"})
	if err != nil {
		t.Fatalf("start 1: %v", err)
	}
	id1 := out.(map[string]interface{})["task_id"].(string)
	out, err = tool.Execute(context.Background(), map[string]interface{}{"action": "start", "instruction": "slow task 2"})
	if err != nil {
		t.Fatalf("start 2: %v", err)
	}
	m2 := out.(map[string]interface{})
	id2 := m2["task_id"].(string)
	if m2["status"] != TaskStatusQueued {
		t.Fatalf("second task status = %v, want queued", m2["status"])
	}
	out, err = tool.Execute(context.Background(), map[string]interface{}{"action": "cancel", "task_id": id2})
	if err != nil {
		t.Fatalf("cancel queued: %v", err)
	}
	if rec := out.(BackgroundTaskRecord); rec.Status != TaskStatusCancelled {
		t.Fatalf("queued cancel status = %q", rec.Status)
	}
	_, _ = tool.Execute(context.Background(), map[string]interface{}{"action": "cancel", "task_id": id1})

	// Timeout path: a 1s task limit turns a blocked turn into status=timeout.
	rt2 := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", func(c *config.Config) {
		c.PermissionProfile = "auto"
		c.BackgroundTaskDefaultTimeoutSeconds = 1
		c.BackgroundTaskMaxTimeoutSeconds = 1
	})
	tool2 := &backgroundTaskTool{rt: rt2}
	out, err = tool2.Execute(context.Background(), map[string]interface{}{"action": "start", "instruction": "slow task 3"})
	if err != nil {
		t.Fatalf("start timeout task: %v", err)
	}
	id3 := out.(map[string]interface{})["task_id"].(string)
	out, err = tool2.Execute(context.Background(), map[string]interface{}{"action": "wait", "task_id": id3, "wait_timeout_ms": 5000})
	if err != nil {
		t.Fatalf("wait timeout task: %v", err)
	}
	wm := out.(map[string]interface{})
	if timedOut, _ := wm["timed_out"].(bool); timedOut {
		t.Fatal("wait timed out before task timeout")
	}
	if rec := wm["task"].(BackgroundTaskRecord); rec.Status != TaskStatusTimeout {
		t.Fatalf("timeout task status = %q, want timeout", rec.Status)
	}
}

func TestBackgroundTaskRetentionPrunesOldTerminalTasks(t *testing.T) {
	dir := t.TempDir()
	st := newBackgroundTaskStore(dir)
	oldRec := BackgroundTaskRecord{ID: randomTaskID(), OriginSessionID: "s", TaskSessionID: "task-old", Status: TaskStatusDone, CreatedAt: time.Now().Add(-48 * time.Hour)}
	newRec := BackgroundTaskRecord{ID: randomTaskID(), OriginSessionID: "s", TaskSessionID: "task-new", Status: TaskStatusDone, CreatedAt: time.Now()}
	if err := st.saveTask(oldRec); err != nil {
		t.Fatal(err)
	}
	if err := st.saveTask(newRec); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		BackgroundTaskEnabled: true, BackgroundTaskRetentionCount: 1, BackgroundTaskRetentionDays: 7,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	if _, err := st.loadTask(oldRec.ID); err == nil {
		t.Fatal("old task record should be pruned")
	}
	if _, err := st.loadTask(newRec.ID); err != nil {
		t.Fatalf("new task record should remain: %v", err)
	}
}

func TestBackgroundTaskInboxCrossInstanceLock(t *testing.T) {
	dir := t.TempDir()
	a := newBackgroundTaskStore(dir)
	b := newBackgroundTaskStore(dir)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st := a
			if i%2 == 1 {
				st = b
			}
			_ = st.appendInbox("sess", inboxEntry{Kind: "background_task", TaskID: fmt.Sprintf("t%d", i), Summary: "x"})
		}(i)
	}
	wg.Wait()
	if got := len(a.pendingInbox("sess")); got != 10 {
		t.Fatalf("pending inbox = %d, want 10", got)
	}
}

func TestBackgroundTaskWorktreeIsolation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, contentSSE("ok"))
	}))
	defer srv.Close()
	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", func(c *config.Config) {
		c.PermissionProfile = "auto"
		c.BackgroundTaskWorktree = true
	})
	rt.Workspace = repo
	rt.Toolbox.Workspace = repo
	tool := &backgroundTaskTool{rt: rt}
	out, err := tool.Execute(context.Background(), map[string]interface{}{"action": "start", "instruction": "do work"})
	if err != nil {
		t.Fatalf("start worktree task: %v", err)
	}
	id := out.(map[string]interface{})["task_id"].(string)
	out, err = tool.Execute(context.Background(), map[string]interface{}{"action": "wait", "task_id": id, "wait_timeout_ms": 5000})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	rec := out.(map[string]interface{})["task"].(BackgroundTaskRecord)
	t.Cleanup(func() { removeTaskWorktree(rec.OriginWorkspace, rec.Workspace) })
	if !rec.Worktree || rec.Workspace == "" || rec.Workspace == rec.OriginWorkspace {
		t.Fatalf("worktree not recorded: %+v", rec)
	}
	if st, err := os.Stat(rec.Workspace); err != nil || !st.IsDir() {
		t.Fatalf("worktree dir missing: %v", err)
	}
}
