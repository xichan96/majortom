package core

import (
	"time"

	"github.com/xichan96/majortom/internal/config"
)

const (
	defaultBashTimeoutSeconds    = 120
	defaultBashMaxTimeoutSeconds = 600
)

// bashToolTimeout returns the foreground timeout for a Bash call. It honors an
// explicit timeout argument (clamped to bash_max_timeout_seconds) and falls
// back to bash_timeout_seconds otherwise. Other tools return 0 so the engine
// uses its own timeout settings.
func bashToolTimeout(cfg config.Config, toolName string, input map[string]interface{}) time.Duration {
	if toolName != "Bash" {
		return 0
	}
	def := cfg.BashTimeoutSeconds
	if def <= 0 {
		def = defaultBashTimeoutSeconds
	}
	max := cfg.BashMaxTimeoutSeconds
	if max <= 0 {
		max = defaultBashMaxTimeoutSeconds
	}
	if max < def {
		max = def
	}
	secs := def
	if v, ok := numericTimeoutArg(input["timeout"]); ok && v > 0 {
		if v > max {
			v = max
		}
		secs = v
	}
	return time.Duration(secs) * time.Second
}

func numericTimeoutArg(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case float32:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}
