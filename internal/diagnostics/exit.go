package diagnostics

import "slices"

type ExitKind string

const (
	ExitRepeat           ExitKind = "repeat"
	ExitRun              ExitKind = "run"
	ExitObserve          ExitKind = "observe"
	ExitStagedDestroy    ExitKind = "staged-destroy"
	ExitDestroy          ExitKind = "destroy"
	ExitAbandon          ExitKind = "abandon"
	ExitUnregistered     ExitKind = "unregistered"
	ExitWait             ExitKind = "wait"
	ExitRegisteringBuild ExitKind = "registering-build"
	ExitFixTarget        ExitKind = "fix-target"
	ExitChangeInput      ExitKind = "change-input"
	ExitAuthorize        ExitKind = "authorize"
	ExitDeleteContext    ExitKind = "delete-context"
	ExitDefect           ExitKind = "defect"
)

type Exit struct {
	Kind ExitKind
	Verb string
	Args []string
}

var exitRecoveries = map[ExitKind]Recovery{
	ExitRepeat: RecoveryRepeat, ExitRun: RecoveryOtherVerb, ExitObserve: RecoveryOtherVerb, ExitStagedDestroy: RecoveryOtherVerb,
	ExitDestroy: RecoveryOtherVerb, ExitAbandon: RecoveryAuthorize, ExitUnregistered: RecoveryAuthorize, ExitWait: RecoveryWait,
	ExitRegisteringBuild: RecoveryRegisteringBuild, ExitFixTarget: RecoveryFixThenRepeat, ExitChangeInput: RecoveryChangeInput,
	ExitAuthorize: RecoveryAuthorize, ExitDeleteContext: RecoveryAbandonContext, ExitDefect: RecoveryNone,
}

func ExitKinds() []ExitKind {
	kinds := make([]ExitKind, 0, len(exitRecoveries))
	for kind := range exitRecoveries {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

func (e Exit) Recovery() Recovery {
	return exitRecoveries[e.Kind]
}

func (s Stop) Recovered() Recovery {
	if len(s.Exits) == 0 {
		return s.Recovery
	}
	return s.Exits[0].Recovery()
}

func (s Stop) Terminal() bool {
	if len(s.Exits) == 0 {
		return s.Recovery == RecoveryAbandonContext
	}
	return !slices.ContainsFunc(s.Exits, func(exit Exit) bool { return exit.Kind != ExitDeleteContext })
}

func cloneExits(exits []Exit) []Exit {
	cloned := slices.Clone(exits)
	for index := range cloned {
		cloned[index].Args = slices.Clone(cloned[index].Args)
	}
	return cloned
}
