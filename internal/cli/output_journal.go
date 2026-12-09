package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type historyInvocation struct {
	Sequence       int                    `json:"sequence"`
	Verb           string                 `json:"verb"`
	Phase          string                 `json:"phase,omitempty"`
	Actor          historyActor           `json:"actor"`
	Build          string                 `json:"build"`
	Confirmation   string                 `json:"confirmation"`
	Floor          string                 `json:"floor,omitempty"`
	Stages         []string               `json:"stages,omitempty"`
	Until          string                 `json:"until,omitempty"`
	Clusters       []string               `json:"clusters,omitempty"`
	Machines       []string               `json:"machines,omitempty"`
	Preparation    *historyPreparation    `json:"preparation,omitempty"`
	Authorizations []historyAuthorization `json:"authorizations,omitempty"`
	Outcome        string                 `json:"outcome"`
	Started        string                 `json:"started"`
	Finished       string                 `json:"finished,omitempty"`
	Operations     []string               `json:"operations"`
}

type historyActor struct {
	UID   uint32 `json:"uid"`
	Login string `json:"login"`
}

type historyAuthorization struct {
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

type historyPreparation struct {
	Command              string   `json:"command"`
	Targets              []string `json:"targets"`
	PreparePrerequisites bool     `json:"preparePrerequisites"`
}

const interruptedOutcome = "interrupted"

func presentInvocation(source lifecycle.HistoryInvocation, text inspectionStrings) historyInvocation {
	receipt := source.Receipt
	admitted, scope := receipt.Admission, receipt.Admission.Scope
	result := historyInvocation{Sequence: receipt.Sequence, Verb: text.line(admitted.Verb), Phase: text.line(admitted.Phase),
		Actor: historyActor{UID: admitted.Actor.UID, Login: text.line(admitted.Actor.Login)}, Build: text.line(operationstore.BuildIdentity(receipt.Build)),
		Confirmation: text.line(admitted.Confirmation), Floor: text.line(string(scope.Floor)), Until: text.line(scope.Until),
		Clusters: text.lines(scope.Clusters), Machines: text.lines(scope.Machines), Outcome: text.line(receipt.Outcome.String()),
		Started: text.line(receipt.AdmittedAt), Operations: text.lines(source.Operations)}
	if receipt.Interrupted {
		result.Outcome = interruptedOutcome
	}
	if len(scope.Stages) != 0 {
		result.Stages = text.lines(scope.Stages.Names())
	}
	if p := scope.Preparation; p != nil {
		result.Preparation = &historyPreparation{Command: text.line(p.Command), Targets: text.lines(p.Targets), PreparePrerequisites: p.PreparePrerequisites}
	}
	for _, authorization := range admitted.Authorization {
		result.Authorizations = append(result.Authorizations, historyAuthorization{Kind: text.line(authorization.Kind), Target: text.line(authorization.Target)})
	}
	if receipt.Outcome != operationstore.InvocationOpen {
		result.Finished = text.line(receipt.FinishedAt)
	}
	return result
}

func invocationReference(sequence, horizon int) string {
	switch {
	case sequence == 0:
		return ""
	case sequence < horizon:
		return fmt.Sprintf(" (command #%d, compacted)", sequence)
	}
	return fmt.Sprintf(" (command #%d)", sequence)
}

func displayInvocations(text *display, invocations []historyInvocation, horizon int) {
	text.section("Command journal")
	if horizon > 1 {
		text.lines([]string{fmt.Sprintf("Commands from #%d are retained; earlier ones are compacted.", horizon)})
	}
	if len(invocations) == 0 {
		text.lines([]string{"No journalled commands are available."})
	}
	for _, invocation := range invocations {
		verb := invocation.Verb
		if p := invocation.Preparation; p != nil {
			verb = p.Command
		}
		if invocation.Phase != "" {
			verb += " " + invocation.Phase
		}
		actor := invocation.Actor.Login + " (uid " + strconv.FormatUint(uint64(invocation.Actor.UID), 10) + ")"
		text.lines([]string{fmt.Sprintf("#%d  %s  %s  by %s", invocation.Sequence, verb, invocation.Outcome, actor)})
		text.fields(invocationFields(invocation)...)
	}
}

func invocationFields(invocation historyInvocation) []field {
	authorizations := make([]string, 0, len(invocation.Authorizations))
	for _, authorization := range invocation.Authorizations {
		authorizations = append(authorizations, strings.TrimSuffix(authorization.Kind+":"+authorization.Target, ":"))
	}
	var targets string
	if p := invocation.Preparation; p != nil {
		targets = strings.Join(p.Targets, ", ")
	}
	fields := []field{{Label: "Started", Value: invocation.Started}, {Label: "Build", Value: invocation.Build},
		{Label: "Confirmation", Value: invocation.Confirmation}, {Label: "Operations", Value: displayValue(strings.Join(invocation.Operations, ", "))}}
	for _, optional := range []field{
		{Label: "Finished", Value: invocation.Finished},
		{Label: "Floor", Value: invocation.Floor},
		{Label: "Stages", Value: strings.Join(invocation.Stages, ", ")},
		{Label: "Until", Value: invocation.Until},
		{Label: "Clusters", Value: strings.Join(invocation.Clusters, ", ")},
		{Label: "Machines", Value: strings.Join(invocation.Machines, ", ")},
		{Label: "Targets", Value: targets},
		{Label: "Authorizations", Value: strings.Join(authorizations, ", ")},
	} {
		if optional.Value != "" {
			fields = append(fields, optional)
		}
	}
	return fields
}
