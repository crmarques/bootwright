package lifecycle

import (
	"context"
	"fmt"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type History struct {
	Current, Selected string
	Operations        []HistoryOperation
	Selections        contexts.SelectionHistory
	Invocations       []HistoryInvocation
	InvocationHorizon int
	Contradictions    []string
	Summary           *operationstore.HistorySummary
	Filtered          bool
	MissingOperation  string
	linkedRevisions   map[string]bool
}

func (h *History) LinksToRevision(revision string) bool {
	if h.Filtered {
		return h.linkedRevisions[revision]
	}
	return slices.ContainsFunc(h.Operations, func(op HistoryOperation) bool { return op.Revision == revision })
}

// filter runs only after the complete linked history has been verified.
func (h *History) filter(id string, failed bool) {
	if id == "" && !failed {
		return
	}
	h.Filtered = true
	h.linkedRevisions = make(map[string]bool, len(h.Operations))
	for _, operation := range h.Operations {
		h.linkedRevisions[operation.Revision] = true
	}
	if id != "" {
		h.Operations = slices.DeleteFunc(h.Operations, func(op HistoryOperation) bool { return op.ID != id })
		if len(h.Operations) == 0 {
			h.MissingOperation = id
		}
	}
	if !failed {
		return
	}
	for i := range h.Operations {
		operation := &h.Operations[i]
		for j := range operation.Blocks {
			block := &operation.Blocks[j]
			block.Attempts = slices.DeleteFunc(block.Attempts, func(attempt operationstore.HistoryAttempt) bool {
				return attempt.Phase != "start-uncommitted" && attempt.Outcome != reconciliation.OutcomeFailed && attempt.Outcome != reconciliation.OutcomeUnknown
			})
		}
		operation.Blocks = slices.DeleteFunc(operation.Blocks, func(block HistoryBlock) bool { return len(block.Attempts) == 0 })
	}
	h.Operations = slices.DeleteFunc(h.Operations, func(op HistoryOperation) bool { return len(op.Blocks) == 0 })
}

type HistoryInvocation struct {
	Receipt    operationstore.JournalReceipt
	Operations []string
}

type HistoryOperation struct {
	ID, Revision                            string
	PreviousPublished                       string
	Source, Replaces, Predecessor, Restores string
	Stage                                   *HistoryStage
	Build                                   string
	PlanDigest                              string
	Verb                                    reconciliation.Verb
	State                                   reconciliation.OperationState
	Blocks                                  []HistoryBlock
	Created, Updated                        string
}

type HistoryStage struct {
	Floor    reconciliation.Stage
	Clusters []string
	Objects  []string
}

type HistoryBlock struct {
	Position    int
	Description string
	ID          string
	State       reconciliation.BlockState
	Basis       string
	Attempts    []operationstore.HistoryAttempt
}

type historyReader struct {
	store   OperationStore
	context string
	visits  map[string]operationstore.Operation
	open    map[string]bool
	result  *History
	entries int
}

func (s Service) history(ctx context.Context, identity ContextIdentity, selections contexts.SelectionHistory, area operationstore.Area, journal JournalRead) (*History, error) {
	store := s.options.Operations(area, nil)
	index, err := store.Index(ctx)
	if err != nil {
		return nil, err
	}
	history := &History{Current: index.Current, Selected: identity.Revision, Operations: []HistoryOperation{}, Selections: selections, Invocations: []HistoryInvocation{}}
	if index.Summary != "" {
		summary, _, err := store.Summary(ctx)
		if err != nil {
			return nil, err
		}
		history.Summary = &summary
	}
	view := readJournal(ctx, journal)
	history.InvocationHorizon, history.Contradictions = view.Oldest, view.Contradictions
	for _, receipt := range view.Receipts {
		history.Invocations = append(history.Invocations, HistoryInvocation{Receipt: receipt, Operations: []string{}})
	}
	reader := historyReader{store: store, context: identity.Name, result: history,
		visits: map[string]operationstore.Operation{}, open: map[string]bool{}}
	walkErr := reader.visit(ctx, index.Current, "")
	if walkErr == nil {
		walkErr = reader.visit(ctx, index.Update, reconciliation.Update)
	}
	latest, err := store.Index(ctx)
	if err != nil {
		return nil, err
	}
	if latest != index {
		return nil, operationstore.HistoryMoved()
	}
	if walkErr != nil {
		return nil, walkErr
	}
	return history, nil
}

// retained finds a readable admission; one compacted or damaged is not linked.
func (h *History) retained(sequence int) *HistoryInvocation {
	index, found := slices.BinarySearchFunc(h.Invocations, sequence, func(invocation HistoryInvocation, sequence int) int {
		return invocation.Receipt.Sequence - sequence
	})
	if sequence == 0 || !found {
		return nil
	}
	return &h.Invocations[index]
}

func (h *History) link(sequence int, operation string, verb reconciliation.Verb) error {
	invocation := h.retained(sequence)
	if invocation == nil {
		return nil
	}
	if !journalVerbOf(invocation.Receipt.Admission.Verb, verb) {
		contradiction := fmt.Sprintf("operation %s (%s) names command #%d, whose admission %s records %s", operation, verb, sequence,
			operationstore.JournalAdmissionEvent(sequence), invocation.Receipt.Admission.Verb)
		if !slices.Contains(h.Contradictions, contradiction) {
			h.Contradictions = append(h.Contradictions, contradiction)
		}
		return nil
	}
	if !slices.Contains(invocation.Operations, operation) {
		invocation.Operations = append(invocation.Operations, operation)
	}
	return nil
}

func journalVerbOf(journalled string, verb reconciliation.Verb) bool {
	if verb == reconciliation.Destroy {
		return journalled == string(reconciliation.Destroy)
	}
	if verb == reconciliation.Update && journalled == string(reconciliation.Destroy) {
		return true
	}
	return journalled == "apply" || journalled == "prepare"
}

func (r *historyReader) visit(ctx context.Context, id string, verb reconciliation.Verb) error {
	if id == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.open[id] {
		return damagedHistory("a cycle links the recorded operations")
	}
	if prior, found := r.visits[id]; found {
		if verb != "" && prior.Verb != verb {
			return damagedHistory("a link names an operation of the wrong kind")
		}
		return nil
	}
	if len(r.visits) >= operationstore.MaxOperations {
		return damagedHistory("the linked history exceeds the operation limit")
	}
	operation, err := r.store.ReadOperation(ctx, id)
	if err != nil {
		return err
	}
	if operation.Context != r.context || (verb != "" && operation.Verb != verb) {
		return damagedHistory("a link names an operation of the wrong context or kind")
	}
	r.visits[id], r.open[id] = operation, true
	sourceVerb := reconciliation.Apply
	if operation.Verb == reconciliation.Apply {
		sourceVerb = ""
	}
	for _, link := range []struct {
		id   string
		verb reconciliation.Verb
	}{
		{operation.PreviousPublished, ""},
		{operation.Predecessor, reconciliation.Apply},
		{operation.Restores, reconciliation.Destroy},
		{operation.Source, sourceVerb},
		{operation.Replaces, reconciliation.Destroy},
	} {
		if err := r.visit(ctx, link.id, link.verb); err != nil {
			return err
		}
	}
	if update := operation.Update; update != nil {
		if err := r.visit(ctx, update.Prior, reconciliation.Update); err != nil {
			return err
		}
	}
	if operation.Restores != "" && !operationstore.RestoresApply(r.visits[operation.Restores], operation.Predecessor) {
		return damagedHistory("a restore link names no completed staged destroy of its predecessor")
	}
	if operation.Replaces != "" && r.visits[operation.Replaces].Source != operation.Source {
		return damagedHistory("a replacement removal names a different source")
	}
	delete(r.open, id)
	return r.appendOperation(ctx, operation)
}

func (r *historyReader) appendOperation(ctx context.Context, operation operationstore.Operation) error {
	plan, err := r.store.ReadPlan(ctx, operation.ID)
	if err != nil {
		return err
	}
	digest, err := plan.Digest()
	if err != nil {
		return err
	}
	if plan.Verb != operation.Verb || digest != operation.PlanDigest {
		return damagedHistory("an operation contradicts its frozen plan")
	}
	entry := HistoryOperation{ID: operation.ID, Revision: operation.Revision, Verb: operation.Verb,
		PreviousPublished: operation.PreviousPublished, State: operation.State, Created: operation.Created, Updated: operation.Updated, Blocks: []HistoryBlock{},
		Source: operation.Source, Replaces: operation.Replaces, Predecessor: operation.Predecessor, Restores: operation.Restores,
		Build: operationstore.BuildIdentity(operation.Executable), PlanDigest: digest}
	if stage := operation.Stage; stage != nil {
		entry.Stage = &HistoryStage{Floor: stage.Floor, Clusters: slices.Clone(stage.Clusters), Objects: slices.Clone(stage.Objects)}
	}
	for i := range r.result.Invocations {
		invocation := &r.result.Invocations[i]
		if invocation.Receipt.Admission.Operation == operation.ID && invocation.Receipt.Admission.Phase == "" {
			if err := r.result.link(invocation.Receipt.Sequence, operation.ID, operation.Verb); err != nil {
				return err
			}
		}
	}
	if err := r.result.link(operation.Invocation, operation.ID, operation.Verb); err != nil {
		return err
	}
	for index, block := range plan.Blocks {
		history, err := r.store.AttemptHistory(ctx, operation.ID, block.ID)
		if err != nil {
			return err
		}
		r.entries += 1 + len(history.Attempts)
		if r.entries > operationstore.MaxEntries {
			return damagedHistory("the linked history exceeds the operation area entry limit")
		}
		for _, attempt := range history.Attempts {
			verb := operation.Verb
			if attempt.DuringRemoval {
				verb = reconciliation.Destroy
			}
			if err := r.result.link(attempt.Invocation, operation.ID, verb); err != nil {
				return err
			}
		}
		basis := ""
		if block.Inverse != nil {
			basis = block.Inverse.Basis
		}
		entry.Blocks = append(entry.Blocks, HistoryBlock{ID: block.ID, Position: index + 1, Description: block.Description, State: history.State, Basis: basis, Attempts: history.Attempts})
	}
	r.result.Operations = append(r.result.Operations, entry)
	return nil
}

func damagedHistory(reason string) error {
	return engineRecordsDamaged.Fail("lifecycle history cannot be read because "+reason, "")
}
