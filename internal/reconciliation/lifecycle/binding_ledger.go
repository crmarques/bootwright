package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// bindingLedger is every Secret binding set a transition reads, derived only by ledger.
type bindingLedger struct {
	Reopen   []string
	Strict   []string
	Lenient  []string
	Recorded []string
	Release  []string
	base     string
	steps    map[string]string
}

// ledger reads nothing; created is the binding a fresh apply's bind issued.
func (s Service) ledger(t operationPlan, created string) bindingLedger {
	held := bindingLedger{Release: t.release, Lenient: s.lenient(t)}
	switch {
	case t.verb == reconciliation.Destroy:
		held.base, held.steps = t.presents.lineage, t.presents.steps
		held.Reopen = s.presented(t)
		held.Recorded = t.recorded(held.Reopen...)
		held.Strict = slices.Clone(held.Reopen)
	case t.restoring():
		held.base = created
		if !t.fresh {
			held.base = ownBinding(t.operation)
		}
		held.steps = map[string]string{}
		for _, block := range t.keptSteps() {
			held.steps[block.ID] = t.presents.of(block.ID)
		}
		held.Reopen = joinBindings(t.presents.bindings(), held.base)
		held.Recorded = t.recorded(created)
		held.Strict = t.presents.bindings()
		if !t.fresh {
			held.Strict = slices.Sorted(slices.Values(held.Reopen))
		}
	case t.fresh:
		held.base = created
		held.Recorded = joinBindings([]string{}, created)
		held.Reopen = joinBindings(nil, created)
		held.Strict = joinBindings(nil, t.reopen)
	default:
		held.base = firstBinding(t.operation.Bindings)
		held.Recorded, held.Reopen = joinBindings([]string{}, held.base), joinBindings(nil, held.base)
		held.Strict = joinBindings(nil, held.base)
	}
	if t.noop || t.finalize || t.unclaimed {
		held.Strict = nil
	}
	return held
}

func (l bindingLedger) released() []string {
	return joinBindings(slices.Clone(l.Release), l.Recorded...)
}
