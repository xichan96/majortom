//go:build !unix

package core

import "os"

// processAlive is conservative on non-unix platforms: only the current
// process is considered alive, so tasks left running by a previous process are
// marked interrupted on restart.
func processAlive(pid int) bool {
	return pid > 0 && pid == os.Getpid()
}
