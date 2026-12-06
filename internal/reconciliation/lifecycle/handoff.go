package lifecycle

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// HandoffSummary reports whether durable records prove the apply ready for handoff.
type HandoffSummary struct {
	Ready   bool
	Reasons []string
}

type handoffHeld struct {
	finish     string
	signOns    map[string]string
	unreadable bool
}

func handoff(contextName string, operation operationstore.Operation, frozen reconciliation.Plan, states reconciliation.BlockStates, drift string, held handoffHeld) HandoffSummary {
	result := HandoffSummary{Reasons: []string{}}
	if operation.ID == "" {
		result.Reasons = append(result.Reasons, "no apply is recorded")
		return result
	}
	if operation.Verb != reconciliation.Apply {
		result.Reasons = append(result.Reasons, "the latest operation is a destroy")
	} else if frozen.Preparation != nil {
		result.Reasons = append(result.Reasons, "the latest apply only prepared "+frozen.Preparation.Kind+" "+strings.Join(frozen.Preparation.Targets, ", ")+"; no environment is applied yet")
	}
	if operation.Verb == reconciliation.Apply && operation.State != reconciliation.OperationDone {
		result.Reasons = append(result.Reasons, fmt.Sprintf("the apply is %s, not done", operation.State))
	}
	for _, block := range frozen.Blocks {
		if state := states.Of(block.ID); state != reconciliation.BlockDone {
			result.Reasons = append(result.Reasons, fmt.Sprintf("block %s is %s, not done", block.ID, state))
		}
	}
	for _, block := range frozen.Blocks {
		if states.Of(block.ID) == reconciliation.BlockUnknown {
			result.Reasons = append(result.Reasons, "block "+block.ID+" has an unresolved unknown outcome")
		}
	}
	if operation.LogFault {
		result.Reasons = append(result.Reasons, "the operation has a latched required-log fault")
	}
	if held.finish != "" {
		result.Reasons = append(result.Reasons, "the "+string(operation.Verb)+"'s finalization is owed at read time, or a later apply had not registered; "+held.finish+" finishes it without effects, and over a changed input then also plans the change")
	}
	if held.unreadable {
		result.Reasons = append(result.Reasons, "the applied lineage could not be read")
	}
	for _, cluster := range slices.Sorted(maps.Keys(held.signOns)) {
		switch state := held.signOns[cluster]; state {
		case SignOnSuspended, SignOnResuming:
			result.Reasons = append(result.Reasons, "the sign-on of cluster "+cluster+" is "+state+"; "+signOnCommand(false, contextName, cluster)+" restores it")
		case SignOnSuspending:
			result.Reasons = append(result.Reasons, "the sign-on of cluster "+cluster+" is suspending; "+signOnCommand(true, contextName, cluster)+" finishes the suspension, and "+signOnCommand(false, contextName, cluster)+" then restores it")
		case SignOnActive:
		default:
			result.Reasons = append(result.Reasons, "the sign-on of cluster "+cluster+" is unknown: its suspension record cannot be read")
		}
	}
	if operation.Verb == reconciliation.Apply && drift != "" {
		reason := "the selected input is not the revision " + operation.Revision + " the apply froze"
		if drift == driftBytes {
			reason = "the selected input's bytes are not the ones revision " + operation.Revision + " froze"
		}
		result.Reasons = append(result.Reasons, reason+"; "+contextCommand(contextName, "diff")+" names what changed")
	}
	result.Ready = len(result.Reasons) == 0
	return result
}
