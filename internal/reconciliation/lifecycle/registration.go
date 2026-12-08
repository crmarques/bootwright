package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// registration is what a transition's registration left, as far as the
// invocation that attempted it can prove.
type registration int

const (
	// notRegistered is proved: nothing names the operation, so whatever the
	// invocation bound or raised for it is owned by nothing.
	notRegistered registration = iota
	// registered is proved: the index names the operation, or the operation a
	// continuation re-opened is running again.
	registered
	// possiblyRegistered is an index write that failed where it may have
	// landed, so the operation it wrote may own everything raised for it.
	possiblyRegistered
)

// registering is what one invocation's registration did as it went, so an
// outcome that provably registered nothing gives back exactly what it raised
// and nothing a newer invocation raised since.
type registering struct {
	outcome   registration
	operation string
	// raised reports that the running evidence is this invocation's to give
	// back: running evidence it attempted may have landed, whether or not
	// its publication reported success, or it claimed a directory under
	// running evidence it found, which makes every older claim refuse.
	raised bool
	// before and intent are the mutation records this invocation read and
	// then published, or may have published, for the operation; it restores
	// the evidence only while one of them still stands.
	before, intent reconciliation.MutationRecord
	// known are the operation directories read before anything was raised,
	// with the one this invocation claimed or registered. A reclaim only
	// removes directories, so one beyond them is a newer invocation's claim,
	// and the evidence is then that invocation's.
	known []string
}

// survey reads the operation directories before anything is raised.
func (r *registering) survey(ctx context.Context, store OperationStore) error {
	claimed, err := store.Claimed(ctx)
	if err != nil {
		return err
	}
	r.known = claimed
	return nil
}

// newer reports whether a directory exists that this invocation neither read
// nor created.
func (r *registering) newer(claimed []string) bool {
	return slices.ContainsFunc(claimed, func(directory string) bool { return !slices.Contains(r.known, directory) })
}

// allocate picks an operation identity no directory holds, and counts it as
// this invocation's own before anything creates it, so a creation that fails
// part way is never mistaken for a newer claim.
func (s Service) allocate(record *registering) (string, error) {
	identity, err := reconciliation.AllocateOperationID(s.options.Entropy, func(candidate string) bool {
		return slices.Contains(record.known, candidate)
	})
	if err != nil {
		return "", err
	}
	record.known = append(record.known, identity)
	return identity, nil
}

func impliedEvidence(verb reconciliation.Verb, state reconciliation.OperationState, staged bool) (reconciliation.Evidence, error) {
	return reconciliation.EvidenceFor(verb, state, staged)
}

func readsAs(view View, evidence reconciliation.Evidence) bool {
	read, readable := reconciliation.ReadEvidence(view.Evidence())
	return readable && read == evidence
}

// advance is the mutation record one generation after the held one, naming
// operation in evidence, unless the held record already states it for that
// operation, or for any when operation is empty. Over a record it cannot read
// it starts again after the initial generation, as the store admits only
// there.
func advance(view View, operation string, evidence reconciliation.Evidence) (reconciliation.MutationRecord, bool, error) {
	held, readable := reconciliation.ReadMutationRecord(view.Evidence())
	if !readable {
		held = reconciliation.InitialMutationRecord()
	} else if held.Evidence() == evidence && (operation == "" || held.OperationID == operation) {
		return held, false, nil
	}
	next, err := held.Advance(operation, evidence)
	return next, err == nil, err
}

func publishRecord(ctx context.Context, tx Transaction, record reconciliation.MutationRecord) error {
	data, err := record.Bytes()
	if err != nil {
		return err
	}
	return tx.PublishEvidence(ctx, data)
}

// publishEvidence advances the mutation record to evidence for operation.
func publishEvidence(ctx context.Context, tx Transaction, operation string, evidence reconciliation.Evidence) error {
	next, publish, err := advance(tx, operation, evidence)
	if err != nil || !publish {
		return err
	}
	return publishRecord(ctx, tx, next)
}

// raise publishes the running evidence of verb, naming operation, before the
// step it protects, unless the context already reads so for it, and records
// the attempt and the record it publishes first.
func (s Service) raise(ctx context.Context, tx Transaction, verb reconciliation.Verb, operation string, record *registering) error {
	running, err := impliedEvidence(verb, reconciliation.OperationRunning, false)
	if err != nil {
		return err
	}
	next, publish, err := advance(tx, operation, running)
	if err != nil || !publish {
		return err
	}
	held, _ := reconciliation.ReadMutationRecord(tx.Evidence())
	record.raised, record.before, record.intent = true, held, next
	return publishRecord(ctx, tx, next)
}

// protect re-proves, reclaims idle claims, and claims a fresh apply before raising its evidence.
// An interrupted claim may already exclude older applies; its listing determines who must
// restore the evidence if registration fails.
func (s engine) protect(ctx context.Context, name string, decided operationPlan, record *registering, check func(View) error) (operationPlan, error) {
	protected := decided
	err := s.mutateAdmitted(ctx, name, check, func(tx Transaction) error {
		store := s.store(tx)
		if _, err := s.verifyFreshApply(ctx, tx, store, decided); err != nil {
			return err
		}
		reclaim(ctx, tx, store)
		if err := record.survey(ctx, store); err != nil {
			return err
		}
		held, _ := reconciliation.ReadMutationRecord(tx.Evidence())
		record.before, record.intent = held, held
		identity, err := s.allocate(record)
		if err != nil {
			return err
		}
		candidate := operationstore.Operation{ID: identity, Verb: decided.verb, Predecessor: decided.predecessor, Restores: decided.restores}
		if err := s.admitInvocation(ctx, tx, store, candidate, decided.plan, true); err != nil {
			return err
		}
		if err := store.ClaimAdding(ctx, identity, decided.plan, decided.predecessor, decided.restores); err != nil {
			claimed, listed := store.Claimed(recordingContext(ctx))
			record.raised = listed != nil || slices.Contains(claimed, identity)
			return atTheBound(ctx, tx, store, reconciliation.Apply, err)
		}
		record.raised = true
		if err := s.raise(ctx, tx, reconciliation.Apply, identity, record); err != nil {
			return err
		}
		claimed, err := store.Claimed(ctx)
		if err != nil {
			return err
		}
		protected.basis.evidence, protected.basis.claimed, protected.basis.claims = tx.Evidence(), identity, claimed
		return nil
	})
	if err != nil {
		return decided, err
	}
	return protected, nil
}

// verifyFreshApply re-proves the planned basis and input under the lease.
func (s engine) verifyFreshApply(ctx context.Context, tx Transaction, store OperationStore, decided operationPlan) (operationstore.Operation, error) {
	changed := func(current basis) error { return s.contextChanged(decided, decided.basis, current) }
	previous, _, _, err := s.verifyBasis(ctx, store, decided.basis, changed)
	if err != nil {
		return operationstore.Operation{}, err
	}
	current := decided.basis
	current.revision, current.input = tx.Identity().Revision, inputDigest(tx)
	if current.revision != decided.basis.revision || current.input != decided.basis.input {
		return operationstore.Operation{}, changed(current)
	}
	return previous, nil
}

// publish registers the operation and records whether it did. A registration
// that failed is read back: an index that provably does not name the operation
// registered nothing, and one that names it, or that cannot be read, may have.
// A registration that landed reclaims every claim that holds nothing before
// the lock is released. The index then names an operation no earlier decision
// read, so every fresh apply planned before it refuses at its re-proof whether
// or not its claim is still listed, and none claims again before it decides
// from this one. The claims running evidence kept beside a reservation no
// operation owned go here, rather than toward the bound this operation's
// removal registers under.
func (s Service) publish(ctx context.Context, store OperationStore, operation operationstore.Operation, plan reconciliation.Plan, record *registering) error {
	err := store.Register(ctx, operation, plan)
	if err == nil {
		record.outcome, record.operation = registered, operation.ID
		_, _ = store.Reclaim(ctx)
		return nil
	}
	if index, read := store.Index(recordingContext(ctx)); read != nil || index.Current == operation.ID {
		record.outcome = possiblyRegistered
	}
	return err
}

// atTheBound gives a refusal at the retained-operation bound the exits that
// exist, which only the context it was raised for decides, and returns any
// other error as it is.
func atTheBound(ctx context.Context, view View, store OperationStore, verb reconciliation.Verb, err error) error {
	reported := diagnostics.Of(err)
	switch {
	case len(reported) != 1:
		return err
	case operationstore.AtTheBound(err):
		return remedied(reported[0], retainedExit(ctx, view, store, verb))
	case operationstore.AtTheLedger(err):
		return remedied(reported[0], ledgerExit(view))
	}
	return err
}

func remedied(reported diagnostics.Diagnostic, remediation string) error {
	reported.Remediation = remediation
	return &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{reported}}
}

// retainedExit is the remedy of a refusal at the retained-operation bound. No
// command prunes the operations a context retains, so it names the exits that
// exist, from what a destroy would still free and from the guard's own reading
// of the evidence. A fresh apply refused beside evidence the guard does not
// read as pristine names the destroy that removes or releases what that
// evidence protects, which a deletion would have to abandon; the apply
// repeated after it fits or refuses again. A removal refused there
// is that destroy, so it names, as a fresh apply with nothing left to free
// does, the deletion the guard admits and the init that creates the context
// again. Over evidence the guard cannot read, either verb names that
// deletion and init: the guard admits only the orphan acknowledgement there,
// which cannot list what it abandons.
func retainedExit(ctx context.Context, view View, store OperationStore, verb reconciliation.Verb) string {
	evidence, readable := reconciliation.ReadEvidence(view.Evidence())
	name := view.Identity().Name
	if readable && verb == reconciliation.Apply && removalRoom(ctx, store) {
		if evidence != reconciliation.PristineEvidence() {
			return "remove what the context owns with bootwright destroy --context " + name + ", then repeat the apply"
		}
	}
	return recreation(view)
}

func removalRoom(ctx context.Context, store OperationStore) bool {
	room, err := store.RoomFor(ctx, reconciliation.Destroy)
	return room || err != nil
}

func ledgerExit(view View) string {
	evidence, readable := reconciliation.ReadEvidence(view.Evidence())
	name := view.Identity().Name
	if readable && evidence != reconciliation.PristineEvidence() {
		return "take back what the context owns with bootwright destroy --context " + name + ", which frees no apply invocation; then delete the context with " +
			"bootwright context delete --name " + name + " --purge, then create it again with bootwright context init --name " + name + " from its original configuration and input"
	}
	return recreation(view)
}

func recreation(view View) string {
	name := view.Identity().Name
	if command, _ := deletionCommand(view); strings.HasSuffix(command, " "+allowOrphans) {
		return deletionExit(view) + ", then create the context again under another name, with bootwright context init --name <new-name> from its original configuration and input; " +
			"remove the abandoned objects by hand and never use " + name + " for a context again, on this controller or on another that shares a provider host, because that name reads them as its own"
	}
	return deletionExit(view) + ", then create it again with bootwright context init --name " + name + " from its original configuration and input"
}

// unregistered gives back what a registration that provably did not happen
// raised, and reports cause with any restoration that failed beside it. The
// binding goes only when this invocation created it, a fresh removal's rebind
// included: releasing a reopened one would leave effects no later removal can
// present the material for. A
// release that fails leaves the binding for the next registration or destroy
// to collect, so it never hides the failure being reported.
func (s Service) unregistered(ctx context.Context, name string, decided operationPlan, created string, record *registering, cause error) error {
	recording := recordingContext(ctx)
	if decided.fresh {
		for _, binding := range joinBindings(decided.rebound.issued(), created) {
			_, _ = s.binder.Release(recording, custody.BindingRequest{ContextName: name, BindingID: binding})
		}
	}
	return beside(cause, s.restoreEvidence(ctx, name, record))
}

// restoreEvidence publishes, in its own transaction, the evidence the index
// implies now, once the running evidence is this invocation's to give back and
// while no newer claim has taken it since: the implied evidence of the operation the
// index names, read again, or pristine for none. Running evidence stays while
// the index names no operation or a completed removal and the context holds a
// reservation, because those reservations are what an interrupted registration
// published and no operation owns them: the evidence keeps the context from
// being deleted until a destroy or the next apply releases them. Pristine
// evidence reclaims the claim this invocation left, with every other claim
// that holds nothing.
func (s Service) restoreEvidence(ctx context.Context, name string, record *registering) error {
	if !record.raised {
		return nil
	}
	wait, ctx := ctx, recordingContext(ctx)
	return s.workspace.AwaitLifecycle(wait, name, func(tx Transaction) error {
		store := s.store(tx)
		claimed, err := store.Claimed(ctx)
		if err != nil || record.newer(claimed) {
			return err
		}
		if held, readable := reconciliation.ReadMutationRecord(tx.Evidence()); !readable || held != record.intent && held != record.before {
			return nil
		}
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		current := operationstore.Operation{Verb: reconciliation.Destroy, State: reconciliation.OperationDone}
		if index.Current != "" {
			if current, err = store.ReadOperation(ctx, index.Current); err != nil {
				return err
			}
		}
		if current.Verb == reconciliation.Destroy && current.State == reconciliation.OperationDone && !staged(current) && holdsReservation(tx) {
			return nil
		}
		implied, err := impliedEvidence(current.Verb, current.State, staged(current))
		if err != nil {
			return err
		}
		if err := publishEvidence(ctx, tx, current.ID, implied); err != nil {
			return err
		}
		reclaim(ctx, tx, store)
		return nil
	})
}

// reclaim removes, once the evidence reads pristine or trimmed and while the
// transaction that published it still holds the lock, every claim that holds
// nothing. Such a claim is an apply that never registered, so without this
// each refused retry would keep one toward the retained-operation bound until
// even a removal could not register. Removing one only under resting evidence,
// or once a registration moved the index (publish), keeps a claim's directory
// a proof: every raise over no operation, a completed removal or a trimmed
// context claims first, so the claim that raised the evidence stays listed
// while that evidence stands, and an apply in flight still refuses on it.
// Reclaiming is housekeeping, so one that fails refuses nothing and leaves the
// rest for the next resting publication, settling destroy or registration.
func reclaim(ctx context.Context, tx Transaction, store OperationStore) {
	pristine, err := impliedEvidence(reconciliation.Destroy, reconciliation.OperationDone, false)
	if err != nil {
		return
	}
	resting, err := impliedEvidence(reconciliation.Destroy, reconciliation.OperationDone, true)
	if err != nil || !readsAs(tx, pristine) && !readsAs(tx, resting) {
		return
	}
	_, _ = store.Reclaim(ctx)
}

// beside reports a failed restoration after the error that caused it.
func beside(cause, restoration error) error {
	if restoration == nil {
		return cause
	}
	if len(diagnostics.Of(cause)) != 0 && len(diagnostics.Of(restoration)) != 0 {
		return withCause(cause, restoration)
	}
	return errors.Join(cause, restoration)
}

// held reads the bindings a context holds before an invocation's first
// transaction. Collecting them is housekeeping no transition depends on, so a
// listing that fails collects nothing rather than refusing a transition that
// may need no material from that store at all.
func (s Service) held(ctx context.Context, name string) []string {
	listed, err := s.binder.Bindings(ctx, custody.BindingsRequest{ContextName: name})
	if err != nil {
		return nil
	}
	return listed
}

// collect releases every binding the context held before this invocation
// began that it neither keeps nor released itself. Only an invocation whose
// registration or pristine publication moved the index or lowered the
// evidence collects, so each in-flight transition that might still register
// one of these bindings refuses at its own re-proof. The releases are made
// even once the invocation is interrupted, and a release that fails leaves its
// binding for the next registration or destroy.
func (s Service) collect(ctx context.Context, name string, held, keep []string) {
	for _, binding := range held {
		if !slices.Contains(keep, binding) {
			_, _ = s.binder.Release(recordingContext(ctx), custody.BindingRequest{ContextName: name, BindingID: binding})
		}
	}
}

// unclaimed decides a destroy of a context holding no operation. Evidence no
// interrupted registration leaves, or an operation directory that lists block
// records, is state no index accounts for, which the destroy refuses without
// writing anything, even beside pristine evidence. Otherwise it settles while
// nothing claims the context: pristine evidence and no reservation. Running
// evidence, or a reservation beside pristine evidence, is what a registration
// interrupted before the index named its operation leaves, so the destroy
// releases it.
func unclaimed(ctx context.Context, view View, store decisionRecords) (operationPlan, error) {
	if err := refuseUnindexed(ctx, view, store); err != nil {
		return operationPlan{}, err
	}
	pristine, err := impliedEvidence(reconciliation.Destroy, reconciliation.OperationDone, false)
	if err != nil {
		return operationPlan{}, err
	}
	if readsAs(view, pristine) && !holdsReservation(view) {
		return settledDestroy(ctx, store, operationPlan{noop: true, verb: reconciliation.Destroy}), nil
	}
	return operationPlan{unclaimed: true, verb: reconciliation.Destroy, basis: basis{evidence: view.Evidence()}}, nil
}

// settledDestroy marks a destroy that settles beside a claim that holds
// nothing. An apply stopped after its claim and before its running evidence
// landed leaves one under pristine evidence that no restoration follows, so
// without this only a later registration would reclaim it, and applies refused
// at the retained-operation bound register nothing. A listing that fails marks
// nothing, because reclaiming is housekeeping no verb is refused for.
func settledDestroy(ctx context.Context, store decisionRecords, decided operationPlan) operationPlan {
	idle, err := store.Idle(ctx)
	decided.idle = err == nil && len(idle) != 0
	return decided
}

// reclaimIdle gives a destroy that settled beside a claim that holds nothing a
// transaction that only reclaims, once the evidence still reads pristine under
// the lock. It changes no evidence, reservation or binding, so the destroy
// still reports only that it settled, and a transaction or reclaim that fails
// refuses nothing and leaves the claim for the next one.
func (s Service) reclaimIdle(ctx context.Context, name string) {
	_ = s.workspace.MutateLifecycle(ctx, name, func(tx Transaction) error {
		reclaim(ctx, tx, s.store(tx))
		return nil
	})
}

// refuseUnindexed refuses what a context holding no operation holds that no
// index accounts for, before a verb over it settles, releases or registers.
// Neither verb has a way on from there, so the refusal names the deletion of
// the context.
func refuseUnindexed(ctx context.Context, view View, store decisionRecords) error {
	entries, err := unindexed(ctx, view, store)
	if err != nil || len(entries) == 0 {
		return err
	}
	return engineUnindexedRecords.Fail(
		"the context holds operation records or evidence that no index names: "+strings.Join(entries, ", "),
		deletionExit(view))
}

// unindexed names, beside no operation, evidence that neither reads pristine
// nor reads as the running evidence an interrupted registration leaves, and
// each operation directory that lists a block record. No index names such a
// directory, so it is an operation whose index was lost rather than a claim or
// an interrupted registration, and its effects may be on a host.
func unindexed(ctx context.Context, view View, store decisionRecords) ([]string, error) {
	pristine, err := impliedEvidence(reconciliation.Destroy, reconciliation.OperationDone, false)
	if err != nil {
		return nil, err
	}
	running, err := impliedEvidence(reconciliation.Apply, reconciliation.OperationRunning, false)
	if err != nil {
		return nil, err
	}
	entries := []string{}
	if !readsAs(view, pristine) && !readsAs(view, running) {
		entries = append(entries, "the mutation evidence "+evidenceReading(view.Evidence()))
	}
	claimed, err := store.Claimed(ctx)
	if err != nil {
		return nil, err
	}
	for _, directory := range claimed {
		started, err := store.Started(ctx, directory)
		if err != nil {
			return nil, err
		}
		if started {
			entries = append(entries, "the operation directory "+directory+" lists block records")
		}
	}
	return entries, nil
}

// evidenceReading names a recognized record by its operation and ownership
// and the operation it names, and evidence of no bytes as absent or empty,
// since a ready context's store reads absent evidence as empty.
func evidenceReading(data []byte) string {
	if len(data) == 0 {
		return "is absent or empty"
	}
	record, readable := reconciliation.ReadMutationRecord(data)
	if !readable {
		return "reads an unrecognized record"
	}
	reading := "reads " + string(record.Operation) + " and " + string(record.Ownership)
	if record.OperationID != "" {
		reading += " for " + record.OperationID
	}
	return reading
}

// releaseUnclaimed gives back what an interrupted registration left. Under the
// exclusive lock it re-proves that the context still holds no operation, the
// evidence it was decided from and no started operation directory, then
// releases the context's reservations and publishes pristine evidence; only
// then does it release every binding the context held before it began. Any
// fresh apply still in flight raised the evidence this lowers, or claims a
// directory that raises it again, so it refuses before it can register a
// binding released here.
func (s engine) releaseUnclaimed(ctx context.Context, name string, decided operationPlan) error {
	held := s.held(ctx, name)
	err := s.workspace.MutateLifecycle(ctx, name, func(tx Transaction) error {
		store := s.store(tx)
		changed := func(current basis) error { return s.contextChanged(decided, decided.basis, current) }
		if _, _, _, err := s.verifyBasis(ctx, store, decided.basis, changed); err != nil {
			return err
		}
		if current := tx.Evidence(); !bytes.Equal(current, decided.basis.evidence) {
			moved := decided.basis
			moved.evidence = current
			return changed(moved)
		}
		if err := refuseUnindexed(ctx, tx, store); err != nil {
			return err
		}
		if err := releaseHeld(ctx, tx); err != nil {
			return err
		}
		if err := publishEvidence(ctx, tx, "", reconciliation.PristineEvidence()); err != nil {
			return err
		}
		reclaim(ctx, tx, store)
		return nil
	})
	if err != nil {
		return err
	}
	s.collect(ctx, name, held, nil)
	return nil
}
