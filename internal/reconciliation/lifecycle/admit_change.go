package lifecycle

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type changeFlow string

const (
	changeAdditive     changeFlow = "additive"
	changeRestoring    changeFlow = "restoring"
	changePrepared     changeFlow = "prepared"
	changeContinuation changeFlow = "continuation"
	changeUpdate       changeFlow = "update"
)

type changeClaim string

const (
	claimAdd         changeClaim = "add"
	claimInert       changeClaim = "inert"
	claimRecreate    changeClaim = "recreate"
	claimKeepFrozen  changeClaim = "keep-frozen"
	claimMergedEdges changeClaim = "merged-edges"
	claimTakenBack   changeClaim = "taken-back"
	claimUpdate      changeClaim = "update"
)

var changeClaims = []changeClaim{claimAdd, claimInert, claimRecreate, claimKeepFrozen, claimMergedEdges, claimTakenBack, claimUpdate}

type changeOwnership struct {
	states     reconciliation.BlockStates
	restorable []string
	claimed    []AddedObject
}

func (o changeOwnership) started(block string) bool {
	return o.states.Of(block) != reconciliation.BlockPending
}

type changeAdmission struct {
	claims    map[string]changeClaim
	frozen    []reconciliation.BlockChange
	unclaimed []reconciliation.BlockChange
	field     string
}

func (a changeAdmission) claimsAny(claim changeClaim) bool {
	for _, held := range a.claims {
		if held == claim {
			return true
		}
	}
	return false
}

func admitChange(lineage reconciliation.Plan, owned changeOwnership, fresh reconciliation.Plan, fields desiredstate.FieldDelta, flow changeFlow) changeAdmission {
	admission := changeAdmission{claims: map[string]changeClaim{}}
	for _, change := range reconciliation.Compare(lineage, fresh) {
		if flow == changeUpdate {
			admission.update(change)
			continue
		}
		if change.Change == reconciliation.Same {
			continue
		}
		claim, claimed := claimFor(change, owned, flow)
		if !claimed {
			admission.unclaimed = append(admission.unclaimed, change)
			continue
		}
		admission.claims[change.Block] = claim
		if claim == claimKeepFrozen {
			admission.frozen = append(admission.frozen, change)
		}
	}
	if flow == changeAdditive {
		admission.field = unclaimedField(fields, owned.claimed)
	}
	if flow == changeRestoring {
		for _, id := range owned.restorable {
			_, held := lineage.Block(id)
			if _, declared := fresh.Block(id); !held && !declared {
				admission.claims[id] = claimTakenBack
			}
		}
	}
	return admission
}

// inertField names the schema declaration for a changed leaf. A whole object,
// an unkeyed list, and an opaque value each lack a leaf declaration.
func inertField(declared []api.ClassifiedField, kind api.Kind, field desiredstate.FieldChange) (api.FieldRule, bool) {
	if field.Action == desiredstate.DeltaOpaque {
		return api.FieldRule{}, false
	}
	path := field.Path
	if field.Member.Key != "" {
		path = slices.Clone(path)
		path[field.Member.PathIndex] = api.ElementSegment
	}
	for _, candidate := range declared {
		if candidate.Class == api.FieldInert && candidate.Kind == kind &&
			candidate.MemberKey == field.Member.Key && slices.Equal(candidate.Path, path) {
			return candidate.Rule, true
		}
	}
	return api.FieldRule{}, false
}

func inertFields(deltas ...desiredstate.FieldDelta) bool {
	declared := api.ClassifiedFields()
	for _, delta := range deltas {
		if delta.Overflow {
			return false
		}
		for _, object := range delta.Objects {
			if object.Action != desiredstate.DeltaReplace || len(object.Fields) == 0 {
				return false
			}
			for _, field := range object.Fields {
				if _, inert := inertField(declared, object.Kind, field); !inert {
					return false
				}
			}
		}
	}
	return true
}

func admitInert(held, fresh reconciliation.Plan) changeClaim {
	left, err := withoutColumns(held).Digest()
	if err != nil {
		return ""
	}
	right, err := withoutColumns(fresh).Digest()
	if err != nil || left != right {
		return ""
	}
	return claimInert
}

func withoutColumns(plan reconciliation.Plan) reconciliation.Plan {
	plan.Blocks = slices.Clone(plan.Blocks)
	for index := range plan.Blocks {
		plan.Blocks[index].Hosts = nil
	}
	return plan
}

func (a *changeAdmission) update(change reconciliation.BlockChange) {
	placesOnly := change.Change == reconciliation.Changed && !change.Request &&
		!slices.ContainsFunc(change.Edges, func(edge reconciliation.EdgeChange) bool { return len(edge.Added) != 0 })
	switch {
	case change.Change == reconciliation.Removed:
	case change.Change == reconciliation.Same || placesOnly:
		a.claims[change.Block] = claimUpdate
	default:
		a.unclaimed = append(a.unclaimed, change)
	}
}

func (a changeAdmission) released() []string {
	var ids []string
	for id, claim := range a.claims {
		if claim == claimTakenBack {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func claimFor(change reconciliation.BlockChange, owned changeOwnership, flow changeFlow) (changeClaim, bool) {
	switch {
	case change.Change == reconciliation.Added && (flow == changeAdditive || flow == changePrepared):
		return claimAdd, true
	case change.Change == reconciliation.Added && flow == changeRestoring && slices.Contains(owned.restorable, change.Block):
		return claimRecreate, true
	case change.Change != reconciliation.Changed || change.Request:
		return "", false
	case flow == changeContinuation:
		return claimMergedEdges, mergeable(change, owned)
	case flow != changeContinuation && owned.started(change.Block) && !slices.ContainsFunc(change.WaitsFor(), func(id string) bool { return !owned.started(id) }):
		return claimKeepFrozen, true
	}
	return "", false
}

func mergeable(change reconciliation.BlockChange, owned changeOwnership) bool {
	for _, edge := range change.Edges {
		switch {
		case edge.Kind != reconciliation.EdgeDependency:
			return false
		case !owned.started(change.Block):
		case slices.ContainsFunc(edge.Added, func(id string) bool { return owned.states.Of(id) != reconciliation.BlockDone }):
			return false
		}
	}
	return true
}

func unclaimedField(delta desiredstate.FieldDelta, claimed []AddedObject) string {
	if delta.Overflow {
		return "the change list past its bound"
	}
	claims := func(object desiredstate.ObjectDelta, path []string) bool { return claimsPath(claimed, object, path) }
	for _, object := range delta.Objects {
		switch object.Action {
		case desiredstate.DeltaAdd:
			if !claims(object, nil) {
				return object.Identity()
			}
		case desiredstate.DeltaReplace:
			if len(object.Fields) == 0 {
				return object.Identity()
			}
			for _, field := range object.Fields {
				if field.Action != desiredstate.DeltaAdd || !claims(object, field.Path) {
					return object.Identity() + " " + field.String()
				}
			}
		default:
			return object.Identity()
		}
	}
	return ""
}

func claimsPath(claimed []AddedObject, object desiredstate.ObjectDelta, path []string) bool {
	return slices.ContainsFunc(claimed, func(claim AddedObject) bool {
		if claim.Kind != string(object.Kind) || claim.Name != object.Name {
			return false
		}
		if path == nil {
			return claim.Paths == nil
		}
		return slices.ContainsFunc(claim.Paths, func(claimed []string) bool { return slices.Equal(claimed, path) })
	})
}

type narrowedEdit struct {
	edits   []string
	kept    []string
	touched []string
}

func narrowEdit(delta desiredstate.FieldDelta, claimed []AddedObject) narrowedEdit {
	var narrowed narrowedEdit
	if delta.Overflow {
		return narrowed
	}
	unclaimed := func(object desiredstate.ObjectDelta, action, target string) {
		narrowed.edits = append(narrowed.edits, inputEdit(action, target))
		narrowed.touched = append(narrowed.touched, object.Identity())
	}
	for _, object := range delta.Objects {
		switch {
		case object.Action == desiredstate.DeltaAdd && claimsPath(claimed, object, nil):
			narrowed.kept = append(narrowed.kept, object.Identity())
		case object.Action == desiredstate.DeltaAdd:
			unclaimed(object, inputRemove, object.Identity())
		case object.Action == desiredstate.DeltaRemove:
			unclaimed(object, inputRestore, object.Identity())
		case object.Action != desiredstate.DeltaReplace || len(object.Fields) == 0:
			unclaimed(object, inputRevert, object.Identity())
		default:
			for _, field := range object.Fields {
				target := object.Identity() + " " + field.String()
				switch {
				case field.Action == desiredstate.DeltaAdd && claimsPath(claimed, object, field.Path):
					narrowed.kept = append(narrowed.kept, target)
				case field.Action == desiredstate.DeltaAdd:
					unclaimed(object, inputRemove, target)
				case field.Action == desiredstate.DeltaRemove:
					unclaimed(object, inputRestore, target)
				default:
					unclaimed(object, inputRevert, target)
				}
			}
		}
	}
	return narrowed
}

func (n narrowedEdit) admits(change changeAdmission) bool {
	if len(n.edits) == 0 || len(n.kept) == 0 {
		return false
	}
	return !slices.ContainsFunc(change.unclaimed, func(block reconciliation.BlockChange) bool {
		return !slices.Contains(n.touched, block.Kind+"/"+block.Object)
	})
}

func (a changeAdmission) warnings() []diagnostics.Diagnostic {
	var warnings []diagnostics.Diagnostic
	for _, change := range a.frozen {
		var moved []string
		for _, edge := range change.Edges {
			for _, id := range edge.Added {
				moved = append(moved, string(edge.Kind)+" "+id+" added")
			}
			for _, id := range edge.Removed {
				moved = append(moved, string(edge.Kind)+" "+id+" removed")
			}
		}
		why := "its edges reorder"
		if len(moved) != 0 {
			why = strings.Join(moved, ", ")
		}
		warnings = append(warnings, warned(applyEdgesKeptFrozen,
			"this executable orders the started step "+change.Block+" differently ("+why+"); it keeps the edges its apply froze",
			"none needed: the step is not run again; to take the new order, take the step back with destroy and apply again"))
	}
	return warnings
}
