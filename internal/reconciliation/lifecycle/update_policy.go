package lifecycle

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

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
	rules := []UpdateRule{}
	for _, declared := range api.ClassifiedFields() {
		if declared.Class != api.FieldInert {
			continue
		}
		path := slices.Clone(declared.Path)
		for i, segment := range path {
			if segment == api.ElementSegment {
				path[i] = desiredstate.NamedMemberSegment
			}
		}
		rules = append(rules, UpdateRule{ID: declared.Rule.ID, Revision: declared.Rule.Revision, Kind: declared.Kind, Path: path,
			Action: "replace", Scope: "completed-apply", memberKey: declared.MemberKey})
	}
	slices.SortFunc(rules, func(a, b UpdateRule) int { return strings.Compare(a.ID, b.ID) })
	return rules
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
	authoredOverflow := policy.compare(ctx, "authored", read.applied.authored, read.desired.authored)
	overflow := policy.compare(ctx, "effective", read.applied.effective, read.desired.effective) || authoredOverflow
	if overflow {
		policy.Reasons = append(policy.Reasons, "comparison-limit")
	}
	if !overflow && ctx.Err() == nil && len(policy.Changes) == 0 && !slices.Contains(policy.Reasons, "effects-unproved") {
		policy.Reasons = append(policy.Reasons, "no-semantic-change")
		return policy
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

func (p *UpdatePolicy) compare(ctx context.Context, side string, before, after api.Catalog) bool {
	delta := desiredstate.Delta(before, after)
	for _, object := range delta.Objects {
		if ctx.Err() != nil {
			return false
		}
		record := UpdateChange{Side: side, Kind: object.Kind, Object: object.Name}
		if object.Action != desiredstate.DeltaReplace {
			p.add(record, string(object.Action), nil)
			continue
		}
		for _, field := range object.Fields {
			record.member = field.Member
			p.add(record, string(field.Action), field.Path)
		}
	}
	return delta.Overflow
}

func (p *UpdatePolicy) add(change UpdateChange, action string, path []string) {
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
