package engine

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/plan"
)

func (o *Operation) PlanID() string {
	if o.ContinuedFrom != "" {
		return o.ContinuedFrom
	}
	return o.ID
}

type Changes struct {
	Added     []string `json:"added,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	Protected []string `json:"protected,omitempty"`
}

// Compare preserves the entire prerequisite chain of any unresolved effect.
// A replan cannot silently turn an uncertain write into an unrelated create.
func (s *State) Compare(next *Operation) Changes {
	previous := s.Last
	var changes Changes
	protected := map[string]bool{}
	// Retirement visits consumers first. Walk edges explicitly so the
	// protected closure is independent of execution order.
	needs := map[string][]string{}
	var pending []string
	for _, step := range previous.Plan.Steps {
		needs[step.ID] = step.Needs
		if rec := s.Records[step.ID]; rec.Outcome != "" && rec.Outcome != "done" {
			pending = append(pending, step.ID)
		}
	}
	for len(pending) > 0 {
		n := len(pending) - 1
		id := pending[n]
		pending = pending[:n]
		if !protected[id] {
			protected[id] = true
			pending = append(pending, needs[id]...)
		}
	}
	proposed := map[string]plan.Step{}
	for _, step := range next.Plan.Steps {
		proposed[step.ID] = step
	}
	for _, old := range previous.Plan.Steps {
		step, found := proposed[old.ID]
		delete(proposed, old.ID)
		name, secret := strings.CutPrefix(old.Object, "Secret/")
		if !found {
			changes.Removed = append(changes.Removed, old.ID)
		} else if !reflect.DeepEqual(old, step) || secret && previous.SecretVersions[name] != next.SecretVersions[name] {
			changes.Changed = append(changes.Changed, old.ID)
		} else {
			continue
		}
		if protected[old.ID] {
			changes.Protected = append(changes.Protected, old.ID)
		}
	}
	changes.Added = slices.Sorted(maps.Keys(proposed))
	return changes
}

// PendingPlan selects the only journal a preview or execution may resume.
// A diff asks for the matching apply. Reject a conflicting scope before
// fetching inputs, observing native resources or accepting a replacement.
func (s *State) PendingPlan(command, scope, replan string) (*Operation, error) {
	old := s.Last
	if old == nil || old.Complete {
		if replan != "" {
			return nil, errors.New("apply.replan-required: no matching unfinished plan")
		}
		return nil, nil
	}
	if old.Command != command || old.Scope != scope {
		return nil, errors.New("apply.replan-required: use the original command and scope")
	}
	if replan != "" && replan != old.PlanID() {
		return nil, errors.New("apply.replan-required: name the original unfinished plan")
	}
	return old, nil
}

// Supersedable names the unfinished operation that an explicit removal with
// another scope replaces, or the unfinished machine discover that an apply or
// a removal replaces (MACHINES-58). The same command and scope continues
// instead.
func (s *State) Supersedable(command, scope string) *Operation {
	old := s.Last
	if old == nil || old.Complete || old.Command == command && old.Scope == scope {
		return nil
	}
	if command == "forget" || command == "destroy" && (old.Command == "apply" || old.Command == "discover") || command == "apply" && old.Command == "discover" {
		return old
	}
	return nil
}

// Supersede admits a removal only when it takes over every unresolved
// record, so no partial attempt is left without an operation that owns it.
func (s *State) Supersede(next *Operation) error {
	old := s.Supersedable(next.Command, next.Scope)
	if old == nil || old.ID != next.Supersedes || next.ContinuedFrom != "" || next.ReplannedFrom != "" {
		return errors.New("apply.replan-required: the superseded operation is no longer the unfinished one")
	}
	covered := map[string]bool{}
	for _, step := range next.Plan.Steps {
		covered[step.ID] = true
		for _, id := range step.RetireWith {
			covered[id] = true
		}
	}
	missed := &Uncovered{Operation: old.ID}
	for id, rec := range s.Records {
		// A failed inventory boot proved its worker stopped and holds no effect.
		if rec.Outcome != "" && rec.Outcome != "done" && !covered[id] && !(rec.Action == "inventory" && rec.Outcome == "failed") {
			object := rec.Object
			if object == "" {
				object = id
			}
			missed.Steps, missed.Objects = append(missed.Steps, id), append(missed.Objects, object)
		}
	}
	if len(missed.Steps) > 0 {
		slices.Sort(missed.Steps)
		slices.Sort(missed.Objects)
		missed.Objects = slices.Compact(missed.Objects)
		return missed
	}
	return nil
}

// Uncovered names the unresolved records of the superseded operation that a
// removal left out, and the objects that own them (DESTROY-58).
type Uncovered struct {
	Operation string
	Steps     []string
	Objects   []string
}

func (u *Uncovered) Error() string {
	return fmt.Sprintf("apply.replan-required: select every unfinished step of %s (%s)", u.Operation, strings.Join(u.Steps, ", "))
}

func (s *State) checkPlan(next *Operation) error {
	if next.Supersedes != "" {
		return s.Supersede(next)
	}
	old, err := s.PendingPlan(next.Command, next.Scope, next.ReplannedFrom)
	if err != nil {
		return err
	}
	if old == nil {
		if next.ContinuedFrom != "" {
			return errors.New("apply.replan-required: no matching unfinished plan")
		}
		return nil
	}
	if next.ReplannedFrom != "" && next.ContinuedFrom == "" && next.ID != old.ID {
		if len(s.Compare(next).Protected) > 0 {
			return errors.New("apply.pending-object: protected attempt or prerequisite changed")
		}
		return nil
	}
	if next.ID != old.ID && next.ContinuedFrom != old.PlanID() || old.Commit != next.Commit || !maps.Equal(old.Commits, next.Commits) || !rebound(old, next) || !maps.Equal(old.ReleaseRebuild, next.ReleaseRebuild) || !maps.Equal(old.Tools, next.Tools) || !reflect.DeepEqual(old.Plan, next.Plan) {
		return errors.New("apply.pending-object: continuation must use the pinned plan")
	}
	return nil
}

// APPLY-26: a continuation keeps every pin and every recorded rebind. Only
// a newly recorded rebind of a Secret step of the plan moves one pin.
func rebound(old, next *Operation) bool {
	kept := func(o *Operation) []Rebind {
		return slices.DeleteFunc(slices.Clone(o.Rebound), func(r Rebind) bool { return r.Step != "" })
	}
	before, after := kept(old), kept(next)
	if len(after) < len(before) || !slices.Equal(before, after[:len(before)]) || len(old.SecretVersions) != len(next.SecretVersions) {
		return false
	}
	moved := map[string]Rebind{}
	for _, r := range after[len(before):] {
		_, repeated := moved[r.Secret]
		if repeated || next.Plan == nil || r.Previous == "" || r.Next == "" || r.Previous == r.Next || old.SecretVersions[r.Secret] != r.Previous || !slices.ContainsFunc(next.Plan.Steps, func(s plan.Step) bool { return s.Object == "Secret/"+r.Secret }) {
			return false
		}
		moved[r.Secret] = r
	}
	for name, pin := range old.SecretVersions {
		now, found := next.SecretVersions[name]
		if r, ok := moved[name]; ok {
			pin = r.Next
		}
		if !found || now != pin {
			return false
		}
	}
	return true
}
