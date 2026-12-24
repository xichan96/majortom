//go:build wireinject
// +build wireinject

package di

import (
	"github.com/google/wire"

	"github.com/xichan96/majortom/internal/app/agent"
)

func buildRuntime(p Params) (*agent.Runtime, error) {
	panic(wire.Build(ProvideRuntime))
}
