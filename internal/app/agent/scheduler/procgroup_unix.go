//go:build unix

package scheduler

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the script in its own process group so a timeout kills the
// whole tree instead of just the shell (ADR 0004 §7).
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup kills the whole process group started by the script.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
