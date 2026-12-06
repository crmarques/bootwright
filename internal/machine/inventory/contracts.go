package inventory

import (
	"context"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
)

type CurrentSelection func(context.Context) (string, error)

// EffectiveState compiles the selected context's immutable input into the
// graph this command reads. Compiling it opens no host and writes nothing.
type EffectiveState interface {
	RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error)
}

// ProgressReader reports the host links of the steps the current lineage holds.
type ProgressReader interface {
	MachineProgress(context.Context, string) (map[string][]machine.HeldBlock, error)
}

// PowerReader reports what each named Machine's own management controller
// answers about its power right now. It is the only thing this inspection asks
// a host for, so it is consulted only when the invocation asked for a reading;
// a Machine it returns no answer for is one this context reaches no management
// controller for.
type PowerReader interface {
	Read(ctx context.Context, contextName string, names []string) (map[string]string, []diagnostics.Diagnostic, error)
}

func failure(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
