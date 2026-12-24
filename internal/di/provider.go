// Package di 使用 Google Wire 装配 majortom 运行时依赖。
package di

import (
	"io"
	"os"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/config"
)

// Params 是构建 Runtime 所需的入口参数。
type Params struct {
	Config     config.Config
	ConfigPath string
	Workspace  string
	Approver   agent.Approver
	Out        io.Writer
}

func (p Params) normalize() Params {
	if strings.TrimSpace(p.Workspace) == "" {
		if wd, err := os.Getwd(); err == nil {
			p.Workspace = wd
		}
		if strings.TrimSpace(p.Workspace) == "" {
			p.Workspace = "."
		}
	}
	if p.Out == nil {
		p.Out = os.Stdout
	}
	return p
}

// BuildRuntime 是运行时装配入口：规范化参数后调用 Wire 生成的注入函数。
func BuildRuntime(p Params) (*agent.Runtime, error) {
	return buildRuntime(p.normalize())
}

// ProvideRuntime 构造智能体运行时。
func ProvideRuntime(p Params) (*agent.Runtime, error) {
	return agent.NewRuntime(agent.Options{
		Config:     p.Config,
		ConfigPath: p.ConfigPath,
		Workspace:  p.Workspace,
		Out:        p.Out,
		Approver:   p.Approver,
	})
}
