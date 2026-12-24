package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/config"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// AuditEntry is one JSONL audit record.
type AuditEntry struct {
	Time       string `json:"time"`
	Event      string `json:"event"`
	Session    string `json:"session,omitempty"`
	Role       string `json:"role,omitempty"`
	Tool       string `json:"tool,omitempty"`
	Decision   string `json:"decision,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Error      bool   `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// AuditLogger appends JSONL audit records (0600) and applies basic secret redaction.
// Records enter a bounded queue first and a background goroutine flushes them in batches
// (up to 64 records or 50ms), so a tool call never blocks on the file write; Close drains the queue and flushes.
type AuditLogger struct {
	mu      sync.Mutex
	path    string
	ch      chan []byte
	stop    chan struct{}
	done    chan struct{}
	started bool
	closed  bool
	Observe func(dur time.Duration, bytes int, isError bool)
}

func NewAuditLogger(path string) *AuditLogger {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	return &AuditLogger{path: path}
}

func AuditPathFor(cfg config.Config) string {
	p := strings.TrimSpace(cfg.AuditLog)
	if strings.EqualFold(p, "off") || p == "-" {
		return ""
	}
	if p == "" {
		if strings.TrimSpace(cfg.DataDir) == "" {
			return ""
		}
		return filepath.Join(cfg.DataDir, "audit.jsonl")
	}
	return util.ExpandHomePath(p)
}

var (
	reSecretKV  = regexp.MustCompile(`(?i)(api[_-]?key|token|password|passwd|secret|authorization)\s*[:=]\s*["']?[^\s"',;]+`)
	reBearer    = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]+`)
	reKeyPrefix = regexp.MustCompile(`\b(sk|ghp|github_pat|xoxb|xoxp)[-_][A-Za-z0-9._-]{8,}`)
)

func RedactSecrets(s string) string {
	s = reSecretKV.ReplaceAllString(s, "$1=***")
	s = reBearer.ReplaceAllString(s, "Bearer ***")
	s = reKeyPrefix.ReplaceAllString(s, "${1}-***")
	return s
}

func (l *AuditLogger) startLocked() {
	if l.started {
		return
	}
	l.started = true
	l.ch = make(chan []byte, 2048)
	l.stop = make(chan struct{})
	l.done = make(chan struct{})
	go l.run()
}

func (l *AuditLogger) run() {
	defer close(l.done)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	var f *os.File
	var w *bufio.Writer
	batch := make([][]byte, 0, 64)
	open := func() bool {
		if f != nil {
			return true
		}
		if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
			return false
		}
		fh, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return false
		}
		f = fh
		w = bufio.NewWriterSize(f, 64<<10)
		return true
	}
	flush := func() {
		if len(batch) == 0 || w == nil {
			batch = batch[:0]
			return
		}
		for _, raw := range batch {
			_, _ = w.Write(raw)
		}
		_ = w.Flush()
		batch = batch[:0]
	}
	closeFile := func() {
		flush()
		if f != nil {
			_ = f.Close()
			f = nil
			w = nil
		}
	}
	defer closeFile()

	for {
		select {
		case raw := <-l.ch:
			if !open() {
				continue
			}
			batch = append(batch, raw)
			if len(batch) >= 64 {
				flush()
			}
		case <-ticker.C:
			if len(batch) > 0 {
				flush()
			}
		case <-l.stop:
			for {
				select {
				case raw := <-l.ch:
					if open() {
						batch = append(batch, raw)
						if len(batch) >= 64 {
							flush()
						}
					}
				default:
					closeFile()
					return
				}
			}
		}
	}
}

func (l *AuditLogger) Log(e AuditEntry) {
	if l == nil || l.path == "" {
		return
	}
	start := time.Now()
	if e.Time == "" {
		e.Time = time.Now().Format(time.RFC3339)
	}
	e.Detail = RedactSecrets(e.Detail)
	if len(e.Detail) > 2000 {
		e.Detail = util.ClipUTF8(e.Detail, 2000)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.startLocked()
	l.ch <- raw
	obs := l.Observe
	l.mu.Unlock()
	if obs != nil {
		obs(time.Since(start), len(raw), err != nil)
	}
}

// Close drains queued entries, flushes, and closes the audit file.
func (l *AuditLogger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	started := l.started
	stop := l.stop
	done := l.done
	if started {
		close(stop)
	}
	l.mu.Unlock()
	if started {
		<-done
	}
}
