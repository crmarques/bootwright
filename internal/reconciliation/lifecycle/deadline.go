package lifecycle

import (
	"strconv"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Bound struct {
	Work, Grace time.Duration
	Ceiling     time.Duration
	Count       int
	Unit        string
	Each        time.Duration
	Uncapped    bool
}

func (b Bound) Deadline() time.Duration { return b.Work + b.Grace }

var planDeadlineExceeded = diagnostics.Stop{Code: "plan.deadline-exceeded", Level: diagnostics.LevelContext, Certainty: diagnostics.CertaintyNone,
	Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryChangeInput,
	Meaning: "a block's run deadline, derived from its frozen budgets, is past the ceiling its family holds deadlines to, so nothing was registered",
	Remedy:  "declare fewer of the items the message counts for that block, then repeat the command",
	Exits:   []diagnostics.Exit{{Kind: diagnostics.ExitChangeInput}, {Kind: diagnostics.ExitRepeat}}}

func admitContribution(implementation string, capability Capability, contribution CapabilityPlan) error {
	if err := refuseUnnamedSecrets(implementation, capability, contribution); err != nil {
		return err
	}
	return admitBounds(capability, contribution.Definitions)
}

func admitBounds(capability Capability, definitions []reconciliation.BlockDefinition) error {
	bounded, ok := capability.(Bounded)
	if !ok {
		return nil
	}
	for _, definition := range definitions {
		bound, err := bounded.RunBound(definition)
		if err != nil {
			return err
		}
		// No input admits a bound with no deadline or, outside an uncapped
		// family, no ceiling: the capability has a defect.
		if bound.Deadline() <= 0 || !bound.Uncapped && bound.Ceiling <= 0 {
			return engineRequestDefect.Fail("the capability of block "+definition.ID+" bounds its run with no deadline or no family ceiling", "")
		}
		if bound.Uncapped || bound.Deadline() <= bound.Ceiling {
			continue
		}
		driven := ""
		if bound.Count > 0 {
			driven = " for " + strconv.Itoa(bound.Count) + " " + bound.Unit + " at " + bound.Each.String() + " each"
		}
		return planDeadlineExceeded.Fail("block "+definition.ID+" needs a run deadline of "+bound.Deadline().String()+driven+
			", past the "+bound.Ceiling.String()+" ceiling of its family", "")
	}
	return nil
}
