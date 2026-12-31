package core

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/xichan96/cortex/agent/pipeline"
	"github.com/xichan96/cortex/agent/types"
)

// bigOutputTool returns a fixed oversized text so the pipeline's sanitize stage
// has to decide between in-context truncation and spilling.
type bigOutputTool struct{ text string }

func (t *bigOutputTool) Name() string                   { return "Bash" }
func (t *bigOutputTool) Description() string            { return "big output" }
func (t *bigOutputTool) Schema() map[string]interface{} { return nil }
func (t *bigOutputTool) Metadata() types.ToolMetadata   { return types.ToolMetadata{} }
func (t *bigOutputTool) Execute(context.Context, map[string]interface{}) (interface{}, error) {
	return t.text, nil
}

// TestSpillWriterReachesDiskThroughPipeline is the end-to-end check for §3.1:
// a tool result over the pipeline budget is written to the session spill dir
// and the model sees a path hint instead of a middle-truncated body.
func TestSpillWriterReachesDiskThroughPipeline(t *testing.T) {
	dataDir := t.TempDir()
	cfg := Config{DataDir: dataDir, ToolResultSpill: true}
	writer := toolResultSpillWriter(cfg, "session-spill")
	if writer == nil {
		t.Fatal("spill writer is nil")
	}
	// 300KB: well over the 120KB pipeline budget, far below the historical
	// 8x threshold (960KB) that used to keep output in-context.
	big := strings.Repeat("x", 300_000)
	p := pipeline.New(pipeline.Config{
		Authorizer: pipeline.AuthorizerFunc(func(context.Context, *pipeline.Call) (pipeline.Decision, error) {
			return pipeline.Decision{Action: pipeline.ActionContinue}, nil
		}),
		Truncation: pipeline.Truncation{
			DefaultMaxBytes:      120_000,
			Spill:                writer,
			SpillThresholdFactor: 1,
		},
	})
	r, err := p.ExecuteOne(context.Background(), &pipeline.Call{
		ID:        "c1",
		Name:      "Bash",
		Tool:      &bigOutputTool{text: big},
		SessionID: "session-spill",
	})
	if err != nil {
		t.Fatalf("ExecuteOne: %v", err)
	}
	text := r.Text()
	if !strings.Contains(text, "Full output saved to") {
		t.Fatalf("result did not spill to disk: %.200q", text)
	}
	if len(text) > 120_000 {
		t.Fatalf("in-context text = %d bytes, want the budget to cap it", len(text))
	}
	// The path in the hint must be readable and hold the full output.
	idx := strings.Index(text, toolResultSpillDir(cfg))
	if idx < 0 {
		t.Fatalf("hint does not point into the spill dir: %.300q", text)
	}
	rest := text[idx:]
	if end := strings.IndexAny(rest, " \n\t"); end > 0 {
		rest = rest[:end]
	}
	data, err := os.ReadFile(strings.TrimRight(rest, ".,)"))
	if err != nil {
		t.Fatalf("read spilled file %q: %v", rest, err)
	}
	if len(data) != len(big) {
		t.Fatalf("spilled %d bytes, want %d", len(data), len(big))
	}
}

// TestSpillHeadTailPreviewReachesModel is the §3.1 Phase B check: with
// RetainHeadTail the model keeps the head and tail of an oversized result plus
// the omitted byte count and the spill path, while the full output is on disk.
func TestSpillHeadTailPreviewReachesModel(t *testing.T) {
	dataDir := t.TempDir()
	cfg := Config{DataDir: dataDir, ToolResultSpill: true}
	writer := toolResultSpillWriter(cfg, "session-headtail")
	if writer == nil {
		t.Fatal("spill writer is nil")
	}
	big := "HEAD-MARKER " + strings.Repeat("x", 300_000) + " TAIL-MARKER"
	p := pipeline.New(pipeline.Config{
		Authorizer: pipeline.AuthorizerFunc(func(context.Context, *pipeline.Call) (pipeline.Decision, error) {
			return pipeline.Decision{Action: pipeline.ActionContinue}, nil
		}),
		Truncation: pipeline.Truncation{
			DefaultMaxBytes:      120_000,
			Spill:                writer,
			SpillThresholdFactor: 1,
			RetainHeadTail:       true,
			SkipTools:            []string{"read"},
		},
	})
	r, err := p.ExecuteOne(context.Background(), &pipeline.Call{
		ID:        "c1",
		Name:      "Bash",
		Tool:      &bigOutputTool{text: big},
		SessionID: "session-headtail",
	})
	if err != nil {
		t.Fatalf("ExecuteOne: %v", err)
	}
	text := r.Text()
	if len(text) > 120_000 {
		t.Fatalf("result length = %d, want <= budget", len(text))
	}
	if !strings.Contains(text, "HEAD-MARKER") || !strings.Contains(text, "TAIL-MARKER") {
		t.Fatalf("head/tail preview missing: %.200q", text)
	}
	if !strings.Contains(text, "bytes omitted") {
		t.Fatalf("omitted byte count missing: %.200q", text)
	}
	if !strings.Contains(text, "Full output saved to:") && !strings.Contains(text, "use Read/Grep") {
		t.Fatalf("spill path hint missing: %.200q", text)
	}
}
