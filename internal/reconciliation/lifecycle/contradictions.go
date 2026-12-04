package lifecycle

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const failedWithoutFailure = "the apply records failed, yet no block records the failure"

// deletionExit is the remedy of the record states neither verb acts on: a lost
// index beside what no index accounts for, and a completed removal holding a
// block that is not done. Deleting the context is their only exit, so the
// remedy names the deletion the context guard admits, from the guard's own
// reading of the evidence: evidence read as pristine admits a plain deletion,
// and any other it reads protects the context, so the deletion must
// acknowledge the objects it abandons. Over evidence the guard cannot read only
// that acknowledgement deletes the context, and it cannot list what it
// abandons.
func deletionExit(view View) string {
	command, readable := deletionCommand(view)
	switch {
	case !readable:
		return "abandon the context with " + command + ", which cannot list what it may still own"
	case strings.HasSuffix(command, " "+allowOrphans):
		return "delete the context with " + command + ", which abandons what it may still own"
	}
	return "delete the context with " + command
}

const allowOrphans = "--allow-orphans"

// deletionCommand is the deletion the context guard admits, from its own
// reading of the evidence: a plain one over pristine evidence, and otherwise
// the orphan acknowledgement. It reports false over evidence the guard cannot
// read, whose acknowledged deletion cannot list what it abandons. Status
// offers it where deletionExit names it.
func deletionCommand(view View) (string, bool) {
	command := "bootwright context delete --name " + view.Identity().Name + " --purge"
	evidence, readable := reconciliation.ReadEvidence(view.Evidence())
	if !readable || evidence != reconciliation.PristineEvidence() {
		command += " " + allowOrphans
	}
	return command, readable
}

// refuseContradictions refuses the removal of an incomplete apply whose records
// prove it started a block they no longer show as started. Such a block reads
// back as pending, so a removal planned from these records would skip it, leave
// its effect in place and then release the binding that effect needs. It reads
// only, under the lock the decision holds, before anything is presented,
// bound, probed, registered or released.
func refuseContradictions(ctx context.Context, store decisionRecords, contextName string, operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState, attempts map[string]int) error {
	lost, err := store.LostBlockRecords(ctx, operation.ID, frozen)
	if err != nil {
		return err
	}
	entries := contradictions(operation, frozen, states, attempts, lost)
	if len(entries) == 0 {
		return nil
	}
	return engineRecordsContradict.Fail(
		"the incomplete apply "+operation.ID+" holds records that contradict what it started, and a removal that skipped such a block would leave its effect in place: "+strings.Join(entries, ", "),
		reviewStatus(contextName))
}

// contradictions names what an apply's own records prove impossible, per block
// in frozen order and then for the operation: a block that is not done while a
// direct dependent of it started, since a block starts only once every
// dependency is done and a done block never changes; a block that lost its
// record beside an attempt of it, since a start publishes the block record
// first; and a failed apply holding a block that is not done, yet no failed or
// unknown block, since an operation is recorded from its block records alone
// (F09-06). A failed apply whose blocks are all done is no contradiction: its
// record lags them, and a removal takes back its whole frozen plan.
func contradictions(operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState, attempts map[string]int, lost []string) []string {
	read := func(id string) reconciliation.BlockState {
		if state := states[id]; state != "" {
			return state
		}
		return reconciliation.BlockPending
	}
	entries := []string{}
	accounted := false
	for _, block := range frozen.Blocks {
		state := read(block.ID)
		switch {
		case state == reconciliation.BlockFailed, state == reconciliation.BlockUnknown:
			accounted = true
		}
		if state != reconciliation.BlockDone {
			for _, dependent := range frozen.Blocks {
				if slices.Contains(dependent.Dependencies, block.ID) && read(dependent.ID) != reconciliation.BlockPending {
					entries = append(entries, block.ID+" ("+string(state)+", yet "+dependent.ID+", which depends on it, started)")
					break
				}
			}
		}
		if slices.Contains(lost, block.ID) {
			entries = append(entries, lostRecord(block.ID))
		}
	}
	if operation.State == reconciliation.OperationFailed && !accounted && pendingRemains(frozen, states) {
		entries = append(entries, failedWithoutFailure)
	}
	return entries
}

func lostRecord(block string) string {
	return block + " (no block record, yet an attempt of it is recorded)"
}

// refuseUncontinuable refuses a continuation over records that contradict what
// its operation started, before it restores, raises or marks anything: a block
// that lost its record beside an attempt of it, whose start would refuse
// rather than skip the observation an effect that may have begun requires. A
// failed apply whose every block is done never reaches it, because its own
// verb finalizes it first.
func refuseUncontinuable(ctx context.Context, store decisionRecords, capabilities CapabilityResolver, view View, operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState) error {
	entries, err := uncontinuable(ctx, store, operation, frozen)
	if err != nil || len(entries) == 0 {
		return err
	}
	remedy := reviewStatus(view.Identity().Name)
	if operation.Verb == reconciliation.Destroy {
		tokens, err := replacingTokens(ctx, capabilities, frozen, states)
		switch {
		case err != nil:
			return err
		case len(tokens) == 0:
			remedy += "; no removal continues or replaces it, so the only exit is to " + deletionExit(view)
		default:
			remedy += "; no removal continues it, and only a fresh destroy naming one of " + strings.Join(tokens, ", ") + ", which its plan does not hold, replaces it; otherwise " + deletionExit(view)
		}
	}
	return engineRecordsContradict.Fail(
		"the incomplete "+string(operation.Verb)+" "+operation.ID+" holds records that contradict what it started, so it cannot be continued: "+strings.Join(entries, ", "),
		remedy)
}

func uncontinuable(ctx context.Context, store decisionRecords, operation operationstore.Operation, frozen reconciliation.Plan) ([]string, error) {
	lost, err := store.LostBlockRecords(ctx, operation.ID, frozen)
	if err != nil {
		return nil, err
	}
	entries := make([]string, 0, len(lost))
	for _, block := range lost {
		entries = append(entries, lostRecord(block))
	}
	return entries, nil
}

// recordContradictions names everything the current operation's records
// contradict, as the refusals that point at bootwright status name it: each
// block a completed operation's records do not show done, what an incomplete
// apply's records prove impossible and an incomplete apply that started no
// block although its own state says it did, and each block of a running or
// unknown removal that lost its record beside an attempt of it. A failed
// removal holding a block not done is replaced by a fresh removal, which reads
// no block record of it, so a record it lost contradicts nothing that follows.
func recordContradictions(ctx context.Context, store decisionRecords, operation operationstore.Operation, frozen reconciliation.Plan, states map[string]reconciliation.BlockState, attempts map[string]int) ([]string, error) {
	if operation.State == reconciliation.OperationDone {
		return unfinishedOver(ctx, store, operation, frozen, states)
	}
	if operation.Verb == reconciliation.Destroy {
		if nextAction(operation, frozen, states) == string(reconciliation.Destroy) {
			return []string{}, nil
		}
		return uncontinuable(ctx, store, operation, frozen)
	}
	lost, err := store.LostBlockRecords(ctx, operation.ID, frozen)
	if err != nil {
		return nil, err
	}
	entries := contradictions(operation, frozen, states, attempts, lost)
	if len(reconciliation.OwnedSubset(frozen, states).Blocks) == 0 && !mayHaveStartedNothing(operation) {
		entries = append(entries, "the apply records "+string(operation.State)+", yet no block of it started")
	}
	return entries, nil
}
