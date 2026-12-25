package main

import (
	"fmt"
	"os"

	"github.com/xichan96/majortom/cmd/server/run"
)

func main() {
	if err := run.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
