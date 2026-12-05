package kernel

import (
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

var stops = []diagnostics.Stop{contexts.ContextBusy}

func Stops() []diagnostics.Stop { return slices.Clone(stops) }
