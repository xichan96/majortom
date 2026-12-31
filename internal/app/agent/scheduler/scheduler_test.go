package scheduler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/policy"
)

func TestTaskValidate(t *testing.T) {
	cases := []struct {
		name    string
		task    Task
		wantErr string
		check   func(t *testing.T, task Task)
	}{
		{
			name:    "unknown type",
			task:    Task{Type: "nope", Schedule: "* * * * *"},
			wantErr: "unknown task type",
		},
		{
			name:    "bad schedule",
			task:    Task{Type: TypeScript, Schedule: "not a cron", Config: TaskConfig{Script: "echo hi"}},
			wantErr: "invalid schedule",
		},
		{
			name:    "timeout too large",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", TimeoutSecs: MaxTimeoutSecs + 1, Config: TaskConfig{Script: "echo hi"}},
			wantErr: "timeout_seconds",
		},
		{
			name:    "script empty",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", Config: TaskConfig{Script: "  "}},
			wantErr: "config.script",
		},
		{
			name:    "instruction empty",
			task:    Task{Type: TypeAgentRun, Schedule: "* * * * *"},
			wantErr: "config.instruction",
		},
		{
			name:    "bad shell",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", Config: TaskConfig{Script: "echo hi", Shell: "zsh"}},
			wantErr: "config.shell",
		},
		{
			name:    "bad permission profile",
			task:    Task{Type: TypeAgentRun, Schedule: "* * * * *", Config: TaskConfig{Instruction: "do it", PermissionProfile: "bogus"}},
			wantErr: "unknown permission profile",
		},
		{
			name: "defaults applied",
			task: Task{Type: TypeAgentRun, Schedule: "*/5 * * * *", Config: TaskConfig{Instruction: "do it", MaxSteps: -3}},
			check: func(t *testing.T, task Task) {
				if task.TimeoutSecs != DefaultTimeoutSecs {
					t.Fatalf("timeout = %d, want %d", task.TimeoutSecs, DefaultTimeoutSecs)
				}
				if task.Config.PermissionProfile != "auto" {
					t.Fatalf("profile = %q, want auto", task.Config.PermissionProfile)
				}
				if task.Config.MaxSteps != 0 {
					t.Fatalf("max steps = %d, want 0", task.Config.MaxSteps)
				}
			},
		},
		{
			name: "script shell default",
			task: Task{Type: TypeScript, Schedule: "0 3 * * *", Config: TaskConfig{Script: "echo hi"}},
			check: func(t *testing.T, task Task) {
				if task.Config.Shell != "bash" {
					t.Fatalf("shell = %q, want bash", task.Config.Shell)
				}
			},
		},
		{
			name:    "env too many entries",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", Config: TaskConfig{Script: "echo hi", Env: manyEnv(MaxEnvEntries+1, 1)}},
			wantErr: "config.env must have",
		},
		{
			name:    "env too large",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", Config: TaskConfig{Script: "echo hi", Env: map[string]string{"BIG": strings.Repeat("x", MaxEnvBytes)}}},
			wantErr: "config.env must be",
		},
		{
			name:    "script too large",
			task:    Task{Type: TypeScript, Schedule: "* * * * *", Config: TaskConfig{Script: strings.Repeat("x", MaxScriptBytes+1)}},
			wantErr: "config.script must be",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := tc.task
			err := task.Validate(IsRegistered)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, task)
			}
		})
	}
}

func manyEnv(n, valSize int) map[string]string {
	out := make(map[string]string, n)
	for i := 0; i < n; i++ {
		out[string(rune('A'+i%26))+strings.Repeat("k", i)] = strings.Repeat("v", valSize)
	}
	return out
}

func TestStoreRoundTripAndRunTrim(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tasks := []Task{{ID: "abc123def456", Name: "backup", Type: TypeScript, Schedule: "0 3 * * *", Enabled: true}}
	if err := st.SaveTasks(tasks); err != nil {
		t.Fatal(err)
	}
	got, err := st.LoadTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "backup" {
		t.Fatalf("loaded %+v", got)
	}

	// Appending past the cap keeps only the newest MaxRunsPerTask entries.
	for i := 0; i < MaxRunsPerTask+5; i++ {
		run := Run{ID: newID(), TaskID: "abc123def456", Status: StatusOK, StartedAt: time.Now(), Trigger: TriggerManual}
		if err := st.AppendRun(run); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := st.ListRuns("abc123def456")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != MaxRunsPerTask {
		t.Fatalf("runs = %d, want %d", len(runs), MaxRunsPerTask)
	}
	if err := st.DeleteRuns("abc123def456"); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns("abc123def456"); len(runs) != 0 {
		t.Fatalf("runs after delete = %d", len(runs))
	}
}

func TestStoreRecoverInterrupted(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(Run{ID: "r1", TaskID: "t1", Status: StatusRunning, StartedAt: time.Now(), Trigger: TriggerCron})
	if err := os.WriteFile(filepath.Join(st.runsDir(), "t1.jsonl"), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := st.RecoverInterrupted()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("recovered = %d, want 1", n)
	}
	runs, err := st.ListRuns("t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != StatusFailed {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestEngineCRUDAndReload(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(st, NewRunner(nil, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(Task{
		Name: "nightly", Type: TypeScript, Schedule: "0 3 * * *", Enabled: true,
		Config: TaskConfig{Script: "echo hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.ID) != 12 {
		t.Fatalf("id = %q, want 12 hex chars", created.ID)
	}
	if created.CreatedAt.IsZero() {
		t.Fatal("created_at not set")
	}

	list := eng.List()
	if len(list) != 1 {
		t.Fatalf("list = %d", len(list))
	}

	upd := created
	upd.Name = "nightly-2"
	upd.Schedule = "*/10 * * * *"
	got, err := eng.Update(created.ID, upd)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "nightly-2" || !got.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("update = %+v", got)
	}

	if _, err := eng.Update("missing", upd); err != ErrNotFound {
		t.Fatalf("update missing = %v, want ErrNotFound", err)
	}
	if err := eng.Delete(created.ID); err != nil {
		t.Fatal(err)
	}
	if err := eng.Delete(created.ID); err != ErrNotFound {
		t.Fatalf("delete missing = %v, want ErrNotFound", err)
	}
	if list := eng.List(); len(list) != 0 {
		t.Fatalf("list after delete = %d", len(list))
	}
}

func TestEngineFireSkipsWhenRunning(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(st, NewRunner(nil, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	task := &Task{ID: "t1", Type: TypeScript, Schedule: "* * * * *", TimeoutSecs: 5}
	eng.mu.Lock()
	eng.running[task.ID] = true
	eng.mu.Unlock()

	eng.fire(task)

	runs, err := eng.Runs(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != StatusSkipped {
		t.Fatalf("runs = %+v, want one skipped run", runs)
	}
}

func TestScriptTaskRunsWithMinimalEnv(t *testing.T) {
	t.Setenv("MAJORTOM_SECRET_TOKEN", "leak-me")
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(st, NewRunner(nil, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(Task{
		Name: "env check", Type: TypeScript, Schedule: "0 3 * * *", Enabled: true, TimeoutSecs: 30,
		Config: TaskConfig{
			Script: "echo secret=${MAJORTOM_SECRET_TOKEN:-none}; echo custom=$CUSTOM_VAR; pwd",
			Env:    map[string]string{"CUSTOM_VAR": "hello"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.RunNow(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusOK {
		t.Fatalf("status = %s, error = %q", run.Status, run.Error)
	}
	if strings.Contains(run.Output, "leak-me") {
		t.Fatalf("host env leaked into script output: %q", run.Output)
	}
	if !strings.Contains(run.Output, "custom=hello") {
		t.Fatalf("task env missing: %q", run.Output)
	}
	if !strings.Contains(run.Output, st.ScriptsDir()) {
		t.Fatalf("script did not run in the scripts dir: %q", run.Output)
	}
	if run.Trigger != TriggerManual {
		t.Fatalf("trigger = %q", run.Trigger)
	}
}

func TestScriptTaskTimeoutKillsProcessGroup(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(st, NewRunner(nil, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(Task{
		Name: "slow", Type: TypeScript, Schedule: "0 3 * * *", Enabled: true, TimeoutSecs: 1,
		Config: TaskConfig{Script: "sleep 30 & sleep 30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	run, err := eng.RunNow(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusTimeout {
		t.Fatalf("status = %s, want timeout (error %q)", run.Status, run.Error)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("timeout took too long: %s", time.Since(start))
	}
}

func TestScriptTaskFailureRecordsExitCode(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(st, NewRunner(nil, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(Task{
		Name: "fail", Type: TypeScript, Schedule: "0 3 * * *", Enabled: true, TimeoutSecs: 30,
		Config: TaskConfig{Script: "echo boom >&2; exit 3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.RunNow(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusFailed {
		t.Fatalf("status = %s, want failed", run.Status)
	}
	if run.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3", run.ExitCode)
	}
	if !strings.Contains(run.Output, "boom") {
		t.Fatalf("output = %q", run.Output)
	}
}

func TestHeadTailBufferTruncates(t *testing.T) {
	b := newHeadTailBuffer(4)
	_, _ = b.Write([]byte("abcdefghij"))
	got := b.String()
	if !strings.HasPrefix(got, "abcd") || !strings.HasSuffix(got, "ghij") {
		t.Fatalf("buffer = %q", got)
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("expected truncation marker in %q", got)
	}
}

func TestAllowAllApprover(t *testing.T) {
	ok, err := allowAllApprover{}.Approve(context.Background(), policy.ApprovalRequest{Title: "run", Device: "shell"})
	if err != nil || !ok {
		t.Fatalf("approve = %v, %v", ok, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (allowAllApprover{}).Approve(ctx, policy.ApprovalRequest{Title: "run"}); err == nil {
		t.Fatal("expected context error")
	}
}

func TestMinimalEnvExcludesHostSecrets(t *testing.T) {
	t.Setenv("MAJORTOM_TEST_SECRET", "s3cr3t")
	env := minimalEnv(map[string]string{"EXTRA": "1"})
	for _, kv := range env {
		if strings.HasPrefix(kv, "MAJORTOM_TEST_SECRET=") {
			t.Fatalf("host secret leaked: %q", kv)
		}
	}
	found := false
	for _, kv := range env {
		if kv == "EXTRA=1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("task env missing from %v", env)
	}
}
