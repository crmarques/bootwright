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
	Context  resultContext        `json:"context"`
	Selected string               `json:"selectedRevision"`
	Baseline string               `json:"baselineRevision"`
	Verdict  string               `json:"verdict"`
	Rules    []updatePolicyRule   `json:"rules"`
	Changes  []updatePolicyChange `json:"changes"`
	Reasons  []string             `json:"reasons"`
}

func (updatePolicyResult) resultKind() string { return "UpdatePolicy" }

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

type inspectionStrings bool

func (structured inspectionStrings) line(value string) string {
	if structured {
		return escapeDisplayLine(value)
	}
	return value
}

func (structured inspectionStrings) lines(values []string) []string {
	if structured {
		return displayLines(values)
	}
	return values
}

func displayUpdatePolicy(identity lifecycle.ContextIdentity, policy *lifecycle.UpdatePolicy, text inspectionStrings) updatePolicyResult {
	result := updatePolicyResult{
		Context: resultContext{Name: text.line(identity.Name), Mode: text.line(identity.Mode)}, Selected: text.line(policy.Selected), Baseline: text.line(policy.Baseline), Verdict: text.line(policy.Verdict),
		Reasons: text.lines(policy.Reasons), Rules: []updatePolicyRule{}, Changes: []updatePolicyChange{},
	}
	for _, rule := range policy.Rules {
		result.Rules = append(result.Rules, updatePolicyRule{
			ID: text.line(rule.ID), Revision: rule.Revision, Kind: text.line(string(rule.Kind)), Path: text.lines(rule.Path),
			Action: text.line(rule.Action), Scope: text.line(rule.Scope),
		})
	}
	for _, change := range policy.Changes {
		result.Changes = append(result.Changes, updatePolicyChange{Side: text.line(change.Side), Kind: text.line(string(change.Kind)),
			Object: text.line(change.Object), Path: text.lines(change.Path), Action: text.line(change.Action), Rule: text.line(change.Rule)})
	}
	return result
}

func writeUpdatePolicy(out io.Writer, command string, identity lifecycle.ContextIdentity, policy *lifecycle.UpdatePolicy, structured bool) error {
	result := displayUpdatePolicy(identity, policy, inspectionStrings(structured))
	if structured {
		return writeEnvelope(out, newEnvelope(command, 0, result, []diagnostic{}, []string{}))
	}

	var text display
	text.headline("OK", "Update policy for "+result.Context.Name)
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
	Context              resultContext           `json:"context"`
	Selected             string                  `json:"selectedRevision"`
	Current              string                  `json:"currentOperation,omitempty"`
	Coverage             string                  `json:"coverage"`
	Operations           []historyOperation      `json:"operations"`
	DesiredSelections    desiredSelectionHistory `json:"desiredSelections"`
	ApplyInvocations     []historyInvocation     `json:"applyInvocations"`
	ApplyInvocationLimit int                     `json:"applyInvocationLimit"`
	Compacted            *historyCompaction      `json:"compacted,omitempty"`
}

// historyCompaction is the checked summary that replaced the history before
// the linked operations.
type historyCompaction struct {
	Cycles      int                `json:"cycles"`
	Operations  int                `json:"operations"`
	Invocations int                `json:"invocations"`
	Since       string             `json:"since"`
	Through     string             `json:"through"`
	Updated     string             `json:"updated"`
	Lingering   []historyLingering `json:"lingering"`
}

type historyLingering struct {
	Block     string `json:"block"`
	Kind      string `json:"kind,omitempty"`
	Object    string `json:"object,omitempty"`
	Life      string `json:"life"`
	Operation string `json:"operation"`
}

func presentCompaction(history *lifecycle.History, text inspectionStrings) *historyCompaction {
	summary := history.Summary
	if summary == nil {
		return nil
	}
	compaction := &historyCompaction{Cycles: summary.Cycles, Operations: summary.Operations, Invocations: summary.Invocations,
		Since: text.line(summary.Since), Through: text.line(summary.Through.Operation), Updated: text.line(summary.Through.Updated), Lingering: []historyLingering{}}
	for _, item := range summary.Lingering {
		compaction.Lingering = append(compaction.Lingering, historyLingering{Block: text.line(item.Block), Kind: text.line(item.Kind), Object: text.line(item.Object),
			Life: text.line(string(item.Life)), Operation: text.line(item.Operation)})
	}
	return compaction
}

func displayCompaction(text *display, compaction *historyCompaction) {
	if compaction == nil {
		return
	}
	text.section("Compacted history")
	text.lines([]string{fmt.Sprintf("%d operations of %d apply and destroy cycles, through the whole destroy %s, were replaced by a checked summary", compaction.Operations, compaction.Cycles, compaction.Through)})
	text.fields(field{Label: "Since", Value: compaction.Since}, field{Label: "Through", Value: compaction.Updated},
		field{Label: "Apply invocations", Value: fmt.Sprint(compaction.Invocations)})
	if len(compaction.Lingering) == 0 {
		text.lines([]string{"Nothing lingered on a host."})
	}
	for _, item := range compaction.Lingering {
		subject := item.Block
		if item.Kind != "" && item.Object != "" {
			subject = item.Kind + "/" + item.Object + " (" + item.Block + ")"
		}
		text.lines([]string{subject + " " + item.Life + " by " + item.Operation})
	}
}

func (historyResult) resultKind() string { return "LifecycleHistory" }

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

func presentSelections(history *lifecycle.History, text inspectionStrings) desiredSelectionHistory {
	page := history.Selections
	result := desiredSelectionHistory{Used: page.Used, Limit: contexts.MaxSelectionReceipts,
		Selections: []desiredSelection{}, NextCursor: text.line(page.Next), Coverage: "selection-receipts"}
	if page.Used == 0 {
		result.Coverage = "no-input"
	}
	for _, receipt := range page.Receipts {
		row := desiredSelection{Sequence: receipt.Sequence, Previous: text.line(receipt.Previous), Revision: text.line(receipt.Revision), Recorded: text.line(receipt.Recorded), HasLinkedOperation: history.LinksToRevision(receipt.Revision)}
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

func presentInvocation(source lifecycle.HistoryInvocation, text inspectionStrings) historyInvocation {
	receipt := source.Receipt
	result := historyInvocation{Sequence: receipt.Sequence, SelectedRevision: text.line(receipt.Revision), EntryPoint: text.line(receipt.EntryPoint),
		Until: text.line(receipt.Until), Clusters: text.lines(receipt.Clusters), Machines: text.lines(receipt.Machines), Outcome: text.line(receipt.Outcome.String()),
		Started: text.line(receipt.Started), Operations: text.lines(source.Operations)}
	if len(receipt.Stages) != 0 {
		result.Stages = text.lines(receipt.Stages.Names())
	}
	if receipt.Preparation != nil {
		result.Preparation = &historyPreparation{Command: text.line(receipt.Preparation.Command), Targets: text.lines(receipt.Preparation.Targets),
			PreparePrerequisites: receipt.Preparation.PreparePrerequisites}
	}
	if receipt.Outcome != operationstore.InvocationOpen {
		result.Finished = text.line(receipt.Recorded)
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
	Objects  []string `json:"objects,omitempty"`
}

type historyBlock struct {
	ID          string           `json:"id"`
	Position    int              `json:"position"`
	Description string           `json:"description"`
	State       string           `json:"state"`
	Attempts    []historyAttempt `json:"attempts"`
	declared    bool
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

func displayHistory(identity lifecycle.ContextIdentity, history *lifecycle.History, text inspectionStrings) historyResult {
	result := historyResult{Context: resultContext{Name: text.line(identity.Name), Mode: text.line(identity.Mode)}, Selected: text.line(history.Selected), Current: text.line(history.Current),
		Coverage: "linked-records-only", Operations: []historyOperation{}, DesiredSelections: presentSelections(history, text),
		ApplyInvocations: []historyInvocation{}, ApplyInvocationLimit: operationstore.MaxApplyInvocations, Compacted: presentCompaction(history, text)}
	if history.Filtered {
		result.Coverage = "linked-records-filtered"
	}
	for _, invocation := range history.Invocations {
		result.ApplyInvocations = append(result.ApplyInvocations, presentInvocation(invocation, text))
	}
	for _, operation := range history.Operations {
		row := historyOperation{ID: text.line(operation.ID), Verb: text.line(string(operation.Verb)), State: text.line(string(operation.State)),
			Revision: text.line(operation.Revision), PreviousPublished: text.line(operation.PreviousPublished),
			Created: text.line(operation.Created), Updated: text.line(operation.Updated), Blocks: []historyBlock{},
			Source: text.line(operation.Source), Replaces: text.line(operation.Replaces), Predecessor: text.line(operation.Predecessor),
			Restores: text.line(operation.Restores), Build: text.line(operation.Build)}
		if stage := operation.Stage; stage != nil {
			row.Stage = &historyStage{Floor: text.line(string(stage.Floor)), Clusters: text.lines(stage.Clusters), Objects: text.lines(stage.Objects)}
		}
		for index, block := range operation.Blocks {
			b := historyBlock{ID: text.line(block.ID), Position: stepPosition(block.Position, index), Description: text.line(block.Description), State: text.line(string(block.State)), Attempts: []historyAttempt{}, declared: block.Basis != ""}
			for _, attempt := range block.Attempts {
				row := historyAttempt{Number: attempt.Number, Resolution: attempt.Resolution, ApplyInvocation: attempt.ApplyInvocation, DuringRemoval: attempt.DuringRemoval,
					Phase: text.line(attempt.Phase), Outcome: text.line(string(attempt.Outcome)), Effect: text.line(string(attempt.Effect)),
					Started: text.line(attempt.Started), Updated: text.line(attempt.Updated), FailureCode: text.line(attempt.FailureCode), Build: text.line(attempt.Build)}
				if lifecycle.ResolutionProof(attempt) == lifecycle.ProofDeclared {
					row.Proof = string(lifecycle.ProofDeclared)
				}
				b.Attempts = append(b.Attempts, row)
			}
			row.Blocks = append(row.Blocks, b)
		}
		result.Operations = append(result.Operations, row)
	}
	return result
}

func writeHistory(out io.Writer, command string, identity lifecycle.ContextIdentity, history *lifecycle.History, structured bool) error {
	result := displayHistory(identity, history, inspectionStrings(structured))
	if structured {
		return writeEnvelope(out, newEnvelope(command, 0, result, []diagnostic{}, []string{}))
	}
	var text display
	text.headline("OK", "Lifecycle history for "+result.Context.Name)
	text.fields(field{Label: "Selected revision", Value: displayValue(result.Selected)},
		field{Label: "Current operation", Value: displayValue(result.Current)})
	displaySelections(&text, result.DesiredSelections)
	displayInvocations(&text, result.ApplyInvocations, result.ApplyInvocationLimit)
	displayCompaction(&text, result.Compacted)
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
			label := block.ID
			if block.Description != "" {
				label = block.Description + " (" + block.ID + ")"
			}
			text.lines([]string{fmt.Sprintf("%d. %s %s", block.Position, label, block.State)})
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
		if len(stage.Objects) != 0 {
			text.fields(field{Label: "Objects", Value: strings.Join(stage.Objects, ", ")})
		} else {
			text.fields(field{Label: "From stage", Value: floor})
		}
	}
}
