package main

import (
	"os"

	"github.com/EveGoodEvening/railway-magpie/internal/runtime"
)

func main() {
	switch {
	case len(os.Args) == 1:
		os.Exit(runtime.Run())
	case len(os.Args) == 2 && os.Args[1] == "healthcheck":
		os.Exit(runtime.Healthcheck())
	case len(os.Args) == 2 && os.Args[1] == "clear-update-hook":
		os.Exit(runtime.ClearUpdateHook())
	default:
		os.Stderr.WriteString("railway-magpie: invalid command\n")
		os.Exit(1)
	}
}
