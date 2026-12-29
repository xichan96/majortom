// Package run is the majortom command entry point: it dispatches subcommands to the HTTP service, the local CLI, or the remote TUI.
package run

import (
	"github.com/xichan96/majortom/tui"
)

// Run parses os.Args[1:] and starts the corresponding mode.
func Run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			return RunServer(args[1:])
		case "local":
			return RunLocal(args[1:])
		case "eval":
			return RunEval(args[1:])
		case "init", "config", "notes", "trace":
			return RunLocal(args)
		case "tui":
			return RunRemote(args[1:])
		}
	}
	// An explicit --server / --session connects to the web service; otherwise start the local agent directly
	if hasRemoteFlag(args) {
		return RunRemote(args)
	}
	return RunLocal(args)
}

// RunLocal starts the local CLI / TUI agent.
func RunLocal(args []string) error {
	return Main(Options{Args: args, InteractiveRunner: tui.Run})
}
