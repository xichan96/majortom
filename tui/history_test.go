package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
)

func TestMessagesFromHistory(t *testing.T) {
	history := []agent.Msg{
		{Role: "user", Content: "检查磁盘"},
		{Role: "assistant", Content: "先执行命令", ToolCalls: []agent.ToolCall{{ID: "c1", Name: "Bash", Arguments: json.RawMessage(`{"command":"df -h"}`)}}},
		{Role: "tool", ToolCallID: "c1", ToolName: "Bash", Content: "exit_code: 0"},
		{Role: "assistant", Content: "完成"},
	}
	msgs := messagesFromHistory(history)
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "assistant" || msgs[2].Role != "tool" || msgs[2].ToolStatus != "success" || msgs[2].Content != "exit_code: 0" {
		t.Fatalf("unexpected tool restore: %+v", msgs)
	}

	// 技能展开的提示词在恢复展示时还原为 /技能名 任务
	skillPrompt := agent.ExpandSkillPrompt(agent.Skill{Name: "ops-cli", Body: "内容"}, "查 web-01")
	display := displayUserContent(skillPrompt)
	if display != "/ops-cli 查 web-01" {
		t.Fatalf("unexpected display: %q", display)
	}
	if !strings.Contains(skillPrompt, "内容") {
		t.Fatal("skill prompt missing body")
	}
}
