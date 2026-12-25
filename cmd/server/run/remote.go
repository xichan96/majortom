package run

import (
	"flag"
	"os"
	"strings"

	"github.com/xichan96/majortom/tui"
)

// RunRemote starts the remote TUI client that connects to the web service.
func RunRemote(args []string) error {
	fs := flag.NewFlagSet("majortom", flag.ContinueOnError)
	serverURL := fs.String("server", envOr("MAJORTOM_SERVER", "http://127.0.0.1:8787"), "majortom web service URL")
	sessionID := fs.String("session", "", "session ID to attach to (latest session by default)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return tui.RunRemote(*serverURL, *sessionID)
}

func hasRemoteFlag(args []string) bool {
	for _, a := range args {
		switch a {
		case "--server", "-server", "--session", "-session":
			return true
		}
		if strings.HasPrefix(a, "--server=") || strings.HasPrefix(a, "-server=") ||
			strings.HasPrefix(a, "--session=") || strings.HasPrefix(a, "-session=") {
			return true
		}
	}
	return false
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
