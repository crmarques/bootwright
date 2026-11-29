package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type updatePolicyResult struct {
	Context  string               `json:"context"`
	Selected string               `json:"selectedRevision"`
	Baseline string               `json:"baselineRevision"`
	Verdict  string               `json:"verdict"`
	Rules    []updatePolicyRule   `json:"rules"`
	Changes  []updatePolicyChange `json:"changes"`
	Reasons  []string             `json:"reasons"`
}

func (updatePolicyResult) documentedResult() {}

type updatePolicyRule struct {
	ID        string   `json:"id"`
	Revision  int      `json:"revision"`
	Kind      string   `json:"kind"`
	Path      []string `json:"path"`
	Action    string   `json:"action"`
	Scope     string   `json:"scope"`
	Execution bool     `json:"execution"`
}

type updatePolicyChange struct {
	Side   string   `json:"side"`
	Kind   string   `json:"kind"`
	Object string   `json:"object"`
	Path   []string `json:"path,omitempty"`
	Action string   `json:"action"`
	Rule   string   `json:"rule,omitempty"`
}

func writeUpdatePolicy(out io.Writer, name string, policy *lifecycle.UpdatePolicy, structured bool) error {
	result := updatePolicyResult{
		Context: name, Selected: policy.Selected, Baseline: policy.Baseline, Verdict: policy.Verdict, Reasons: policy.Reasons,
		Rules: []updatePolicyRule{}, Changes: []updatePolicyChange{},
	}
	for _, rule := range policy.Rules {
		result.Rules = append(result.Rules, updatePolicyRule{
			ID: rule.ID, Revision: rule.Revision, Kind: string(rule.Kind), Path: rule.Path, Action: rule.Action, Scope: rule.Scope,
		})
	}
	for _, change := range policy.Changes {
		result.Changes = append(result.Changes, updatePolicyChange{Side: change.Side, Kind: string(change.Kind),
			Object: change.Object, Path: change.Path, Action: change.Action, Rule: change.Rule})
	}
	if structured {
		return writeEnvelope(out, commandEnvelope{
			SchemaVersion: "v1alpha1", Command: "diff", OK: true, ExitCode: 0,
			Result: result, Diagnostics: []diagnostic{}, Logs: []string{},
		})
	}

	var text display
	text.headline("OK", "Update policy for "+name)
	text.fields(field{Label: "Selected revision", Value: displayValue(result.Selected)},
		field{Label: "Baseline revision", Value: displayValue(result.Baseline)}, field{Label: "Verdict", Value: result.Verdict})
	for _, reason := range result.Reasons {
		text.lines([]string{updatePolicyReason(reason)})
	}
	for _, change := range result.Changes {
		rule := change.Rule
		if rule == "" {
			rule = "unsupported"
		}
		text.lines([]string{fmt.Sprintf("%s %s %s/%s %s (%s)", change.Side, change.Action, change.Kind, change.Object, strings.Join(change.Path, "."), rule)})
	}
	text.section("Rules available for inspection")
	for _, rule := range result.Rules {
		text.lines([]string{fmt.Sprintf("%s v%d: %s %s.%s over %s (read only)",
			rule.ID, rule.Revision, rule.Action, rule.Kind, strings.Join(rule.Path, "."), rule.Scope)})
	}
	return text.writeTo(out)
}

func updatePolicyReason(reason string) string {
	switch reason {
	case "baseline-unavailable":
		return "The owning apply or its frozen input is unavailable."
	case "execution-disabled":
		return "Field update execution is disabled in this build."
	case "lifecycle-unsupported":
		return "The baseline must be a single completed apply with complete block records."
	case "effects-unproved":
		return "The candidate's effect plan could not be proved equal."
	case "build-unproved":
		return "The current execution contracts or build differ from the frozen baseline."
	case "comparison-limit":
		return "The field comparison reached its limit. More changes may exist."
	case "unsupported-change":
		return "One or more changes have no matching rule. Inspect the listed fields."
	case "scope-unsupported":
		return "The proposal exceeds the rule's single-field scope."
	case "source-change-unproved":
		return "The source bytes, paths or acquisition markers changed. Inspect the full input with diff."
	default:
		return reason
	}
}

type historyResult struct {
	Context    string             `json:"context"`
	Selected   string             `json:"selectedRevision"`
	Current    string             `json:"currentOperation,omitempty"`
	Coverage   string             `json:"coverage"`
	Operations []historyOperation `json:"operations"`
}

func (historyResult) documentedResult() {}

type historyOperation struct {
	ID       string         `json:"id"`
	Verb     string         `json:"verb"`
	State    string         `json:"state"`
	Revision string         `json:"frozenRevision"`
	Created  string         `json:"created"`
	Updated  string         `json:"updated"`
	Blocks   []historyBlock `json:"blocks"`
}

type historyBlock struct {
	ID       string           `json:"id"`
	State    string           `json:"state"`
	Attempts []historyAttempt `json:"attempts"`
}

type historyAttempt struct {
	Number        int    `json:"number"`
	Resolution    int    `json:"resolution,omitempty"`
	DuringRemoval bool   `json:"duringRemoval,omitempty"`
	Phase         string `json:"phase"`
	Outcome       string `json:"outcome,omitempty"`
	Effect        string `json:"effect,omitempty"`
	Started       string `json:"started"`
	Updated       string `json:"updated"`
}

func writeHistory(out io.Writer, name string, history *lifecycle.History, structured bool) error {
	result := historyResult{Context: name, Selected: history.Selected, Current: history.Current,
		Coverage: "linked-records-only", Operations: []historyOperation{}}
	for _, operation := range history.Operations {
		row := historyOperation{ID: operation.ID, Verb: string(operation.Verb), State: string(operation.State),
			Revision: operation.Revision, Created: operation.Created, Updated: operation.Updated, Blocks: []historyBlock{}}
		for _, block := range operation.Blocks {
			b := historyBlock{ID: block.ID, State: string(block.State), Attempts: []historyAttempt{}}
			for _, attempt := range block.Attempts {
				b.Attempts = append(b.Attempts, historyAttempt{Number: attempt.Number, Resolution: attempt.Resolution, DuringRemoval: attempt.DuringRemoval,
					Phase: attempt.Phase, Outcome: string(attempt.Outcome), Effect: string(attempt.Effect),
					Started: attempt.Started, Updated: attempt.Updated})
			}
			row.Blocks = append(row.Blocks, b)
		}
		result.Operations = append(result.Operations, row)
	}
	if structured {
		return writeEnvelope(out, commandEnvelope{
			SchemaVersion: "v1alpha1", Command: "status", OK: true, ExitCode: 0,
			Result: result, Diagnostics: []diagnostic{}, Logs: []string{},
		})
	}
	var text display
	text.headline("OK", "Lifecycle history for "+name)
	text.fields(field{Label: "Selected revision", Value: displayValue(result.Selected)},
		field{Label: "Current operation", Value: displayValue(result.Current)})
	text.lines([]string{"Coverage is limited to linked operation records. Earlier selections, invocation results and native field values may be unavailable."})
	for _, operation := range result.Operations {
		text.section(operation.Verb + " " + operation.ID)
		text.fields(field{Label: "Frozen revision", Value: operation.Revision}, field{Label: "Recorded state", Value: operation.State},
			field{Label: "Registered", Value: operation.Created}, field{Label: "Updated", Value: operation.Updated})
		for _, block := range operation.Blocks {
			text.lines([]string{block.ID + " " + block.State})
			for _, attempt := range block.Attempts {
				entry := fmt.Sprintf("  attempt %d", attempt.Number)
				if attempt.Resolution != 0 {
					entry += fmt.Sprintf(" resolution %d", attempt.Resolution)
				}
				if attempt.DuringRemoval {
					entry += " (during destroy)"
				}
				text.lines([]string{entry + " " + strings.Join([]string{attempt.Phase, attempt.Outcome, attempt.Effect, attempt.Updated}, " ")})
			}
		}
	}
	return text.writeTo(out)
}
