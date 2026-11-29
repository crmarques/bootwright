package lifecycle

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxUpdateChanges = 256

type UpdateChange struct {
	Side   string
	Kind   api.Kind
	Object string
	Path   []string
	Action string
	Rule   string
}

type UpdateRule struct {
	ID, Action, Scope string
	Kind              api.Kind
	Path              []string
	Revision          int
}

type UpdatePolicy struct {
	Selected, Baseline string
	Verdict            string
	Rules              []UpdateRule
	Changes            []UpdateChange
	Reasons            []string
}

func updateRules() []UpdateRule {
	return []UpdateRule{{
		ID: "network.description", Revision: 1, Kind: api.Network,
		Path: []string{"spec", "description"}, Action: "replace", Scope: "completed-apply",
	}}
}

func (s Service) classifyUpdate(ctx context.Context, selected, frozen desiredstate.Sources, read diffRead) *UpdatePolicy {
	policy := &UpdatePolicy{
		Selected: read.context.Revision, Baseline: read.owning.Revision,
		Rules: updateRules(), Changes: []UpdateChange{}, Reasons: []string{},
		Verdict: "blocked",
	}
	if read.owning.ID == "" || read.appliedReason != "" {
		policy.Reasons = append(policy.Reasons, "baseline-unavailable")
		return policy
	}
	if read.input == diffUnchanged {
		policy.Verdict = "unchanged"
		return policy
	}
	policy.Reasons = append(policy.Reasons, "execution-disabled")
	if read.operation.ID != read.owning.ID || read.operation.State != reconciliation.OperationDone ||
		read.operation.Predecessor != "" || read.plan.Preparation != nil || len(unfinishedBlocks(read.plan, read.states)) != 0 {
		policy.Reasons = append(policy.Reasons, "lifecycle-unsupported")
	}
	if read.planState() != diffSame || !sameUpdatePlan(read.owningPlan, read.fresh) {
		policy.Reasons = append(policy.Reasons, "effects-unproved")
	}
	if s.otherBuild(read.owning) || s.proveContracts(read.owningPlan, read.owning.Contracts) != nil {
		policy.Reasons = append(policy.Reasons, "build-unproved")
	}
	policy.compare(ctx, "authored", read.applied.authored, read.desired.authored)
	policy.compare(ctx, "effective", read.applied.effective, read.desired.effective)
	if len(policy.Changes) == maxUpdateChanges {
		policy.Reasons = append(policy.Reasons, "comparison-limit")
	}
	if slices.ContainsFunc(policy.Changes, func(change UpdateChange) bool { return change.Rule == "" }) {
		policy.Reasons = append(policy.Reasons, "unsupported-change")
	}
	if !singleUpdate(policy.Changes) {
		policy.Reasons = append(policy.Reasons, "scope-unsupported")
	}
	if ctx.Err() == nil && !sameUpdateSources(frozen, selected) {
		policy.Reasons = append(policy.Reasons, "source-change-unproved")
	}
	return policy
}

func singleUpdate(changes []UpdateChange) bool {
	return len(changes) == 2 && changes[0].Side == "authored" && changes[1].Side == "effective" &&
		changes[0].Rule != "" && changes[0].Rule == changes[1].Rule &&
		changes[0].Kind == changes[1].Kind && changes[0].Object == changes[1].Object &&
		slices.Equal(changes[0].Path, changes[1].Path)
}

func sameUpdateSources(left, right desiredstate.Sources) bool {
	equalFiles := func(a, b []desiredstate.SourceFile) bool {
		sorted := func(files []desiredstate.SourceFile) []desiredstate.SourceFile {
			files = slices.Clone(files)
			slices.SortFunc(files, func(x, y desiredstate.SourceFile) int { return strings.Compare(x.Path(), y.Path()) })
			return files
		}
		return slices.EqualFunc(sorted(relativeFiles(left, a)), sorted(relativeFiles(right, b)),
			func(x, y desiredstate.SourceFile) bool {
				return x.Path() == y.Path() && bytes.Equal(x.Bytes(), y.Bytes())
			})
	}
	return equalFiles(left.Files, right.Files) && equalFiles(left.Markers, right.Markers) &&
		slices.Equal(rootRelativeNames(left), rootRelativeNames(right))
}

func rootRelativeNames(sources desiredstate.Sources) []string {
	paths := make([]string, 0, len(sources.SkippedSecrets))
	for _, skipped := range sources.SkippedSecrets {
		paths = append(paths, relativePath(sources.Roots, skipped))
	}
	slices.Sort(paths)
	return paths
}

func sameUpdatePlan(before, after reconciliation.Plan) bool {
	baseline, err := before.Digest()
	if err != nil {
		return false
	}
	candidate, err := after.Digest()
	return err == nil && baseline == candidate
}

func (p *UpdatePolicy) compare(ctx context.Context, side string, before, after api.Catalog) {
	for _, identity := range catalogIdentities(before, after) {
		if ctx.Err() != nil || len(p.Changes) == maxUpdateChanges {
			return
		}
		left, had := before.Find(identity.kind, identity.name)
		right, has := after.Find(identity.kind, identity.name)
		record := UpdateChange{Side: side, Kind: identity.kind, Object: identity.name}
		switch {
		case !had:
			p.add(record, "add", nil)
		case !has:
			p.add(record, "remove", nil)
		default:
			shape := api.Schema(identity.kind)
			p.fields(record, []string{"spec"}, left.Spec(), right.Spec(), shape)
			p.fields(record, []string{"metadata", "labels"}, left.Labels(), right.Labels(), nil)
		}
	}
}

func (p *UpdatePolicy) fields(change UpdateChange, path []string, before, after api.Value, shape *api.Shape) {
	if len(p.Changes) == maxUpdateChanges || before.Equal(after) {
		return
	}
	switch {
	case !before.Present():
		p.add(change, "add", path)
	case !after.Present():
		p.add(change, "remove", path)
	case before.Type() == api.Mapping && after.Type() == api.Mapping && shape != nil && !shape.Open && !shape.Atomic:
		names := fieldNames(before, after)
		slices.Sort(names)
		for _, name := range names {
			child := childShape(shape, name)
			if child == nil {
				p.add(change, "opaque", path)
				return
			}
			p.fields(change, append(slices.Clone(path), name), before.Get(name), after.Get(name), child)
		}
	case before.Type() == api.Sequence && after.Type() == api.Sequence && shape != nil && nameKey(shape) != "":
		p.namedItems(change, path, before, after, shape)
	case before.Type() == after.Type() && before.Type() != api.Mapping && before.Type() != api.Sequence && shape != nil:
		p.add(change, "replace", path)
	default:
		p.add(change, "opaque", path)
	}
}

func (p *UpdatePolicy) namedItems(change UpdateChange, path []string, before, after api.Value, shape *api.Shape) {
	key := nameKey(shape)
	left, right := itemsByKey(before, key), itemsByKey(after, key)
	if len(left) != before.Len() || len(right) != after.Len() || left[""].Present() || right[""].Present() {
		p.add(change, "opaque", path)
		return
	}
	names := make([]string, 0, len(left)+len(right))
	for name := range left {
		names = append(names, name)
	}
	for name := range right {
		if _, present := left[name]; !present {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for i, name := range names {
		item := append(slices.Clone(path), "["+strconv.Itoa(i+1)+"]")
		p.fields(change, item, left[name], right[name], shape.Element)
	}
}

func (p *UpdatePolicy) add(change UpdateChange, action string, path []string) {
	if len(p.Changes) == maxUpdateChanges {
		return
	}
	change.Action, change.Path = action, path
	for _, rule := range p.Rules {
		if change.Kind == rule.Kind && change.Action == rule.Action && slices.Equal(change.Path, rule.Path) {
			if change.Rule != "" {
				change.Rule = ""
				break
			}
			change.Rule = rule.ID
		}
	}
	p.Changes = append(p.Changes, change)
}
