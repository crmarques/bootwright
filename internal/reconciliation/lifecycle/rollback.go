package lifecycle

import (
	"fmt"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const RollbackAuthorization = "rollback="

func IsRollbackAuthorization(token string) bool {
	return token == strings.TrimSuffix(RollbackAuthorization, "=") || strings.HasPrefix(token, RollbackAuthorization)
}

func ParseRollbacks(tokens []string) ([]string, error) {
	var machines []string
	for _, token := range tokens {
		if !IsRollbackAuthorization(token) {
			continue
		}
		machine, _ := strings.CutPrefix(token, RollbackAuthorization)
		switch {
		case machine == "" || !strings.HasPrefix(token, RollbackAuthorization):
			return nil, fmt.Errorf("--authorize %s must be rollback=<machine>", token)
		case !api.ValidLexical("name", machine):
			return nil, fmt.Errorf("--authorize %s: %q is not a Machine name; use the Machine's metadata.name, a lowercase DNS label", token, machine)
		case slices.Contains(machines, machine):
			return nil, fmt.Errorf("--authorize rollback=%s names Machine %s more than once; name it once", machine, machine)
		}
		machines = append(machines, machine)
	}
	slices.Sort(machines)
	return machines, nil
}

func RollbackAuthorized(execution Execution, machine string) bool {
	return slices.Contains(execution.Rollback, machine)
}

func (s engine) refuseRollbacks(contextName string, plan reconciliation.Plan, unattended bool) error {
	for _, machine := range s.command.rollback {
		adopted := slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool {
			adopter, ok := s.capabilityOf(block).(Adopter)
			return ok && slices.Contains(adopter.Adopts(block), machine)
		})
		if !adopted {
			return authorizeUnneeded.Fail(
				"--authorize rollback="+machine+" names Machine/"+machine+", which no step of this apply records provided-host settings on, so there is no record to adopt",
				"repeat "+contextCommand(contextName, string(reconciliation.Apply))+" without --authorize rollback="+machine)
		}
		if unattended {
			return authorizeRelaxationUnattended.Fail(
				"an unattended apply cannot adopt another apply's provided-host records on Machine/"+machine+", because --authorize rollback="+machine+" takes a confirmation an operator answers",
				"run "+contextCommand(contextName, string(reconciliation.Apply), "--authorize", "rollback="+machine)+" in a terminal without --yes, and confirm its plan")
		}
	}
	return nil
}

func (s engine) rollbackFor(verb reconciliation.Verb, resolution int) []string {
	if verb != reconciliation.Apply || resolution != 0 {
		return nil
	}
	return slices.Clone(s.command.rollback)
}
