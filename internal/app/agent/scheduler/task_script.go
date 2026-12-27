package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

func init() {
	register(TypeScript, func(ctx context.Context, task *Task, _ *runEnv) (Run, error) {
		return runScriptTask(ctx, task)
	})
}

// headTailBuffer keeps the first maxBytes and the last maxBytes of everything written to it,
// so memory stays constant no matter how chatty the script is (ADR 0004 §7).
type headTailBuffer struct {
	mu       sync.Mutex
	max      int
	head     []byte
	tail     []byte
	overflow bool
}

func newHeadTailBuffer(max int) *headTailBuffer {
	return &headTailBuffer{max: max}
}

func (b *headTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(b.head) < b.max {
		room := b.max - len(b.head)
		take := p
		if len(take) > room {
			take = take[:room]
		}
		b.head = append(b.head, take...)
		p = p[len(take):]
	}
	if len(p) == 0 {
		return n, nil
	}
	b.overflow = true
	b.tail = append(b.tail, p...)
	if len(b.tail) > b.max {
		b.tail = b.tail[len(b.tail)-b.max:]
	}
	return n, nil
}

func (b *headTailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.overflow {
		return string(b.head)
	}
	return string(b.head) + "\n…\n" + string(b.tail)
}

// runScriptTask executes a shell script with a minimal environment, in its own process
// group so a timeout kills the whole tree (ADR 0004 §7).
func runScriptTask(ctx context.Context, task *Task) (Run, error) {
	shell := strings.ToLower(strings.TrimSpace(task.Config.Shell))
	if shell == "" {
		shell = "bash"
	}
	shellPath, err := exec.LookPath(shell)
	if err != nil {
		return Run{}, fmt.Errorf("shell %q not found: %w", shell, err)
	}
	workDir := scriptWorkDir()
	name, err := writeScriptFile(workDir, task.Config.Script)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = os.Remove(name) }()

	cmd := exec.Command(shellPath, name) // #nosec G204 -- shellPath is a looked-up sh/bash, name is our own temp file
	cmd.Dir = workDir
	// Never inherit os.Environ(): API keys and other host secrets must not reach the script
	// or its run record.
	cmd.Env = minimalEnv(task.Config.Env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := newHeadTailBuffer(MaxOutputBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	// WaitDelay is the backstop for a grandchild that keeps the pipe open after the kill.
	cmd.WaitDelay = 5 * time.Second

	if err := cmd.Start(); err != nil {
		return Run{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		killProcessGroup(cmd)
		select {
		case waitErr = <-done: // the reaper finished; the error is irrelevant once we time out
			_ = waitErr
		case <-time.After(5 * time.Second):
		}
		return Run{Output: out.String()}, ctx.Err()
	}

	run := Run{Output: out.String()}
	if cmd.ProcessState != nil {
		run.ExitCode = cmd.ProcessState.ExitCode()
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return run, fmt.Errorf("script exited with code %d", exitErr.ExitCode())
		}
		return run, waitErr
	}
	return run, nil
}

// writeScriptFile writes the task script into the scripts dir and returns its path.
// The file is created 0600 by CreateTemp and then made executable for the owner only.
func writeScriptFile(workDir, script string) (string, error) {
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(workDir, "task-*.sh")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.WriteString(script); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	// #nosec G302 -- the script must be executable by the owner to run through sh/bash.
	if err := os.Chmod(name, 0o700); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// killProcessGroup kills the whole process group started by the script.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// minimalEnv builds the script environment: PATH / HOME / TMPDIR / LANG plus task-defined vars.
func minimalEnv(extra map[string]string) []string {
	env := []string{}
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "LANG"} {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// scriptWorkDir is the working directory of script tasks; set by the engine from the store.
var (
	scriptWorkDirMu sync.RWMutex
	scriptWorkDirV  string
)

func setScriptWorkDir(dir string) {
	scriptWorkDirMu.Lock()
	scriptWorkDirV = dir
	scriptWorkDirMu.Unlock()
}

func scriptWorkDir() string {
	scriptWorkDirMu.RLock()
	defer scriptWorkDirMu.RUnlock()
	if scriptWorkDirV != "" {
		return scriptWorkDirV
	}
	return filepath.Join(os.TempDir(), "majortom-scheduled-scripts")
}
