// Package usage 汇总智能体 token 用量与估算费用。
package usage

import (
	"fmt"
	"sync"

	cortextypes "github.com/xichan96/cortex/agent/types"
)

// Tracker 累计当前进程会话的 token 用量与费用。
type Tracker struct {
	mu               sync.Mutex
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	LastPromptTokens int
	CostUSD          float64
	InputPrice       float64
	OutputPrice      float64
}

// Add 记录一轮模型用量。
func (t *Tracker) Add(u cortextypes.Usage) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.PromptTokens += u.PromptTokens
	t.CompletionTokens += u.CompletionTokens
	t.TotalTokens += u.TotalTokens
	if u.LastPromptTokens > 0 {
		t.LastPromptTokens = u.LastPromptTokens
	} else if u.PromptTokens > 0 {
		// 兼容未提供 LastPromptTokens 的调用方（旧行为：单次请求用量）。
		t.LastPromptTokens = u.PromptTokens
	}
	if t.InputPrice > 0 || t.OutputPrice > 0 {
		t.CostUSD += float64(u.PromptTokens)/1e6*t.InputPrice + float64(u.CompletionTokens)/1e6*t.OutputPrice
	}
}

// SetLastPromptTokens 更新最近一次请求的上下文 token 数（压缩后可刷新区间显示）。
func (t *Tracker) SetLastPromptTokens(n int) {
	if t == nil {
		return
	}
	if n < 0 {
		n = 0
	}
	t.mu.Lock()
	t.LastPromptTokens = n
	t.mu.Unlock()
}

// Reset 清零累计用量与最近一次请求的上下文 token 数（/clear 后按全新对话显示），保留单价。
func (t *Tracker) Reset() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.PromptTokens, t.CompletionTokens, t.TotalTokens, t.LastPromptTokens, t.CostUSD = 0, 0, 0, 0, 0
	t.mu.Unlock()
}

// SetPrice 更新单价（USD / 1M tokens）。
func (t *Tracker) SetPrice(input, output float64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.InputPrice = input
	t.OutputPrice = output
	t.mu.Unlock()
}

// Snapshot 返回累计值快照。
func (t *Tracker) Snapshot() (prompt, completion, total, lastPrompt int, cost float64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.PromptTokens, t.CompletionTokens, t.TotalTokens, t.LastPromptTokens, t.CostUSD
}

// Summary 返回用量摘要。
func (t *Tracker) Summary() string {
	prompt, completion, total, _, cost := t.Snapshot()
	base := fmt.Sprintf("cumulative token usage: prompt=%d completion=%d total=%d", prompt, completion, total)
	if cost > 0 || t.InputPrice > 0 || t.OutputPrice > 0 {
		return fmt.Sprintf("%s cost=$%.4f", base, cost)
	}
	return base
}
