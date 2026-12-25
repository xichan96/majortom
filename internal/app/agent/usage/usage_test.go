package usage

import (
	"strings"
	"testing"

	cortextypes "github.com/xichan96/cortex/agent/types"
)

func TestTrackerAddAndSnapshot(t *testing.T) {
	tr := &Tracker{}
	tr.SetPrice(2, 8)
	tr.Add(cortextypes.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500, LastPromptTokens: 800})
	p, c, total, last, cost := tr.Snapshot()
	if p != 1000 || c != 500 || total != 1500 || last != 800 {
		t.Fatalf("unexpected snapshot: %d %d %d %d", p, c, total, last)
	}
	if cost <= 0 {
		t.Fatalf("expected cost > 0, got %v", cost)
	}
	// 旧行为：未提供 LastPromptTokens 时回退到单次 PromptTokens。
	tr.Add(cortextypes.Usage{PromptTokens: 200, CompletionTokens: 100, TotalTokens: 300})
	if _, _, _, last, _ := tr.Snapshot(); last != 200 {
		t.Fatalf("expected fallback LastPromptTokens=200, got %d", last)
	}
	if !strings.Contains(tr.Summary(), "prompt=1200") {
		t.Fatalf("unexpected summary: %s", tr.Summary())
	}
}

func TestTrackerResetKeepsPrice(t *testing.T) {
	tr := &Tracker{}
	tr.SetPrice(2, 8)
	tr.Add(cortextypes.Usage{PromptTokens: 804000, CompletionTokens: 23000, TotalTokens: 827000, LastPromptTokens: 24000, CachedTokens: 100})

	tr.Reset()
	p, c, total, last, cost := tr.Snapshot()
	if p != 0 || c != 0 || total != 0 || last != 0 || cost != 0 {
		t.Fatalf("reset did not zero counters: %d %d %d %d %v", p, c, total, last, cost)
	}
	if tr.InputPrice != 2 || tr.OutputPrice != 8 {
		t.Fatalf("reset must keep prices: %v %v", tr.InputPrice, tr.OutputPrice)
	}

	// 清零后新一轮用量从零累计，且继续按保留的单价计价。
	tr.Add(cortextypes.Usage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150, LastPromptTokens: 90})
	p, c, total, last, cost = tr.Snapshot()
	if p != 100 || c != 50 || total != 150 || last != 90 || cost <= 0 {
		t.Fatalf("unexpected post-reset snapshot: %d %d %d %d %v", p, c, total, last, cost)
	}
}

func TestTrackerNilSafe(t *testing.T) {
	var tr *Tracker
	tr.Reset()
	tr.SetLastPromptTokens(10)
	tr.Add(cortextypes.Usage{PromptTokens: 1})
	if p, c, total, last, cost := tr.Snapshot(); p != 0 || c != 0 || total != 0 || last != 0 || cost != 0 {
		t.Fatalf("nil tracker should return zeros")
	}
}
