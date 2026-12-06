package cli

import (
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	exitDiffDiffers        = 3
	exitRefusedBeforeStart = 4
	exitDiffUnread         = 5
)

type ending struct {
	path     string
	usage    bool
	executed bool
	diff     lifecycle.DiffVerdict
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
	case e.diff == lifecycle.DiffDiffers:
		return exitDiffDiffers
	case e.diff == lifecycle.DiffUnread:
		return exitDiffUnread
	case e.diff != "":
		return 0
	case e.usage:
		return 2
	case SessionCommand(e.path):
		return 255
	case e.executed || !RefusedBeforeStart(e.path):
		return 1
	}
	return exitRefusedBeforeStart
}
