package lifecycle

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxUpdateChanges = 256
const NetworkDescriptionRule = "network.description"

type UpdateChange struct {
	Side   string
	Kind   api.Kind
	Object string
	Path   []string
	Action string
	Rule   string
	member desiredstate.NamedListMember
}

type UpdateRule struct {
	ID, Action, Scope string
	Kind              api.Kind
	Path              []string
	Revision          int
	memberKey         string
}

type UpdatePolicy struct {
	Selected, Baseline string
	Verdict            string
	Rules              []UpdateRule
	Changes            []UpdateChange
	Reasons            []string
	SourceProvedRule   string
}

func updateRules() []UpdateRule {
	return []UpdateRule{{
		ID: NetworkDescriptionRule, Revision: 1, Kind: api.Network,
		Path: []string{"spec", "description"}, Action: "replace", Scope: "completed-apply",
	}, {
		ID: "environment.site-description", Revision: 1, Kind: api.Environment,
		Path:   []string{"spec", "sites", desiredstate.NamedMemberSegment, "description"},
		Action: "replace", Scope: "completed-apply", memberKey: "name",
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
		read.operation.Predecessor != "" || read.operation.Restores != "" || read.operation.LogFault || read.plan.Preparation != nil || len(unfinishedBlocks(read.plan, read.states)) != 0 {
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
	single := singleUpdate(policy.Changes)
	if !single {
		policy.Reasons = append(policy.Reasons, "scope-unsupported")
	}
	if ctx.Err() == nil {
		if single && len(policy.Reasons) == 1 && s.proveUpdateSources(ctx, frozen, selected, read, policy.Changes[0]) {
			policy.SourceProvedRule = policy.Changes[0].Rule
		} else {
			policy.Reasons = append(policy.Reasons, "source-change-unproved")
		}
	}
	return policy
}

func singleUpdate(changes []UpdateChange) bool {
	return len(changes) == 2 && changes[0].Side == "authored" && changes[1].Side == "effective" &&
		changes[0].Rule != "" && changes[0].Rule == changes[1].Rule &&
		changes[0].Kind == changes[1].Kind && changes[0].Object == changes[1].Object &&
		changes[0].member == changes[1].member && slices.Equal(changes[0].Path, changes[1].Path)
}

func (s Service) proveUpdateSources(ctx context.Context, before, after desiredstate.Sources, read diffRead, change UpdateChange) bool {
	if s.options.ProveUpdateScalar == nil || read.applied.state == nil || read.desired.state == nil ||
		!slices.Equal(rootRelativeNames(before), rootRelativeNames(after)) {
		return false
	}
	_, _, count := changedUpdateFiles(before, after, before.Markers, after.Markers)
	if count != 0 {
		return false
	}
	left, right, count := changedUpdateFiles(before, after, before.Files, after.Files)
	if count != 1 {
		return false
	}
	old, _ := read.applied.authored.Find(change.Kind, change.Object)
	next, _ := read.desired.authored.Find(change.Kind, change.Object)
	oldOrigin, oldFound := read.applied.state.Origin(old.Identity())
	nextOrigin, nextFound := read.desired.state.Origin(next.Identity())
	if !oldFound || !nextFound || oldOrigin.Path != left.Path() || nextOrigin.Path != right.Path() ||
		oldOrigin.Document < 1 || oldOrigin.Document != nextOrigin.Document {
		return false
	}
	path := change.rulePath()
	oldValue, nextValue := change.valueAt(old, path), change.valueAt(next, path)
	effectiveOld, _ := read.applied.effective.Find(change.Kind, change.Object)
	effectiveNext, _ := read.desired.effective.Find(change.Kind, change.Object)
	if oldValue.Type() != api.String || nextValue.Type() != api.String ||
		!oldValue.Equal(change.valueAt(effectiveOld, path)) || !nextValue.Equal(change.valueAt(effectiveNext, path)) {
		return false
	}
	return s.options.ProveUpdateScalar(ctx, left, right, desiredstate.ScalarReplacement{
		Document: oldOrigin.Document, Path: path, Member: change.member,
		Before: oldValue.Text(), After: nextValue.Text(),
	})
}

func (change UpdateChange) rulePath() []string {
	if change.member.Key == "" {
		return change.Path
	}
	path := slices.Clone(change.Path)
	path[change.member.PathIndex] = desiredstate.NamedMemberSegment
	return path
}

func (change UpdateChange) valueAt(object api.Object, path []string) api.Value {
	if change.member.Key == "" {
		return object.Spec().Get(path[1:]...)
	}
	at := change.member.PathIndex
	item, ok := object.Spec().Get(path[1:at]...).Named(change.member.Key, change.member.Name)
	if !ok {
		return api.Value{}
	}
	return item.Get(path[at+1:]...)
}

func changedUpdateFiles(before, after desiredstate.Sources, left, right []desiredstate.SourceFile) (old, next desiredstate.SourceFile, count int) {
	const unproved = -1
	a, b := logicalUpdateFiles(before.Roots, left), logicalUpdateFiles(after.Roots, right)
	if a == nil || b == nil || len(a) != len(b) {
		return old, next, unproved
	}
	for name, previous := range a {
		file, ok := b[name]
		if !ok {
			return old, next, unproved
		}
		if !bytes.Equal(previous.Bytes(), file.Bytes()) {
			old, next = previous, file
			count++
		}
	}
	return old, next, count
}

func logicalUpdateFiles(roots []string, files []desiredstate.SourceFile) map[string]desiredstate.SourceFile {
	if len(roots) != 1 {
		return nil
	}
	result := make(map[string]desiredstate.SourceFile, len(files))
	for _, file := range files {
		name, err := filepath.Rel(roots[0], file.Path())
		if err != nil || name == "." || !filepath.IsLocal(name) {
			return nil
		}
		if _, exists := result[name]; exists {
			return nil
		}
		result[name] = file
	}
	return result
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
		change.member = desiredstate.NamedListMember{PathIndex: len(path), Key: key, Name: name}
		item := append(slices.Clone(path), "["+strconv.Itoa(i+1)+"]")
		p.fields(change, item, left[name], right[name], shape.Element)
	}
}

func (p *UpdatePolicy) add(change UpdateChange, action string, path []string) {
	if len(p.Changes) == maxUpdateChanges {
		return
	}
	change.Action, change.Path = action, path
	rulePath := change.rulePath()
	for _, rule := range p.Rules {
		if change.Kind == rule.Kind && change.Action == rule.Action &&
			change.member.Key == rule.memberKey && slices.Equal(rulePath, rule.Path) {
			if change.Rule != "" {
				change.Rule = ""
				break
			}
			change.Rule = rule.ID
		}
	}
	p.Changes = append(p.Changes, change)
}
