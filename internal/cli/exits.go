package cli

import "github.com/crmarques/bootwright/internal/diagnostics"

const exitRefusedBeforeStart = 4

type ending struct {
	path     string
	usage    bool
	executed bool
}

func RefusedBeforeStart(path string) bool {
	return specFor(path).refusalExit
}

func BoundaryExit(path string, refusal diagnostics.Diagnostic, code int) int {
	if code == 1 && refusal.Code != "runtime.internal" {
		return exitFor(ending{path: path})
	}
	return code
}

func exitFor(e ending) int {
	switch {
	case e.usage:
		return 2
	case SessionCommand(e.path):
		return 255
	case e.executed || !RefusedBeforeStart(e.path):
		return 1
	}
	return exitRefusedBeforeStart
}
