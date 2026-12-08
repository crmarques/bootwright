package lifecycle

import (
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type boundedCapability struct {
	Capability
	bound Bound
}

func (c boundedCapability) RunBound(reconciliation.BlockDefinition) (Bound, error) {
	return c.bound, nil
}

// A block whose derived deadline is past its family's ceiling refuses at plan
// time with the engine stop, naming the deadline, the count and unit that
// drove it, and the ceiling; one at the ceiling is admitted, and nothing is
// clamped to fit.
func TestAPlanPastItsFamilysCeilingRefusesNamingCountAndCeiling(t *testing.T) {
	definitions := []reconciliation.BlockDefinition{{ID: "mirror-images-lab"}}
	at := Bound{Work: 15*time.Minute + 17*20*time.Minute + 5*time.Minute, Ceiling: MaxDeadline, Count: 17, Unit: "images", Each: 20 * time.Minute}
	if err := admitBounds(boundedCapability{bound: at}, definitions); err != nil {
		t.Fatalf("a deadline at its ceiling refused: %v", err)
	}
	past := Bound{Work: 15*time.Minute + 64*20*time.Minute, Ceiling: MaxDeadline, Count: 64, Unit: "images", Each: 20 * time.Minute}
	err := admitBounds(boundedCapability{bound: past}, definitions)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "plan.deadline-exceeded" || reported[0].Cause != diagnostics.CauseInput {
		t.Fatalf("refusal = %+v", reported)
	}
	for _, named := range []string{"mirror-images-lab", "21h35m0s", "64 images at 20m0s each", "6h0m0s ceiling"} {
		if !strings.Contains(reported[0].Message, named) {
			t.Errorf("the refusal %q does not name %q", reported[0].Message, named)
		}
	}
	graced := Bound{Work: MaxDeadline - time.Minute, Grace: 2 * time.Minute, Ceiling: MaxDeadline}
	if admitBounds(boundedCapability{bound: graced}, definitions) == nil {
		t.Fatal("a declared grace was not counted against the ceiling")
	}
	if err := admitBounds(struct{ Capability }{}, definitions); err != nil {
		t.Fatalf("a capability that declares no bound refused: %v", err)
	}
}

// A bound that names no ceiling is refused rather than read as unbounded; only
// a family an owner decision leaves uncapped declares so.
func TestABoundWithoutACeilingRefusesUnlessItsFamilyIsUncapped(t *testing.T) {
	definitions := []reconciliation.BlockDefinition{{ID: "cluster-install-lab"}}
	if err := admitBounds(boundedCapability{bound: Bound{Work: 30 * time.Hour, Uncapped: true}}, definitions); err != nil {
		t.Fatalf("an uncapped family's bound refused: %v", err)
	}
}

// A capability that declares no ceiling, or no deadline at all, has a defect:
// no input the operator could change would admit it, so the refusal is the
// engine's defect stop, never the input stop that asks for fewer items.
func TestABoundMissingItsCeilingOrDeadlineIsADefect(t *testing.T) {
	definitions := []reconciliation.BlockDefinition{{ID: "cluster-install-lab"}}
	for name, bound := range map[string]Bound{
		"no ceiling":                  {Work: time.Hour},
		"no deadline and no ceiling":  {},
		"no deadline under a ceiling": {Ceiling: MaxDeadline},
		"an uncapped empty bound":     {Uncapped: true},
	} {
		reported := diagnostics.Of(admitBounds(boundedCapability{bound: bound}, definitions))
		if len(reported) != 1 || reported[0].Code != engineRequestDefect.Code || !strings.Contains(reported[0].Message, "cluster-install-lab") {
			t.Errorf("%s: refusal = %+v, want %s naming the block", name, reported, engineRequestDefect.Code)
		}
	}
}
