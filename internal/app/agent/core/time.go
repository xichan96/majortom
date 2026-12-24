package core

import (
	"github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/app/agent/tools"
)

func newHostTimeTool() types.Tool { return tools.NewGetTimeTool() }
