//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// lifecycleView is a coherent snapshot of everything one operation reasons
// about. Its capabilities expire with the callback that received it.
type lifecycleView struct {
	identity   lifecycle.ContextIdentity
	inputs     desiredstate.Sources
	controller prerequisites.StorageView
	evidence   []byte
	leaseMode  int
	operations *operationArea
	logs       operationstore.Area
	revision   func(context.Context, string) (desiredstate.Sources, error)
	capacity   func(context.Context) (lifecycle.InputCapacity, error)
}

func (v *lifecycleView) Identity() lifecycle.ContextIdentity   { return v.identity }
func (v *lifecycleView) Inputs() desiredstate.Sources          { return v.inputs }
func (v *lifecycleView) Controller() prerequisites.StorageView { return v.controller }
func (v *lifecycleView) Evidence() []byte                      { return slices.Clone(v.evidence) }
func (v *lifecycleView) Operations() operationstore.Area       { return v.operations }
func (v *lifecycleView) Logs() operationstore.Area             { return v.logs }

func (v *lifecycleView) MutationLease(ctx context.Context) (bool, []contexts.Holder, error) {
	if err := v.operations.available(ctx, false); err != nil {
		return false, nil, err
	}
	dir := v.operations.context
	// Flock on a leased descriptor could downgrade or release it.
	switch v.leaseMode {
	case syscall.LOCK_EX:
		return true, v.operations.store.mutationHolders(v.identity.Name, dir), nil
	case syscall.LOCK_SH:
		return false, nil, nil
	}
	active, err := probeLock(dir.File, syscall.LOCK_SH, dir.Path)
	if err != nil || !active {
		return false, nil, err
	}
	return true, v.operations.store.mutationHolders(v.identity.Name, dir), nil
}

func (v *lifecycleView) InputCapacity(ctx context.Context) (lifecycle.InputCapacity, error) {
	return v.capacity(ctx)
}

func (v *lifecycleView) Revision(ctx context.Context, id string) (desiredstate.Sources, error) {
	if v.revision == nil {
		return desiredstate.Sources{}, state("a lifecycle transaction reads only its selected input revision")
	}
	return v.revision(ctx, id)
}

func inputCapacityReader(dir *directory, record contexts.Record, active func() bool) func(context.Context) (lifecycle.InputCapacity, error) {
	return func(ctx context.Context) (lifecycle.InputCapacity, error) {
		capacity := lifecycle.InputCapacity{Selections: record.SelectionSequence, SelectionLimit: contexts.MaxSelectionReceipts, RevisionLimit: maxRevisions}
		if !active() {
			return capacity, state("bounded lifecycle capability has closed")
		}
		if err := ctx.Err(); err != nil {
			return capacity, err
		}
		input, err := kernel.OpenDirectory(dir, "desired-state")
		if err != nil {
			return capacity, safeError(err)
		}
		defer input.File.Close()
		revisions, err := kernel.OpenDirectory(input, "revisions")
		if err != nil {
			return capacity, safeError(err)
		}
		defer revisions.File.Close()
		names, err := revisionEntries(revisions, "rev-", "")
		if err != nil {
			return capacity, safeError(err)
		}
		capacity.Revisions = len(names)
		return capacity, nil
	}
}

func retainedReader(root *directory, record contexts.Record, inputs desiredstate.Sources, active func() bool) func(context.Context, string) (desiredstate.Sources, error) {
	return func(call context.Context, id string) (desiredstate.Sources, error) {
		if !active() {
			return desiredstate.Sources{}, state("bounded lifecycle capability has closed")
		}
		if !identifier(id, "rev-") {
			return desiredstate.Sources{}, state("the input revision identity is invalid")
		}
		if id == record.Revision {
			return inputs, nil
		}
		sources, err := readRetainedSnapshot(call, root, record, id)
		return sources, safeError(err)
	}
}

// lifecycleRun is the view one bounded operation outside the lifecycle holds.
// It adds the area its adapter output is retained in and nothing else: it
// publishes no evidence and registers no operation. Its shared context lease
// excludes lifecycle mutation. The caller owns the output file locks.
type lifecycleRun struct {
	*lifecycleView
	runs     *operationArea
	mutex    sync.Mutex
	released bool
}

func (r *lifecycleRun) Runs() operationstore.Area { return r.runs }

type lifecycleTransaction struct {
	lifecycleView
	base    *transaction
	stored  controllerStored
	current atomic.Pointer[controllerStored]
	context *directory
	areas   openedBundles
	// record is the context record the transaction was admitted over, which
	// every secret area it lends re-proves.
	record contexts.Record
	// lending serializes the secret areas this transaction lends: an
	// operation's blocks share it, and one area at a time may publish.
	lending sync.Mutex
	// active and guard are the capability boundary every area this operation
	// opens shares: it expires with the callback, and each access reproves that
	// the shared controller record has not changed underneath it.
	active func() bool
	guard  func(context.Context) error
}

// openedBundles collects every bundle area an opener handed out, so the
// callback that expires them closes all of them. The opener is a published
// capability reachable from an operation's concurrently running blocks, so
// what it collects is guarded here rather than by how often one caller
// happens to open a bundle.
type openedBundles struct {
	mutex sync.Mutex
	areas []*controllerBundleArea
}

func (o *openedBundles) keep(area *controllerBundleArea) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.areas = append(o.areas, area)
}

func (o *openedBundles) closeAll() {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	for _, area := range o.areas {
		area.close()
	}
	o.areas = nil
}

// find answers with the open area of one reservation, so a caller that already
// opened it works through the same handle rather than a second one.
func (o *openedBundles) find(id string) *controllerBundleArea {
	return o.findArea(id, false)
}

func (o *openedBundles) writer(id string) *controllerBundleArea {
	return o.findArea(id, true)
}

func (o *openedBundles) findArea(id string, publication bool) *controllerBundleArea {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	for _, area := range o.areas {
		if area.reservation.ID == id && area.dir != nil && (!publication || area.writeAllowed) {
			return area
		}
	}
	return nil
}

func lifecycleRecord(registry contexts.Registry, name string) (contexts.Record, error) {
	record, err := readyLifecycleRecord(registry, name)
	if err == nil && record.Revision == "" {
		return contexts.Record{}, contexts.MissingInput(record.Name)
	}
	return record, err
}

func readyLifecycleRecord(registry contexts.Registry, name string) (contexts.Record, error) {
	record, err := namedRecord(registry, name)
	if err != nil {
		return contexts.Record{}, err
	}
	if record.Mode != contexts.Ready {
		return contexts.Record{}, contexts.NotReady(record)
	}
	return record, nil
}

// ReadLifecycle takes a coherent read under the shared root lock. It creates,
// repairs and publishes nothing.
func (s *Store) ReadLifecycle(ctx context.Context, name string, callback func(lifecycle.View) error) error {
	if callback == nil {
		return state("lifecycle inspection callback is missing")
	}
	return s.readLifecycle(ctx, name, lifecycleSnapshotRead, func(view *lifecycleView, _ *operationArea) error {
		return callback(view)
	})
}

// ReadLifecycleUnderLease holds a shared context lease and releases the root before inspection.
func (s *Store) ReadLifecycleUnderLease(ctx context.Context, name string, callback func(lifecycle.View) error) error {
	if callback == nil {
		return state("leased lifecycle inspection callback is missing")
	}
	return s.readLifecycle(ctx, name, lifecycleLeasedRead, func(view *lifecycleView, _ *operationArea) error {
		return callback(view)
	})
}

// RunLifecycle takes the same coherent read and adds the two capabilities one
// bounded operation outside the lifecycle needs: the controller's tool
// areas, whose executables its adapter call runs, and a writable area
// for what that adapter prints. It registers no operation, freezes no plan and
// publishes no evidence, so what it retains is troubleshooting material alone.
func (s *Store) RunLifecycle(ctx context.Context, name string, callback func(lifecycle.RunView) error) error {
	if callback == nil {
		return state("bounded lifecycle run callback is missing")
	}
	return s.readLifecycle(ctx, name, lifecycleBoundedRun, func(view *lifecycleView, runs *operationArea) error {
		run := &lifecycleRun{lifecycleView: view, runs: runs}
		defer run.release()
		return callback(run)
	})
}

type lifecycleReadMode uint8

const (
	lifecycleSnapshotRead lifecycleReadMode = iota
	lifecycleLeasedRead
	lifecycleBoundedRun
)

func (s *Store) readLifecycle(ctx context.Context, name string, mode lifecycleReadMode, callback func(*lifecycleView, *operationArea) error) error {
	if !contextName(name) {
		return state("lifecycle inspection requires an explicit context name")
	}
	return s.withRead(ctx, syscall.LOCK_SH, readScope{absent: contexts.AbsentContext(name), registered: true, name: name}, func(root *directory, registry contexts.Registry) error {
		return s.readLifecycleContext(ctx, root, registry, name, mode, callback)
	})
}

func (s *Store) readLifecycleContext(ctx context.Context, root *directory, registry contexts.Registry, name string, mode lifecycleReadMode, callback func(*lifecycleView, *operationArea) error) error {
	record, err := lifecycleRecord(registry, name)
	if err != nil {
		return err
	}
	controllerView, stored, err := controllerSnapshot(ctx, root, registry, name)
	if err != nil {
		return safeError(err)
	}
	container, dir, err := openContext(root, record)
	if err != nil {
		return safeError(err)
	}
	defer container.File.Close()
	defer dir.File.Close()
	if mode != lifecycleSnapshotRead {
		if err := kernel.LockShared(dir); err != nil {
			var busy *kernel.BusyError
			if errors.As(err, &busy) {
				return kernel.Busy("context " + record.Name + " is held by another command, " + s.leaseHolder(record.Name, dir))
			}
			return err
		}
		defer syscall.Flock(int(dir.File.Fd()), syscall.LOCK_UN)
		defer s.recordHolder(holderLeaseLock, holderShared, record.Name, dir.Identity.Ino)()
	}
	inputs, err := readSnapshot(ctx, root, record)
	if err != nil {
		return safeError(err)
	}
	evidence, err := s.readyEvidence(ctx, dir, record.Name)
	if err != nil {
		return safeError(err)
	}
	active := true
	var areas openedBundles
	defer func() {
		active = false
		areas.closeAll()
	}()
	live := func() bool { return active }
	if mode == lifecycleBoundedRun {
		if err := s.prepareBoundedController(ctx, root, registry, record, stored, &controllerView, live, &areas); err != nil {
			return err
		}
	} else {
		s.inspectControllerBundles(root, registry, stored, &controllerView, live, &areas)
	}

	born, err := incarnation(record, dir)
	if err != nil {
		return err
	}
	view := &lifecycleView{
		identity:   lifecycle.ContextIdentity{Name: record.Name, OwnershipID: record.OwnershipID, Revision: record.Revision, Mode: string(record.Mode), Incarnation: born},
		inputs:     inputs,
		controller: controllerView,
		evidence:   evidence,
		operations: &operationArea{store: s, subtree: "operations", context: dir, name: record.Name, owner: record.OwnershipID, active: live, readOnly: true},
		logs:       &operationArea{store: s, subtree: operationLogs, context: dir, name: record.Name, owner: record.OwnershipID, active: live, readOnly: true, logged: true},
		revision:   retainedReader(root, record, inputs, live),
		capacity:   inputCapacityReader(dir, record, live),
	}
	runs := &operationArea{store: s, subtree: runsSubtree, context: dir, name: record.Name, owner: record.OwnershipID, active: live, readOnly: mode != lifecycleBoundedRun, logged: true}
	if mode != lifecycleSnapshotRead {
		view.leaseMode = syscall.LOCK_SH
		if err := syscall.Flock(int(root.File.Fd()), syscall.LOCK_UN); err != nil {
			return err
		}
	}
	return safeError(callback(view, runs))
}

func (s *Store) readyEvidence(ctx context.Context, dir *directory, name string) ([]byte, error) {
	evidence, err := readReadyMutation(ctx, dir)
	if err != nil {
		return nil, err
	}
	_, err = s.readOperationIndex(ctx, dir, name)
	return evidence, err
}

func (t *transaction) Remains(ctx context.Context, name string) (reconciliation.Remains, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	dir := t.leases[name]
	if dir == nil || t.store.options.Operations == nil {
		return nil, nil
	}
	record, err := t.record(name)
	if err != nil {
		return nil, err
	}
	active := true
	defer func() { active = false }()
	live := func() bool { return active }
	records := &operationArea{store: t.store, subtree: "operations", context: dir, name: name, owner: record.OwnershipID, active: live, readOnly: true}
	logs := &operationArea{store: t.store, subtree: operationLogs, context: dir, name: name, active: live, readOnly: true, logged: true}
	return lifecycle.LastRemains(ctx, t.store.options.Operations(records, logs))
}

func (t *transaction) OwnedObjects(ctx context.Context, name string) ([]contexts.OwnedObject, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	dir := t.leases[name]
	if _, read := t.indexes[name]; !read || dir == nil {
		return nil, state("the owned inventory is read only with the context's mutation evidence")
	}
	record, err := t.record(name)
	if err != nil {
		return nil, err
	}
	active := true
	defer func() { active = false }()
	live := func() bool { return active }
	records := &operationArea{store: t.store, subtree: "operations", context: dir, name: name, owner: record.OwnershipID, active: live, readOnly: true}
	logs := &operationArea{store: t.store, subtree: operationLogs, context: dir, name: name, active: live, readOnly: true, logged: true}
	makeStore := t.store.options.Operations
	if makeStore == nil {
		return nil, state("the context store has no operation reader for its owned inventory")
	}
	inventory, err := lifecycle.ReadInventory(ctx, makeStore(records, logs))
	if err != nil {
		if errors.Is(err, operationstore.ErrForeignOwner) {
			return nil, errors.Join(contexts.ErrForeignOperationEvidence, err)
		}
		if operationstore.RecordUnreadable(err) || slices.ContainsFunc(diagnostics.Of(err), func(reported diagnostics.Diagnostic) bool {
			return reported.Cause == diagnostics.CauseRecords && reported.Recovery == diagnostics.RecoveryAbandonContext ||
				reported.Code == "records.plan-invalid" || reported.Code == "records.plan-too-large"
		}) {
			err = errors.Join(contexts.ErrUnreadableEvidence, err)
		}
		return nil, err
	}
	var owned []contexts.OwnedObject
	for _, object := range inventory {
		if life := object.HeldLife(); life != reconciliation.LifeAbsent {
			owned = append(owned, contexts.OwnedObject{Kind: object.Kind, Name: object.Object, Life: string(life)})
		}
	}
	return owned, nil
}

func (t *transaction) CurrentOperation(ctx context.Context, name string) (*contexts.CurrentOperation, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	data, read := t.indexes[name]
	dir := t.leases[name]
	if !read || dir == nil {
		return nil, state("the current operation is read only with the context's mutation evidence")
	}
	var index operationstore.Index
	if len(data) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &index); err != nil || index.Current == "" {
		return nil, err
	}
	record, err := t.record(name)
	if err != nil {
		return nil, err
	}
	active := true
	defer func() { active = false }()
	area := &operationArea{store: t.store, subtree: "operations", context: dir, name: name, active: func() bool { return active }, readOnly: true}
	operationBytes, found, err := area.Read(ctx, path.Join(index.Current, "operation.json"), operationstore.MaxOperationBytes)
	if err != nil || !found {
		return nil, errors.Join(err, state("the current operation record is absent"))
	}
	var operation operationstore.Operation
	if err := json.Unmarshal(operationBytes, &operation); err != nil {
		return nil, err
	}
	if reconciliation.ValidContextOwnershipID(operation.OwnershipID) && operation.OwnershipID != record.OwnershipID {
		return nil, errors.Join(contexts.ErrForeignOperationEvidence, contexts.StateErrorWithRemediation("the current operation belongs to another context owner",
			"report the mismatch with the context's registry entry and operation record"))
	}
	if operation.OwnershipID != record.OwnershipID || operation.ID != index.Current || operation.Verb != reconciliation.Apply && operation.Verb != reconciliation.Destroy || !reconciliation.ValidOperationState(operation.State) {
		return nil, state("the current operation record does not name the operation its index names")
	}
	current := &contexts.CurrentOperation{Operation: operation.ID, Verb: string(operation.Verb), State: string(operation.State),
		Staged: operation.Verb == reconciliation.Destroy && operation.Stage != nil}
	if current.Staged && operation.State == reconciliation.OperationDone {
		stored, err := readControllerStored(ctx, t.root, t.registry)
		if err != nil {
			return nil, err
		}
		current.Releasing = stored.data != nil && slices.ContainsFunc(stored.value.Reservations, func(reservation infrastructureservices.HostReservation) bool {
			return reservation.Context == name && reservation.Releasing
		})
	}
	return current, nil
}

func (s *Store) readOperationIndex(ctx context.Context, dir *directory, name string) ([]byte, error) {
	active := true
	defer func() { active = false }()
	area := &operationArea{store: s, subtree: "operations", context: dir, name: name, active: func() bool { return active }, readOnly: true}
	data, found, err := area.Read(ctx, "index.json", operationstore.MaxIndexBytes)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	if err != nil {
		return nil, errors.Join(contexts.ErrUnreadableEvidence, err)
	}
	if !found {
		return nil, nil
	}
	return data, nil
}

// MutateLifecycle snapshots under the root lock, then holds only its context lease during effects.
func (s *Store) MutateLifecycle(ctx context.Context, name string, callback func(lifecycle.Transaction) error) error {
	return s.mutateLifecycle(ctx, name, nil, callback, nil)
}

func (s *Store) AwaitLifecycle(ctx context.Context, name string, callback func(lifecycle.Transaction) error) error {
	return awaitLease(ctx, s, name, func(attempt context.Context, held *leaseHeld) error {
		return s.mutateLifecycle(attempt, name, nil, callback, held)
	})
}

// AdmitLifecycle holds the context lease through inspection, collection and mutation.
func (s *Store) AdmitLifecycle(ctx context.Context, name string, admit func(lifecycle.View) error, callback func(lifecycle.Transaction) error) error {
	if admit == nil {
		return state("lifecycle admission callback is missing")
	}
	return s.mutateLifecycle(ctx, name, admit, callback, nil)
}

func (s *Store) mutateLifecycle(ctx context.Context, name string, admit func(lifecycle.View) error, callback func(lifecycle.Transaction) error, held *leaseHeld) error {
	if callback == nil {
		return state("lifecycle mutation callback is missing")
	}
	if !contextName(name) {
		return state("lifecycle mutation requires an explicit context name")
	}
	mode := collectBeforeMutation
	if admit != nil {
		mode = collectAfterAdmission
	}
	err := s.transactHeld(ctx, false, mode, nil, "", func(t *transaction) error {
		if err := t.undamaged(name); err != nil {
			return err
		}
		record, err := lifecycleRecord(t.registry, name)
		if err != nil {
			return err
		}
		controllerView, stored, err := controllerSnapshot(ctx, t.root, t.registry, name)
		if err != nil {
			return err
		}
		dir, err := t.leaseContext(ctx, record.Name)
		if err != nil {
			var busy *kernel.BusyError
			if errors.As(err, &busy) {
				if held != nil {
					*held = leaseHeld{held: true, inode: record.DirectoryInode}
				}
				return &kernel.BusyError{Failure: contexts.MutationBusyHeld(record.Name, s.contextHolder(record))}
			}
			return err
		}
		inputs, err := readSnapshot(ctx, t.root, record)
		if err != nil {
			return err
		}
		evidence, err := t.MutationState(ctx, record.Name)
		if err != nil {
			return err
		}
		born, err := incarnation(record, dir)
		if err != nil {
			return err
		}
		active := true
		tx := &lifecycleTransaction{
			lifecycleView: lifecycleView{
				identity:   lifecycle.ContextIdentity{Name: record.Name, OwnershipID: record.OwnershipID, Revision: record.Revision, Mode: string(record.Mode), Incarnation: born},
				inputs:     inputs,
				controller: controllerView,
				evidence:   evidence,
				leaseMode:  syscall.LOCK_EX,
				operations: &operationArea{store: s, subtree: "operations", context: dir, name: record.Name, owner: record.OwnershipID, active: func() bool { return active }, cached: true},
				logs:       &operationLogArea{&operationArea{store: s, subtree: operationLogs, context: dir, name: record.Name, owner: record.OwnershipID, active: func() bool { return active }, logged: true}},
				capacity:   inputCapacityReader(dir, record, func() bool { return active }),
			},
			base: t, stored: stored, context: dir, record: record,
		}
		defer func() {
			active = false
			tx.areas.closeAll()
		}()
		leased := &leasedLifecycle{lifecycleTransaction: tx}
		tx.current.Store(&stored)
		tx.active = func() bool { return active }
		leased.prepareControllerAccess()

		// Every publication this transaction performs is independently atomic
		// and verified, so it needs no registry commit: a lifecycle operation
		// changes no context record.
		t.unlockRoot()
		if admit != nil {
			if err := leased.admit(ctx, admit); err != nil {
				return err
			}
		}
		return callback(leased)
	})
	if errors.Is(err, contexts.ErrNoContexts) {
		return contexts.AbsentContext(name)
	}
	return err
}

func (l *leasedLifecycle) admit(ctx context.Context, check func(lifecycle.View) error) error {
	t := l.base
	active := true
	defer func() { active = false }()
	live := func() bool { return active }
	view := l.lifecycleView
	view.operations = &operationArea{store: t.store, subtree: "operations", context: l.context, name: l.record.Name, owner: l.record.OwnershipID, active: live, readOnly: true}
	view.logs = &operationArea{store: t.store, subtree: operationLogs, context: l.context, name: l.record.Name, owner: l.record.OwnershipID, active: live, readOnly: true, logged: true}
	view.revision = retainedReader(t.root, l.record, view.inputs, live)
	var bundles openedBundles
	defer bundles.closeAll()
	t.store.inspectControllerBundles(t.root, t.registry, l.stored, &view.controller, live, &bundles)
	if err := check(&view); err != nil {
		return err
	}
	active = false
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.shared(ctx, func(ctx context.Context) error {
		if err := t.store.collectControllerStages(ctx, t.root, t.registry); err != nil {
			return err
		}
		if err := t.store.collectRegistryStages(ctx, t.root); err != nil {
			return err
		}
		t.deferCollection = false
		return t.admitLease(ctx, l.context, l.record.Name)
	})
}

// PublishEvidence replaces the context's mutation record atomically after
// proving it still holds exactly what this transaction last observed.
func (t *lifecycleTransaction) PublishEvidence(ctx context.Context, data []byte) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxRecord {
		return state("context mutation evidence exceeds its bounds")
	}
	runtime, err := kernel.OpenDirectory(t.context, "state")
	if err != nil {
		return state("context state directory is unsafe")
	}
	defer runtime.File.Close()
	current, err := readBounded(ctx, runtime, "mutation.json", maxRecord, true)
	if err != nil || !bytes.Equal(current, t.evidence) {
		return state("context mutation evidence changed before publication")
	}
	if bytes.Equal(current, data) {
		return nil
	}
	if err := t.base.store.checkpoint(ctx, checkpointBeforeEvidence); err != nil {
		return err
	}
	// Only a committed publication advances what this transaction observed:
	// after a failure at or after the rename, the next command reads what was
	// published instead.
	_, err = t.base.store.publishStage(ctx, runtime, "mutation.json", data, stagedPublication{
		subject: "context mutation evidence", suffix: ".json", replace: true, immutable: true, bound: maxRecord,
		renameFailure: "context mutation evidence could not be atomically published",
		prove: func(ctx context.Context) error {
			current, err := readBounded(ctx, runtime, "mutation.json", maxRecord, true)
			if err != nil || !bytes.Equal(current, t.evidence) {
				return state("context mutation evidence changed before publication")
			}
			return nil
		},
	}, checkpointBeforeEvidenceRename, checkpointAfterEvidenceRename)
	if err != nil {
		return err
	}
	t.evidence = slices.Clone(data)
	t.base.evidence[t.identity.Name] = slices.Clone(data)
	return nil
}

// Reserve replaces this context's claims after proving no other context holds
// any requested key. A key another context owns refuses; it is never taken.
func (t *lifecycleTransaction) Reserve(ctx context.Context, reservations []infrastructureservices.HostReservation) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	next := make([]infrastructureservices.HostReservation, 0, len(reservations))
	for _, reservation := range reservations {
		if reservation.Context != t.identity.Name {
			return state("a lifecycle reservation must belong to its own context")
		}
		keys := slices.Clone(reservation.Keys)
		slices.Sort(keys)
		reservation.Keys = keys
		next = append(next, reservation)
	}
	slices.SortFunc(next, func(x, y infrastructureservices.HostReservation) int {
		if order := strings.Compare(x.Kind, y.Kind); order != 0 {
			return order
		}
		return strings.Compare(x.Service, y.Service)
	})
	return t.publishReservations(ctx, next, applyRetry(t.identity.Name))
}

// Claim adds one reservation to this context's claims, replacing the one of
// its kind and service, and writes nothing when it is already held exactly.
func (t *lifecycleTransaction) Claim(ctx context.Context, reservation infrastructureservices.HostReservation) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if reservation.Context != t.identity.Name {
		return state("a lifecycle reservation must belong to its own context")
	}
	reservation.Keys = slices.Sorted(slices.Values(reservation.Keys))
	next := []infrastructureservices.HostReservation{reservation}
	if t.stored.data != nil {
		for _, held := range t.stored.value.Reservations {
			if held.Context != t.identity.Name {
				continue
			}
			if held.Kind == reservation.Kind && held.Service == reservation.Service {
				if held.Shared == reservation.Shared && held.ObjectKind == reservation.ObjectKind && slices.Equal(held.Keys, reservation.Keys) {
					return nil
				}
				next[0].Releasing = held.Releasing
				continue
			}
			next = append(next, held)
		}
	}
	slices.SortFunc(next, func(x, y infrastructureservices.HostReservation) int {
		if order := strings.Compare(x.Kind, y.Kind); order != 0 {
			return order
		}
		return strings.Compare(x.Service, y.Service)
	})
	return t.publishReservations(ctx, next, applyRetry(t.identity.Name))
}

func (t *lifecycleTransaction) ReleaseReservations(ctx context.Context) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	return t.publishReservations(ctx, nil, destroyRetry(t.identity.Name))
}

// ReproveReservations marks a selected claim releasing in the publication
// that follows the admitting check, so no claim lands between the proof and
// the mark. The mark is durable: a removal interrupted during its effect
// leaves it, and only the claim's release or its replacement clears it.
func (t *lifecycleTransaction) ReproveReservations(ctx context.Context, check func([]infrastructureservices.HostReservation) error, releasing func(infrastructureservices.HostReservation) bool) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if t.stored.data == nil {
		return check(nil)
	}
	if err := check(cloneControllerState(t.stored.value).Reservations); err != nil || releasing == nil {
		return err
	}
	value := cloneControllerState(t.stored.value)
	marked := false
	for index, reservation := range value.Reservations {
		if reservation.Context == t.identity.Name && !reservation.Releasing && releasing(reservation) {
			value.Reservations[index].Releasing, marked = true, true
		}
	}
	if !marked {
		return nil
	}
	return t.publishControllerState(ctx, value, t.stored.bundles, destroyRetry(t.identity.Name), partReservations, checkpointBeforeReservation)
}

// Bind records this context's controller relationship on the prepared host.
// The first apply establishes it, creating the controller record with this
// host's identity when no context bound one yet; every later one revalidates
// the exact same relationship. A different Machine or host never replaces an
// existing binding, so relocation stays an explicit operator decision.
func (t *lifecycleTransaction) Bind(ctx context.Context, machine string, host evidence.InstalledHostIdentity) error {
	if err := t.base.available(ctx); err != nil {
		return err
	}
	if machine == "" {
		return state("a controller binding requires the selected Machine name")
	}
	if !t.controller.Prepared {
		return controllerFailure("controller.identity", "this host has no completed controller setup", completeSetup)
	}
	if t.stored.data == nil || t.base.registry.Controller.Mode != "ready" {
		if err := t.initializeController(ctx, host); err != nil {
			return err
		}
	}
	if !t.stored.value.Host.Equal(host) {
		return controllerFailure("controller.identity", "this host is not the host this controller state belongs to",
			evidence.HostMismatchRemedy(t.identity.Name))
	}
	digest, err := host.PrivateDigest()
	if err != nil {
		return err
	}
	bindings := slices.Clone(t.stored.value.Bindings)
	for _, binding := range bindings {
		if binding.Context != t.identity.Name {
			continue
		}
		if binding.Machine != machine || binding.HostDigest != digest {
			return controllerFailure("controller.identity", "this context is already bound to another controller Machine or host",
				"restore the bound controller Machine input, or create a context on this host")
		}
		return nil
	}
	bindings = append(bindings, prerequisites.ControllerBinding{Context: t.identity.Name, Machine: machine, HostDigest: digest})
	slices.SortFunc(bindings, func(x, y prerequisites.ControllerBinding) int { return strings.Compare(x.Context, y.Context) })
	value := cloneControllerState(t.stored.value)
	value.Bindings = bindings
	return t.publishControllerState(ctx, value, t.stored.bundles, applyRetry(t.identity.Name), partBindings, checkpointBeforeBinding)
}

// initializeController creates the controller record holding only this host's
// identity, so the first binding has one to join.
func (t *lifecycleTransaction) initializeController(ctx context.Context, host evidence.InstalledHostIdentity) error {
	stored, err := t.base.initializeController(ctx, host, applyRetry(t.identity.Name))
	if err != nil {
		return err
	}
	t.stored = stored
	t.controller.Initialized = true
	t.controller.State = cloneControllerState(stored.value)
	return nil
}

func (t *lifecycleTransaction) publishReservations(ctx context.Context, next []infrastructureservices.HostReservation, retry string) error {
	if t.stored.data == nil {
		if len(next) == 0 {
			return nil
		}
		return controllerFailure("controller.identity", "locally hosted services require a completed controller setup on this host", completeSetup)
	}
	if err := t.proveArtifactClaims(ctx, next); err != nil {
		return err
	}
	retained := []infrastructureservices.HostReservation{}
	for _, reservation := range t.stored.value.Reservations {
		if reservation.Context != t.identity.Name {
			retained = append(retained, reservation)
		}
	}
	if conflicts := infrastructureservices.Conflicts(retained, next); len(conflicts) > 0 {
		found := make([]diagnostics.Diagnostic, 0, len(conflicts))
		for _, conflict := range conflicts {
			found = append(found, infrastructureservices.ConflictDiagnostic(conflict))
		}
		return &diagnostics.Failure{Diagnostics: found}
	}
	if len(retained)+len(next) > maxControllerReservations {
		return controllerFailure("controller.conflict", fmt.Sprintf("the controller record holds at most %d host reservations: this apply needs %d and other contexts hold %d",
			maxControllerReservations, len(next), len(retained)), reservationsRemedy)
	}
	combined := append(retained, next...)
	slices.SortFunc(combined, func(x, y infrastructureservices.HostReservation) int {
		if order := strings.Compare(x.Context, y.Context); order != 0 {
			return order
		}
		if order := strings.Compare(x.Kind, y.Kind); order != 0 {
			return order
		}
		return strings.Compare(x.Service, y.Service)
	})
	if len(combined) == 0 {
		combined = nil
	}
	value := cloneControllerState(t.stored.value)
	value.Reservations = combined
	return t.publishControllerState(ctx, value, t.stored.bundles, retry, partReservations, checkpointBeforeReservation)
}

// publishControllerState replaces the shared record atomically under the held
// root lock, then re-reads it so the transaction keeps working from exactly
// what is durable.
func (t *lifecycleTransaction) publishControllerState(ctx context.Context, value prerequisites.HostState, bundles []controllerBundleReservation, retry string, part recordPart, point checkpoint) error {
	if err := t.base.store.checkpoint(ctx, point); err != nil {
		return err
	}
	dir, err := openControllerDirectory(t.base.root, t.base.registry)
	if err != nil {
		return err
	}
	defer dir.Close()
	data, err := encodeControllerRecord(value, bundles, part)
	if err != nil {
		return err
	}
	if err := validateControllerState(value, bundles); err != nil {
		return err
	}
	if _, err := t.base.store.replaceControllerRecord(ctx, dir, t.stored, data, retry); err != nil {
		return err
	}
	refreshed, err := readControllerStored(ctx, t.base.root, t.base.registry)
	if err != nil {
		return err
	}
	t.stored = refreshed
	t.controller.State = cloneControllerState(refreshed.value)
	return nil
}
