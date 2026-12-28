//go:build !unix

package scheduler

import "os/exec"

// setProcessGroup is a no-op outside unix: there is no process group to put the
// script in, so a timeout can only kill the shell itself.
func setProcessGroup(_ *exec.Cmd) {}

// killProcessGroup kills the shell process; grandchildren are not tracked.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
