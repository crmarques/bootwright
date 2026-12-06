package lifecycle

import (
	"context"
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
			Action: "inert", Scope: "completed-apply"})
	}
	slices.SortFunc(rules, func(a, b UpdateRule) int { return strings.Compare(a.ID, b.ID) })
	return rules
}

func (s engine) classifyUpdate(ctx context.Context, view View, store recordReader, read diffRead) *UpdatePolicy {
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
	chain, err := lineageOf(ctx, store, lineageMember{operation: read.operation, plan: read.plan, states: read.states})
	if read.operation.ID != read.owning.ID || read.operation.State != reconciliation.OperationDone ||
		err != nil || len(chain.ownership().Unfinished()) != 0 {
		policy.Reasons = append(policy.Reasons, "lifecycle-unsupported")
	}
	if read.planReason != "" || admitInert(read.owningPlan, read.fresh) != claimInert {
		policy.Reasons = append(policy.Reasons, "effects-unproved")
	}
	if err == nil && s.proveLineageContracts(chain) != nil {
		policy.Reasons = append(policy.Reasons, "build-unproved")
	}
	authored := desiredstate.Delta(read.applied.authored, read.desired.authored)
	effective := desiredstate.Delta(read.applied.effective, read.desired.effective)
	declared := api.ClassifiedFields()
	policy.compare("authored", authored, declared)
	policy.compare("effective", effective, declared)
	if authored.Overflow || effective.Overflow {
		policy.Reasons = append(policy.Reasons, "comparison-limit")
	} else if !inertFields(authored, effective) {
		policy.Reasons = append(policy.Reasons, "unsupported-change")
	}
	if len(policy.Reasons) == 0 && len(s.options.Preparations) != 0 {
		scope, _, err := s.automaticScope(ctx, view, reconciliation.Selection{})
		if scope != nil || err != nil {
			policy.Reasons = append(policy.Reasons, "lifecycle-unsupported")
		}
	}
	if len(policy.Reasons) == 0 {
		policy.Verdict = string(claimInert)
	}
	return policy
}

func (p *UpdatePolicy) compare(side string, delta desiredstate.FieldDelta, declared []api.ClassifiedField) {
	for _, object := range delta.Objects {
		record := UpdateChange{Side: side, Kind: object.Kind, Object: object.Name}
		if object.Action != desiredstate.DeltaReplace {
			record.Action = string(object.Action)
			p.Changes = append(p.Changes, record)
			continue
		}
		for _, field := range object.Fields {
			record.Action, record.Path = string(field.Action), field.Path
			rule, _ := inertField(declared, object.Kind, field)
			record.Rule = rule.ID
			p.Changes = append(p.Changes, record)
		}
	}
}
