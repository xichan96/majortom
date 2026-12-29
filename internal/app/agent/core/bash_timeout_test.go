package core

import (
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/config"
)

func TestBashToolTimeout(t *testing.T) {
	cfg := config.Config{BashTimeoutSeconds: 90, BashMaxTimeoutSeconds: 300}
	if got := bashToolTimeout(cfg, "Bash", map[string]interface{}{}); got != 90*time.Second {
		t.Fatalf("default timeout = %v, want 90s", got)
	}
	if got := bashToolTimeout(cfg, "Bash", map[string]interface{}{"timeout": float64(180)}); got != 180*time.Second {
		t.Fatalf("explicit timeout = %v, want 180s", got)
	}
	if got := bashToolTimeout(cfg, "Bash", map[string]interface{}{"timeout": 999}); got != 300*time.Second {
		t.Fatalf("clamped timeout = %v, want 300s", got)
	}
	if got := bashToolTimeout(cfg, "Read", map[string]interface{}{"timeout": 10}); got != 0 {
		t.Fatalf("non-Bash timeout = %v, want 0", got)
	}
	// Zero-valued config falls back to built-in defaults.
	if got := bashToolTimeout(config.Config{}, "Bash", map[string]interface{}{}); got != 120*time.Second {
		t.Fatalf("fallback default timeout = %v, want 120s", got)
	}
}
