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

// Recorded gives an object that a person applied in a step, as the record has it.
func Recorded(s *definition.Step, cluster string, ref kube.Ref, uid string) store.Object {
	return recorded(s, cluster, ref, kube.Object{"metadata": map[string]any{"uid": uid}})
}

// Unlisted gives the first object of a step that the record does not name for this step, or nil.
func (r *Run) Unlisted(ctx context.Context, k Keeper) (*store.Object, error) {
	t, err := r.start(ctx, k)
	if err != nil {
		return nil, err
	}
	for _, s := range r.Addon.Flow {
		for _, one := range t.wanted[s.Name] {
			if slices.ContainsFunc(t.objects, func(o store.Object) bool { return o.Step == s.Name && same(o, one) }) {
				continue
			}
			if s.Secrets != nil && one.Kind == "Namespace" { // one of others can hold the Secrets of a step
				if live, err := r.get(ctx, one); err != nil {
					return nil, err
				} else if !hasMark(live, r.Mark) {
					continue
				}
			}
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
		live, err := r.get(ctx, o)
		if err != nil {
			return nil, err
		}
		if !hasMark(live, r.Mark) {
			all = append(all, o)
		}
	}
	return all, nil
}
