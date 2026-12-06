package machine

import (
	"context"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Standing is the part of lifecycle state that determines a Machine remedy.
type Standing struct {
	Held                bool
	Verb                string
	State               string
	Staged              bool
	Unavailable         bool
	ExplicitPreparation bool
}

type Standings interface {
	Standing(context.Context, string) (Standing, error)
}

// ReadStanding allows a caller to give safe advice even when the lifecycle
// state cannot be read. The advice cannot grant admission to a power or SSH run.
func ReadStanding(ctx context.Context, source Standings, contextName string) Standing {
	if source == nil {
		return Standing{}
	}
	standing, err := source.Standing(ctx, contextName)
	if err != nil {
		return Standing{Unavailable: true}
	}
	return standing
}

// NextStep names the command the recorded operation admits for this Machine.
func NextStep(standing Standing, realization OwnershipState, contextName, identity string) (diagnostics.Exit, string) {
	return NextStepForTarget(standing, realization, contextName, identity, "correct the BMC or provider of "+identity)
}

// NextStepForTarget supplies a binding-specific correction if the context
// stands applied and the target can be fixed without a lifecycle command.
func NextStepForTarget(standing Standing, realization OwnershipState, contextName, identity, correction string) (diagnostics.Exit, string) {
	args := []string{"--context", contextName}
	apply := "bootwright apply --context " + contextName
	destroy := "bootwright destroy --context " + contextName
	runApply := diagnostics.Exit{Kind: diagnostics.ExitRun, Verb: VerbApply, Args: args}
	runDestroy := diagnostics.Exit{Kind: diagnostics.ExitDestroy, Verb: VerbDestroy, Args: args}
	switch {
	case standing.Unavailable:
		return diagnostics.Exit{Kind: diagnostics.ExitObserve, Verb: "status", Args: args},
			"check the context's lifecycle with bootwright status --context " + contextName + " before choosing a recovery command"
	case !standing.Held || standing.Verb == VerbDestroy && standing.State == BlockDone:
		return runApply, apply + " realizes " + identity + " and proves its identity again"
	case standing.Verb == VerbApply && standing.State == BlockDone:
		return diagnostics.Exit{Kind: diagnostics.ExitFixTarget},
			correction + ", or run " + destroy + ", then " + apply + " to prove its identity again"
	case standing.Verb == VerbApply && standing.ExplicitPreparation:
		return diagnostics.Exit{Kind: diagnostics.ExitObserve, Verb: "status", Args: args},
			"run bootwright status --context " + contextName + " for the recorded preparation command"
	case standing.Verb == VerbApply:
		return runApply, apply + " continues the apply that realizes " + identity
	case realization.Verb == VerbDestroy && realization.State == BlockDone:
		return runDestroy, "finish the removal with " + destroy + ", then " + apply + " realizes " + identity + " again"
	case standing.Staged && realization == (OwnershipState{}):
		return runDestroy, destroy + " finishes the staged removal first"
	default:
		return runDestroy, destroy + " continues the removal with any --authorize tokens it names"
	}
}
