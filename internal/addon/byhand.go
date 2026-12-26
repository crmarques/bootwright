package addon

import (
	"context"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
)

// This file is what the package `runbook` needs to say how a person does a run, and what `context take` needs to record
// it. Only Unlisted and Unmarked contact something.

// Limit is how long a step may take.
func Limit(s *definition.Step) time.Duration { return limit(s) }

// Call makes the call of the program of a step. It gives false for `read` when the program has none.
func (r *Run) Call(s *definition.Step, operation string) (Program, bool) {
	return r.program(context.Background(), s, operation), operation == "program" || r.offers(s, operation)
}

// Placed is a Secret that a step writes. An empty Type means `Opaque`.
type Placed struct {
	definition.PlacedSecret
	Type string
}

// Place gives the Secrets of a step.
func (r *Run) Place(s *definition.Step) (all []Placed) {
	for _, p := range r.toPlace(s) {
		one := Placed{PlacedSecret: p}
		if p.Key == "" {
			one.Type = kubernetesTypes[r.secretType(p)]
		}
		all = append(all, one)
	}
	return all
}

// Given gives the outputs of the add-on that are no secret. outputs has those of its programs, by step.
func (r *Run) Given(outputs map[string]map[string]any) map[string]any { return r.given(outputs) }

// Recorded gives an object that a person applied in a step, as the record has it.
func Recorded(s *definition.Step, ref kube.Ref, uid string) store.Object {
	return recorded(s, ref, kube.Object{"metadata": map[string]any{"uid": uid}})
}

// Unlisted gives the first object of a step that the record does not name for this step, or nil.
func (r *Run) Unlisted(ctx context.Context, k Keeper) (*store.Object, error) {
	t, err := r.start(ctx, k)
	if err != nil {
		return nil, err
	}
	for _, s := range r.Addon.Flow {
		for _, ref := range t.wanted[s.Name] {
			if slices.ContainsFunc(t.objects, func(o store.Object) bool { return o.Step == s.Name && refOf(o).Same(ref) }) {
				continue
			}
			if s.Secrets != nil && ref.Kind == "Namespace" { // one of others can hold the Secrets of a step
				if live, err := r.get(ctx, ref); err != nil {
					return nil, err
				} else if !hasMark(live, r.Mark) {
					continue
				}
			}
			one := recorded(s, ref, nil)
			return &one, nil
		}
	}
	return nil, nil
}

// Unmarked gives each recorded object that does not have the mark of the run. One that the cluster or a product makes
// never has it, and is left out.
func (r *Run) Unmarked(ctx context.Context) (all []store.Object, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for _, o := range r.Last.Objects {
		if o.Existing || r.fromRun(o) {
			continue
		}
		live, err := r.get(ctx, refOf(o))
		if err != nil {
			return nil, err
		}
		if !hasMark(live, r.Mark) {
			all = append(all, o)
		}
	}
	return all, nil
}
