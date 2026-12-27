package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/config"
)

// TestThinkingFirstFrameRecordsTTFT ensures a thinking-only first frame sets
// llm_first_us instead of waiting for the later text frame.
func TestThinkingFirstFrameRecordsTTFT(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"think"},"finish_reason":null}]}`))
		if fl != nil {
			fl.Flush()
		}
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":null}]}`))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: srv.URL, Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	if err := rt.Agent.RunTurn(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	sum := rt.telemetry.LastSummary()
	if sum == nil || sum.Iterations != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.LLMFirstCallUS <= 0 || sum.LLMFirstCallUS >= 200_000 {
		t.Fatalf("TTFT = %dus, want recorded at thinking frame (<200ms)", sum.LLMFirstCallUS)
	}
	if sum.LLMUS < 250_000 {
		t.Fatalf("LLM total = %dus, want >=250ms", sum.LLMUS)
	}
}
