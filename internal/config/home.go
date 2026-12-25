package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// HomeDirName 是 majortom 在用户主目录下的目录名。
const HomeDirName = ".majortom"

const globalRulesTemplate = `# 全局规则

在此写入对所有项目生效的指令与偏好。
项目级规则放在项目根目录的 .mjt/AGENTS.md（可在交互界面执行 /init 生成）。
`

// MajortomHome 返回 majortom 主目录：MAJORTOM_HOME 环境变量优先，
// 否则 ~/.majortom。目录结构：
//
//	~/.majortom/
//	├── config.toml       配置
//	├── AGENTS.md         全局规则（也支持 rules/*.md）
//	├── skills/           用户技能
//	├── agents/           自定义角色
//	├── rules/            额外全局规则
//	├── hooks/            Hook 脚本
//	└── sessions/ hosts/ runbooks/ incidents/ corrections/  经验与会话数据
func MajortomHome() string {
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_HOME")); v != "" {
		p := util.ExpandHomePath(v)
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return HomeDirName
	}
	return filepath.Join(home, HomeDirName)
}

// EnsureMajortomHome 创建 ~/.majortom 目录骨架。
func EnsureMajortomHome() error {
	home := MajortomHome()
	for _, d := range []string{
		home,
		filepath.Join(home, "skills"),
		filepath.Join(home, "agents"),
		filepath.Join(home, "rules"),
		filepath.Join(home, "hooks"),
		filepath.Join(home, "sessions"),
		filepath.Join(home, "tmp"),
		filepath.Join(home, "hosts"),
		filepath.Join(home, "runbooks"),
		filepath.Join(home, "incidents"),
		filepath.Join(home, "corrections"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	instrDest := filepath.Join(home, "AGENTS.md")
	if !util.PathExists(instrDest) {
		if err := os.WriteFile(instrDest, []byte(globalRulesTemplate), 0o600); err != nil {
			return err
		}
	}
	return nil
}
