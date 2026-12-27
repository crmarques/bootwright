package build

import (
	"context"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
)

// moved refuses the work on a group when a workload that Git owns may not be on the primary any more, before the first
// effect: a second one beside it could destroy its data (GROUPS-11). So the runs that name the group and the engines of its
// members do not start, and everything else goes on. It looks only on the primary, so it cannot follow a workload yet.
func (t *try) moved(ctx context.Context) error {
	groups := t.Groups(t.model)
	for _, run := range t.model.Runs {
		r, _ := t.record(run.ID())
		primary := run.Primary()
		if groups[run.Target.ID()] == "" || r.HandedOver.IsZero() {
			continue
		}
		was, _, _ := strings.Cut(r.Uses[run.Target.ID()], " of ")
		e := fail.New("groups.primary", "%s was handed over to Git on KubernetesCluster/%s, and `primaryRef` of %s names `%s` now.", run.ID(), was, run.Target.ID(), primary.Name)
		e.Next = "Find the member on which it is. Bootwright only goes on when this is the primary, and has been since the hand-over."
		if was == primary.Name {
			engine := engineOn(t.model, primary)
			if _, there := t.record(engine.ID); there { // or it went away with the cluster
				found, err := t.try(t.source, engine).readEngine(ctx)
				if err == nil && found.Answer == "unknown" {
					err = notPresent(found)
				}
				if err != nil {
					return err
				}
				if has, _ := found.Outputs["group"].([]any); len(has) > 0 {
					continue
				}
			}
			e.Message = "The engine of " + primary.ID() + " does not have the root of " + run.Target.ID() + ", and " + run.ID() + " was handed over to Git there."
		}
		return e
	}
	return nil
}

// asks gives what moved calls for a unit: the primary of each group, and its engine.
func asks(m *input.Model, u *plan.Unit) (called []*input.Object) {
	groups := u.Groups(m)
	for _, run := range m.Runs {
		if groups[run.Target.ID()] != "" {
			called = append(called, run.Primary(), engineOn(m, run.Primary()).Object)
		}
	}
	return called
}

// engineOn gives the engine of a cluster, or nil.
func engineOn(m *input.Model, cluster *input.Object) *plan.Unit {
	for _, o := range m.Objects("GitOpsEngine") {
		if u := plan.Find(m, input.UnitID(o, cluster)); u != nil {
			return u
		}
	}
	return nil
}
