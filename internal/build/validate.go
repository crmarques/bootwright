package build

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

// Validate gives the stage of input.Load that asks each implementation about its objects (INPUT-8). Such a call is
// pure: it gets no secret, no login and no record (CALLS-2).
func Validate(ctx context.Context, place *call.Place) input.Stage {
	return func(m *input.Model) fail.List {
		t := &try{Builder: &Builder{Settings: Settings{Calls: place}}, source: &source{model: m}, Unit: &plan.Unit{}}
		var all []service
		for _, o := range m.Objects() {
			all = append(all, t.services(o)...)
		}
		found, notes := make([]fail.List, len(all)), make([]fail.List, len(all))
		err := parallel.Each(ctx, len(all), func(ctx context.Context, i int) error {
			c := all[i].request("validate", nil)
			noted(c, func(e *fail.Error) { notes[i] = append(notes[i], e) })
			result, err := place.Run(ctx, c)
			if err != nil {
				found[i] = about(all[i].object.ID(), err)
				return nil
			}
			found[i] = result.Findings
			return nil
		})
		if err != nil {
			return fail.All(caused(ctx, err))
		}
		m.Notes = append(m.Notes, slices.Concat(notes...)...)
		var findings fail.List
		seen := map[string]bool{}
		for _, list := range found {
			for _, e := range list {
				if o := plan.Object(m, e.Object); o != nil && e.Path != "" {
					e = o.Wrong(e.Path, e.Code, "%s", e.Message)
				}
				// Several machines can have the same system or provider.
				if text := e.Error(); !seen[text] {
					seen[text] = true
					findings = append(findings, e)
				}
			}
		}
		return findings
	}
}
