package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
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
		text.lines([]string{fmt.Sprintf("%s %s %s/%s %s (%s)", change.Side, change.Action, change.Kind, change.Object, updatePath(change.Path), rule)})
	}
	text.section("Rules available for inspection")
	for _, rule := range result.Rules {
		text.lines([]string{fmt.Sprintf("%s v%d: %s %s.%s over %s (read only)",
			rule.ID, rule.Revision, rule.Action, rule.Kind, updatePath(rule.Path), rule.Scope)})
	}
	return text.writeTo(out)
}

func updatePath(segments []string) string {
	return strings.ReplaceAll(strings.Join(segments, "."), ".[", "[")
}

func updatePolicyReason(reason string) string {
	switch reason {
	case "baseline-unavailable":
		return "The owning apply or its frozen input is unavailable."
	case "lifecycle-unsupported":
		return "The baseline must be a completed apply whose lineage has complete block records."
	case "effects-unproved":
		return "The candidate's effect plan could not be proved equal."
	case "build-unproved":
		return "The current execution contracts differ from the frozen baseline."
	case "comparison-limit":
		return "The field comparison reached its limit. More changes may exist."
	case "unsupported-change":
		return "One or more changes have no matching rule. Inspect the listed fields."
	default:
		return reason
	}
}

type historyResult struct {
	Context              string                  `json:"context"`
	Selected             string                  `json:"selectedRevision"`
	Current              string                  `json:"currentOperation,omitempty"`
	Coverage             string                  `json:"coverage"`
	Operations           []historyOperation      `json:"operations"`
	DesiredSelections    desiredSelectionHistory `json:"desiredSelections"`
	ApplyInvocations     []historyInvocation     `json:"applyInvocations"`
	ApplyInvocationLimit int                     `json:"applyInvocationLimit"`
}

func (historyResult) documentedResult() {}

type desiredSelectionHistory struct {
	Coverage   string             `json:"coverage"`
	Used       int                `json:"used"`
	Limit      int                `json:"limit"`
	Selections []desiredSelection `json:"selections"`
	NextCursor string             `json:"nextCursor,omitempty"`
}

type desiredSelection struct {
	Sequence                    int     `json:"sequence"`
	Previous                    string  `json:"previous"`
	Revision                    string  `json:"revision"`
	Recorded                    string  `json:"recorded"`
	HasLinkedOperation          bool    `json:"hasLinkedOperation"`
	NetworkDescriptionsReplaced *uint32 `json:"networkDescriptionsReplaced"`
}

func presentSelections(history *lifecycle.History) desiredSelectionHistory {
	page := history.Selections
	result := desiredSelectionHistory{Used: page.Used, Limit: contexts.MaxSelectionReceipts,
		Selections: []desiredSelection{}, NextCursor: page.Next, Coverage: "selection-receipts"}
	if page.Used == 0 {
		result.Coverage = "no-input"
	}
	for _, receipt := range page.Receipts {
		row := desiredSelection{Sequence: receipt.Sequence, Previous: receipt.Previous, Revision: receipt.Revision, Recorded: receipt.Recorded, HasLinkedOperation: history.LinksToRevision(receipt.Revision)}
		if receipt.Summary.Compared {
			row.NetworkDescriptionsReplaced = &receipt.Summary.NetworkDescriptionsReplaced
		}
		result.Selections = append(result.Selections, row)
	}
	return result
}

func displaySelections(text *display, selections desiredSelectionHistory) {
	text.section("Desired selections")
	text.lines([]string{fmt.Sprintf("%d of %d receipts used", selections.Used, selections.Limit)})
	if selections.Used == 0 {
		text.lines([]string{"No desired input is selected."})
	}
	for _, selection := range selections.Selections {
		text.lines([]string{fmt.Sprintf("#%d  %s → %s  %s", selection.Sequence, displayValue(selection.Previous), selection.Revision, selection.Recorded)})
		if !selection.HasLinkedOperation {
			text.lines([]string{"  No linked operation for this revision."})
		}
		if selection.NetworkDescriptionsReplaced == nil {
			text.lines([]string{"  Network.spec.description replacement count unavailable."})
		} else {
			text.lines([]string{fmt.Sprintf("  Network.spec.description replacements: %d", *selection.NetworkDescriptionsReplaced)})
		}
	}
	if selections.NextCursor != "" {
		text.lines([]string{"To see older selections, repeat with --history-cursor " + selections.NextCursor})
	}
}

type historyInvocation struct {
	Sequence         int                 `json:"sequence"`
	SelectedRevision string              `json:"selectedRevision"`
	EntryPoint       string              `json:"entryPoint"`
	Stages           []string            `json:"stages,omitempty"`
	Until            string              `json:"until,omitempty"`
	Clusters         []string            `json:"clusters,omitempty"`
	Machines         []string            `json:"machines,omitempty"`
	Preparation      *historyPreparation `json:"preparation,omitempty"`
	Outcome          string              `json:"outcome"`
	Started          string              `json:"started"`
	Finished         string              `json:"finished,omitempty"`
	Operations       []string            `json:"operations"`
}

type historyPreparation struct {
	Command              string   `json:"command"`
	Targets              []string `json:"targets"`
	PreparePrerequisites bool     `json:"preparePrerequisites"`
}

func presentInvocation(source lifecycle.HistoryInvocation) historyInvocation {
	receipt := source.Receipt
	result := historyInvocation{Sequence: receipt.Sequence, SelectedRevision: receipt.Revision, EntryPoint: receipt.EntryPoint,
		Until: receipt.Until, Clusters: receipt.Clusters, Machines: receipt.Machines, Outcome: receipt.Outcome.String(),
		Started: receipt.Started, Operations: source.Operations}
	if len(receipt.Stages) != 0 {
		result.Stages = receipt.Stages.Names()
	}
	if receipt.Preparation != nil {
		result.Preparation = &historyPreparation{Command: receipt.Preparation.Command, Targets: receipt.Preparation.Targets,
			PreparePrerequisites: receipt.Preparation.PreparePrerequisites}
	}
	if receipt.Outcome != operationstore.InvocationOpen {
		result.Finished = receipt.Recorded
	}
	return result
}

func displayInvocations(text *display, invocations []historyInvocation, limit int) {
	text.section("Apply invocations")
	text.lines([]string{fmt.Sprintf("%d of %d receipts used", len(invocations), limit)})
	if len(invocations) == 0 {
		text.lines([]string{"No invocation receipts are available."})
	}
	for _, invocation := range invocations {
		entry := invocation.EntryPoint
		if p := invocation.Preparation; p != nil {
			entry = p.Command
		}
		text.lines([]string{fmt.Sprintf("#%d  %s  %s  %s", invocation.Sequence, entry, invocation.Outcome, invocation.SelectedRevision)})
		text.fields(field{Label: "Started", Value: invocation.Started}, field{Label: "Operations", Value: displayValue(strings.Join(invocation.Operations, ", "))})
		for _, optional := range []field{
			{Label: "Finished", Value: invocation.Finished},
			{Label: "Stages", Value: strings.Join(invocation.Stages, ", ")},
			{Label: "Until", Value: invocation.Until},
			{Label: "Clusters", Value: strings.Join(invocation.Clusters, ", ")},
			{Label: "Machines", Value: strings.Join(invocation.Machines, ", ")},
		} {
			if optional.Value != "" {
				text.fields(optional)
			}
		}
		if p := invocation.Preparation; p != nil {
			text.fields(field{Label: "Targets", Value: strings.Join(p.Targets, ", ")})
		}
	}
}

type historyOperation struct {
	ID                string         `json:"id"`
	Verb              string         `json:"verb"`
	State             string         `json:"state"`
	Revision          string         `json:"frozenRevision"`
	Created           string         `json:"created"`
	Updated           string         `json:"updated"`
	PreviousPublished string         `json:"previousPublished"`
	Source            string         `json:"source,omitempty"`
	Replaces          string         `json:"replaces,omitempty"`
	Predecessor       string         `json:"predecessor,omitempty"`
	Restores          string         `json:"restores,omitempty"`
	Stage             *historyStage  `json:"stage,omitempty"`
	Build             string         `json:"build,omitempty"`
	Blocks            []historyBlock `json:"blocks"`
}

type historyStage struct {
	Floor    string   `json:"floor"`
	Clusters []string `json:"clusters,omitempty"`
}

type historyBlock struct {
	ID       string           `json:"id"`
	State    string           `json:"state"`
	Attempts []historyAttempt `json:"attempts"`
	declared bool
}

type historyAttempt struct {
	Number          int    `json:"number"`
	Resolution      int    `json:"resolution,omitempty"`
	DuringRemoval   bool   `json:"duringRemoval,omitempty"`
	Proof           string `json:"proof,omitempty"`
	ApplyInvocation int    `json:"applyInvocation,omitempty"`
	Phase           string `json:"phase"`
	Outcome         string `json:"outcome,omitempty"`
	Effect          string `json:"effect,omitempty"`
	FailureCode     string `json:"failureCode,omitempty"`
	Build           string `json:"build,omitempty"`
	Started         string `json:"started"`
	Updated         string `json:"updated"`
}

func writeHistory(out io.Writer, name string, history *lifecycle.History, structured bool) error {
	result := historyResult{Context: name, Selected: history.Selected, Current: history.Current,
		Coverage: "linked-records-only", Operations: []historyOperation{}, DesiredSelections: presentSelections(history),
		ApplyInvocations: []historyInvocation{}, ApplyInvocationLimit: operationstore.MaxApplyInvocations}
	if history.Filtered {
		result.Coverage = "linked-records-filtered"
	}
	for _, invocation := range history.Invocations {
		result.ApplyInvocations = append(result.ApplyInvocations, presentInvocation(invocation))
	}
	for _, operation := range history.Operations {
		row := historyOperation{ID: operation.ID, Verb: string(operation.Verb), State: string(operation.State),
			Revision: operation.Revision, PreviousPublished: operation.PreviousPublished, Created: operation.Created, Updated: operation.Updated, Blocks: []historyBlock{},
			Source: operation.Source, Replaces: operation.Replaces, Predecessor: operation.Predecessor, Restores: operation.Restores, Build: operation.Build}
		if stage := operation.Stage; stage != nil {
			row.Stage = &historyStage{Floor: string(stage.Floor), Clusters: stage.Clusters}
		}
		for _, block := range operation.Blocks {
			b := historyBlock{ID: block.ID, State: string(block.State), Attempts: []historyAttempt{}, declared: block.Basis != ""}
			for _, attempt := range block.Attempts {
				row := historyAttempt{Number: attempt.Number, Resolution: attempt.Resolution, ApplyInvocation: attempt.ApplyInvocation, DuringRemoval: attempt.DuringRemoval,
					Phase: attempt.Phase, Outcome: string(attempt.Outcome), Effect: string(attempt.Effect),
					Started: attempt.Started, Updated: attempt.Updated, FailureCode: attempt.FailureCode, Build: attempt.Build}
				if lifecycle.ResolutionProof(attempt) == lifecycle.ProofDeclared {
					row.Proof = string(lifecycle.ProofDeclared)
				}
				b.Attempts = append(b.Attempts, row)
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
	displaySelections(&text, result.DesiredSelections)
	displayInvocations(&text, result.ApplyInvocations, result.ApplyInvocationLimit)
	text.section("Linked operations")
	text.lines([]string{"Operation coverage is limited to linked records. Invocation results and native field values may be unavailable."})
	if history.MissingOperation != "" {
		text.lines([]string{"No linked operation is " + history.MissingOperation + "."})
	}
	for _, operation := range result.Operations {
		text.section(operation.Verb + " " + operation.ID)
		text.fields(field{Label: "Frozen revision", Value: operation.Revision}, field{Label: "Recorded state", Value: operation.State},
			field{Label: "Registered", Value: operation.Created}, field{Label: "Updated", Value: operation.Updated})
		displayOperationLinks(&text, operation)
		for _, block := range operation.Blocks {
			text.lines([]string{block.ID + " " + block.State})
			if block.declared {
				text.lines([]string{"  " + lifecycle.DeclaredSettlement})
			}
			for _, attempt := range block.Attempts {
				entry := fmt.Sprintf("  attempt %d", attempt.Number)
				if attempt.Resolution != 0 {
					entry += fmt.Sprintf(" resolution %d", attempt.Resolution)
				}
				if attempt.ApplyInvocation != 0 {
					entry += fmt.Sprintf(" (apply #%d)", attempt.ApplyInvocation)
				}
				if attempt.DuringRemoval && attempt.Proof == string(lifecycle.ProofDeclared) {
					entry += " (during destroy, not read)"
				} else if attempt.DuringRemoval {
					entry += " (during destroy)"
				}
				entry += " " + strings.Join([]string{attempt.Phase, attempt.Outcome, attempt.Effect, attempt.Updated}, " ")
				if attempt.FailureCode != "" {
					entry += " failure " + attempt.FailureCode
				}
				if attempt.Build != "" && attempt.Build != operation.Build {
					entry += " by " + attempt.Build
				}
				text.lines([]string{entry})
			}
		}
	}
	return text.writeTo(out)
}

func displayOperationLinks(text *display, operation historyOperation) {
	source := "Source"
	if operation.Verb == destroyVerb {
		source = "Removes"
	}
	for _, link := range []field{
		{Label: source, Value: operation.Source},
		{Label: "Replaces", Value: operation.Replaces},
		{Label: "Extends", Value: operation.Predecessor},
		{Label: "Restores", Value: operation.Restores},
		{Label: "Registered by", Value: operation.Build},
	} {
		if link.Value != "" {
			text.fields(link)
		}
	}
	if stage := operation.Stage; stage != nil {
		floor := stage.Floor
		if len(stage.Clusters) != 0 {
			floor += " (clusters " + strings.Join(stage.Clusters, ", ") + ")"
		}
		text.fields(field{Label: "From stage", Value: floor})
	}
}
