package lifecycle

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore/areadouble"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	testContextName = "lab"
	testRevision    = "rev-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testAutomaton   = "aaaa0123456789abcdef0123456789abcdef0123456789abcdef0123456789ab"
)

// memoryArea is an in-memory operation area that areacontract.Verify holds to
// the same clauses as contextfs's area (TestJourneyAreaHonoursTheAreaContract).
// The real area serializes concurrent blocks through the filesystem, so this
// one holds a mutex: without it the race detector reports the fake rather than
// the engine. It refuses a cancelled context, as the contract requires, so a
// test can prove which records an interrupted invocation still writes. It
// keeps the directories it was asked to create, because a claimed operation
// directory holds no file.
type memoryArea struct {
	mutex       sync.Mutex
	files       map[string][]byte
	modified    map[string]time.Time
	directories map[string]bool
	fail        map[string]error
	// failAfter fails a write once, after its bytes landed, as a rename that
	// succeeded before its read-back or sync failed does, and a directory's
	// creation once it exists, as one whose parent sync failed does.
	failAfter map[string]error
	// landing, when set, runs as each write is about to land: after the area
	// is held and before anything changes, with the live files. It may copy
	// them but must not take the area again, and an error it returns fails
	// that write, so a test can stop an invocation exactly at a durable write.
	landing func(operation, target string, files map[string][]byte) error
	// ensures, when set, runs landing also before a directory is created, as
	// operation ensure, so a test can stop an invocation between the
	// directories of one claim.
	ensures bool
	// bound, when set, refuses a write that would take the bytes the area's
	// records hold past it, counting what a replacement adds to the record it
	// replaces, as the real area does.
	bound int
	// entries, when set, refuses a record or log write unless the entries it
	// adds are free beneath it, as the real area's entry bound does: a
	// replacement or an append to what exists adds none, and a record or log
	// it creates adds itself and each directory it creates for it.
	entries int
}

// held is the bytes the area's records hold.
func (a *memoryArea) held() int {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.stored()
}

func (a *memoryArea) stored() int {
	total := 0
	for _, data := range a.files {
		total += len(data)
	}
	return total
}

func (a *memoryArea) fits(target string, growth int) error {
	if a.bound > 0 && growth > 0 && a.stored()+growth > a.bound {
		return errors.New("the operation area has reached its bytes")
	}
	if a.entries > 0 && areaEntries(a, "")+a.adds(target) > a.entries {
		return errors.New("the operation area has reached its entries")
	}
	return nil
}

// adds is how many entries a write of target adds.
func (a *memoryArea) adds(target string) int {
	if _, exists := a.files[target]; exists {
		return 0
	}
	added := 1
	for parent := path.Dir(target); parent != "."; parent = path.Dir(parent) {
		if !areadouble.IsDirectory(a.files, a.directories, parent) {
			added++
		}
	}
	return added
}

func newArea() *memoryArea {
	return &memoryArea{files: map[string][]byte{}, directories: map[string]bool{}, fail: map[string]error{}, failAfter: map[string]error{}}
}

// written reports whether this area holds anything under one identity, so a
// test can prove a bounded run left the operation records alone.
func (a *memoryArea) written(identity string) bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for name := range a.files {
		if strings.HasPrefix(name, identity+"/") {
			return true
		}
	}
	return false
}

func (a *memoryArea) clone() *memoryArea {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	copied := newArea()
	for name, data := range a.files {
		copied.files[name] = slices.Clone(data)
	}
	maps.Copy(copied.directories, a.directories)
	return copied
}

// landed fails a write whose bytes just landed, once, when a test asked for it.
func (a *memoryArea) landed(target string) error {
	err := a.failAfter[target]
	delete(a.failAfter, target)
	return err
}

func (a *memoryArea) admit(ctx context.Context, target string, record bool) error {
	return areadouble.Admit(ctx, a.files, a.directories, target, record)
}

func (a *memoryArea) Read(ctx context.Context, target string, maximum int) ([]byte, bool, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, true); err != nil {
		return nil, false, err
	}
	if err := a.fail["read "+target]; err != nil {
		return nil, false, err
	}
	data, ok := a.files[target]
	if ok && maximum > 0 && len(data) > maximum {
		return nil, false, errors.New("record exceeds its maximum")
	}
	return slices.Clone(data), ok, nil
}

func (a *memoryArea) Usage(ctx context.Context) (int, int64, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	entries, bytes := areadouble.Usage(a.files, a.directories)
	return entries, bytes, nil
}

func (a *memoryArea) Entries(ctx context.Context, target string) ([]operationstore.Entry, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, false); err != nil {
		return nil, err
	}
	entries := areadouble.Entries[operationstore.Entry](a.files, a.directories, target)
	for i := range entries {
		entries[i].Modified = a.modified[path.Join(target, entries[i].Name)]
	}
	return entries, nil
}

func (a *memoryArea) EnsureDirectory(ctx context.Context, target string) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, false); err != nil {
		return err
	}
	created := 0
	for current := target; current != "." && current != ""; current = path.Dir(current) {
		if !areadouble.IsDirectory(a.files, a.directories, current) {
			created++
		}
	}
	if a.entries > 0 && areaEntries(a, "")+created > a.entries {
		return errors.New("the operation area has reached its entries")
	}
	if a.ensures && a.landing != nil && created > 0 {
		if err := a.landing("ensure", target, a.files); err != nil {
			return err
		}
	}
	for current := target; current != "." && current != ""; current = path.Dir(current) {
		a.directories[current] = true
	}
	return a.landed("ensure " + target)
}

func (a *memoryArea) WriteExclusive(ctx context.Context, target string, data []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, true); err != nil {
		return err
	}
	if a.landing != nil {
		if err := a.landing("write", target, a.files); err != nil {
			return err
		}
	}
	if err := a.fail["write "+target]; err != nil {
		return err
	}
	if _, exists := a.files[target]; exists {
		return errors.New("exists")
	}
	if err := a.fits(target, len(data)); err != nil {
		return err
	}
	a.files[target] = slices.Clone(data)
	return a.landed("write " + target)
}

func (a *memoryArea) Replace(ctx context.Context, target string, data, expected []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, true); err != nil {
		return err
	}
	if a.landing != nil {
		if err := a.landing("replace", target, a.files); err != nil {
			return err
		}
	}
	if err := a.fail["replace "+target]; err != nil {
		return err
	}
	current, exists := a.files[target]
	if expected == nil {
		if exists {
			return errors.New("exists")
		}
	} else if !exists || !slices.Equal(current, expected) {
		return errors.New("expectation")
	}
	if err := a.fits(target, len(data)-len(current)); err != nil {
		return err
	}
	a.files[target] = slices.Clone(data)
	return a.landed("replace " + target)
}

func (a *memoryArea) Append(ctx context.Context, target string, data []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, true); err != nil {
		return err
	}
	if a.landing != nil {
		if err := a.landing("append", target, a.files); err != nil {
			return err
		}
	}
	if err := a.fail["append "+target]; err != nil {
		return err
	}
	if err := a.fits(target, len(data)); err != nil {
		return err
	}
	a.files[target] = append(a.files[target], data...)
	return nil
}

// RemoveDirectory removes only an empty directory, as the kernel does, and
// never the area itself. It lands like a write, so a test can stop an
// invocation at a removal.
func (a *memoryArea) RemoveDirectory(ctx context.Context, target string) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, false); err != nil {
		return err
	}
	if target == "" {
		return errors.New("the area itself is not removable")
	}
	if a.landing != nil {
		if err := a.landing("remove", target, a.files); err != nil {
			return err
		}
	}
	if err := a.fail["remove "+target]; err != nil {
		return err
	}
	for name := range a.directories {
		if strings.HasPrefix(name, target+"/") {
			return errors.New("directory not empty")
		}
	}
	for name := range a.files {
		if strings.HasPrefix(name, target+"/") {
			return errors.New("directory not empty")
		}
	}
	delete(a.directories, target)
	return nil
}

// RemoveRecord removes a record only while it holds exactly expected, and
// keeps the directories above it, which the real area leaves in place. It
// lands like a write.
func (a *memoryArea) RemoveRecord(ctx context.Context, target string, expected []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := a.admit(ctx, target, true); err != nil {
		return err
	}
	if a.landing != nil {
		if err := a.landing("unlink", target, a.files); err != nil {
			return err
		}
	}
	if err := a.fail["unlink "+target]; err != nil {
		return err
	}
	current, exists := a.files[target]
	if !exists {
		return nil
	}
	if !slices.Equal(current, expected) {
		return errors.New("the record changed before its removal")
	}
	delete(a.files, target)
	for parent := path.Dir(target); parent != "."; parent = path.Dir(parent) {
		a.directories[parent] = true
	}
	return nil
}

func (a *memoryArea) Location() string { return "/var/lib/bootwright/contexts/lab/state/operations" }

func (a *memoryArea) ContextOwnershipID() string { return "ctx-cccccccccccccccccccccccccccccccc" }

func (a *memoryArea) Reference() string { return "contexts/lab/state/operations" }

// testWorkspace is one context's durable state: its evidence, reservations and
// operation records, with the same read and mutate boundaries the store has.
type testWorkspace struct {
	area         *memoryArea
	logArea      *memoryArea
	runArea      *memoryArea
	journal      *memoryArea
	evidence     []byte
	ownershipID  string
	reservations []infrastructureservices.HostReservation
	// foreign are the reservations other contexts hold, which a claim conflicts with.
	foreign     []infrastructureservices.HostReservation
	input       *InputCapacity
	controller  prerequisites.StorageView
	inputs      desiredstate.Sources
	mutations   int
	runs        int
	binds       int
	areas       map[string]bool
	retained    []prerequisites.DependencySource
	failPublish error
	// landThenFail fails the next evidence publication once, after its bytes
	// landed, as a publication whose read-back or sync failed does.
	landThenFail error
	// beforeMutation runs as the exclusive lock is taken, so a test can advance
	// durable state exactly between a decision and the effects it authorized.
	beforeMutation func()
	// revision names the input the context holds now. A test that publishes
	// another revision replaces it together with inputs, as an import does.
	revision  string
	revisions map[string]desiredstate.Sources
	// kill runs first in every durable publication this workspace performs
	// outside its operation area, named by the point it would publish, so a
	// test can stop an invocation there; an error it returns fails it.
	kill func(point string) error
	// transacting is true while a MutateLifecycle callback runs, the only time
	// a secret area may be lent.
	transacting bool
	// clientFiles is what the client areas hold, by area and path; areas
	// names each client area opened, true once it is sealed.
	clientFiles map[string][]byte
	// leaseHeld makes another command hold the context lease exclusively.
	leaseHeld bool
}

func (w *testWorkspace) view() *testView {
	return &testView{workspace: w}
}

// held is the view one callback holds. Its operation area writes only in a
// transaction and its run area only in a bounded run, and both refuse every
// call once the callback returns, as the store's areas do.
func (w *testWorkspace) held(operations, runs bool) (*testView, func()) {
	closed := &atomic.Bool{}
	view := &testView{
		workspace:    w,
		operations:   &heldArea{memoryArea: w.area, writable: operations, closed: closed, reference: "contexts/lab/state/operations"},
		logs:         &heldArea{memoryArea: w.logArea, writable: operations, closed: closed, reference: "contexts/lab/operations", location: "/var/log/bootwright/contexts/lab/operations"},
		runs:         &heldArea{memoryArea: w.runArea, writable: runs, closed: closed, reference: "contexts/lab/runs", location: "/var/log/bootwright/contexts/lab/runs"},
		closed:       closed,
		transaction:  operations,
		journalLease: operations || runs,
	}
	return view, func() { closed.Store(true) }
}

// admit refuses, as the store does before it reads anything, a context this
// workspace does not hold and a missing callback.
func (w *testWorkspace) admit(name string, called bool) error {
	if name == "" {
		return errors.New("explicit context required")
	}
	if name != testContextName {
		return errors.New("the selected context does not exist")
	}
	if !called {
		return errors.New("lifecycle callback is missing")
	}
	return nil
}

func (w *testWorkspace) ReadHistory(ctx context.Context, name, _ string, callback func(ContextIdentity, contexts.SelectionHistory, operationstore.Area, JournalRead) error) error {
	return w.ReadLifecycle(ctx, name, func(view View) error {
		return callback(view.Identity(), contexts.SelectionHistory{}, view.Operations(), view.(*testView).ReadContextJournal)
	})
}

func (w *testWorkspace) ReadLifecycle(ctx context.Context, name string, callback func(View) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	view, release := w.held(false, false)
	defer release()
	return callback(view)
}

// CloseContextJournal takes no lease, as the store's closing write takes none.
func (w *testWorkspace) CloseContextJournal(ctx context.Context, identity ContextIdentity, write func(operationstore.Area) error) error {
	return w.ReadLifecycle(ctx, identity.Name, func(view View) error {
		if view.Identity().Incarnation != identity.Incarnation || view.Identity().OwnershipID != identity.OwnershipID {
			return errors.New("the context was replaced")
		}
		view.(*testView).journalLease = true
		return view.(*testView).WriteContextJournal(ctx, write)
	})
}

func (w *testWorkspace) ReadLifecycleUnderLease(ctx context.Context, name string, callback func(View) error) error {
	if callback == nil {
		return w.ReadLifecycle(ctx, name, nil)
	}
	if w.leaseHeld {
		return errors.New("context lab is held by another command")
	}
	return w.ReadLifecycle(ctx, name, func(view View) error {
		view.(*testView).journalLease = true
		return callback(view)
	})
}

func (w *testWorkspace) RunLifecycle(ctx context.Context, name string, callback func(RunView) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	w.runs++
	view, release := w.held(false, true)
	defer release()
	return callback(view)
}

func (w *testWorkspace) AwaitLifecycle(ctx context.Context, name string, callback func(Transaction) error) error {
	return w.MutateLifecycle(ctx, name, callback)
}

func (w *testWorkspace) MutateLifecycle(ctx context.Context, name string, callback func(Transaction) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	// The real store takes the exclusive lock here, so this is the moment
	// another invocation's committed work becomes visible to a decision that
	// was taken under the shared one.
	if w.beforeMutation != nil {
		w.beforeMutation()
	}
	w.mutations++
	w.transacting = true
	defer func() { w.transacting = false }()
	view, release := w.held(true, false)
	defer release()
	return callback(view)
}

// heldArea is one callback's hold on an area: it refuses every call once that
// callback returned, and every write while it is read-only.
type heldArea struct {
	*memoryArea
	writable bool
	closed   *atomic.Bool
	// reference and location tell the areas apart, which the shared double
	// cannot.
	reference, location string
}

func (a *heldArea) Reference() string { return a.reference }

func (a *heldArea) Location() string {
	if a.location == "" {
		return a.memoryArea.Location()
	}
	return a.location
}

func (a *heldArea) usable(ctx context.Context, write bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.closed.Load() {
		return errors.New("the lifecycle operation capability has closed")
	}
	if write && !a.writable {
		return errors.New("read-only lifecycle access refuses mutation")
	}
	return nil
}

func (a *heldArea) Read(ctx context.Context, target string, maximum int) ([]byte, bool, error) {
	if err := a.usable(ctx, false); err != nil {
		return nil, false, err
	}
	return a.memoryArea.Read(ctx, target, maximum)
}

func (a *heldArea) Entries(ctx context.Context, target string) ([]operationstore.Entry, error) {
	if err := a.usable(ctx, false); err != nil {
		return nil, err
	}
	return a.memoryArea.Entries(ctx, target)
}

func (a *heldArea) EnsureDirectory(ctx context.Context, target string) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.EnsureDirectory(ctx, target)
}

func (a *heldArea) WriteExclusive(ctx context.Context, target string, data []byte) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.WriteExclusive(ctx, target, data)
}

func (a *heldArea) Replace(ctx context.Context, target string, data, expected []byte) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.Replace(ctx, target, data, expected)
}

func (a *heldArea) Append(ctx context.Context, target string, data []byte) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.Append(ctx, target, data)
}

func (a *heldArea) RemoveDirectory(ctx context.Context, target string) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.RemoveDirectory(ctx, target)
}

func (a *heldArea) RemoveRecord(ctx context.Context, target string, expected []byte) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	return a.memoryArea.RemoveRecord(ctx, target, expected)
}

// testView is a view of the workspace. One a callback holds carries the areas
// it holds; one a test builds to inspect state reaches the areas directly.
type testView struct {
	workspace              *testWorkspace
	operations, logs, runs operationstore.Area
	closed                 *atomic.Bool
	transaction            bool
	journalLease           bool
}

func (v *testView) Identity() ContextIdentity {
	return ContextIdentity{Name: testContextName, OwnershipID: v.workspace.ownershipID, Revision: v.workspace.revision, Mode: "ready"}
}
func (v *testView) MutationLease(context.Context) (bool, []contexts.Holder, error) {
	return v.workspace.transacting, nil, nil
}

func (v *testView) Inputs() desiredstate.Sources { return v.workspace.inputs }

func (v *testView) InputCapacity(context.Context) (InputCapacity, error) {
	if v.workspace.input != nil {
		return *v.workspace.input, nil
	}
	return InputCapacity{Selections: 1, SelectionLimit: contexts.MaxSelectionReceipts, Revisions: 1 + len(v.workspace.revisions), RevisionLimit: 4096}, nil
}

func (v *testView) Revision(ctx context.Context, id string) (desiredstate.Sources, error) {
	if err := ctx.Err(); err != nil {
		return desiredstate.Sources{}, err
	}
	if v.closed != nil && v.closed.Load() {
		return desiredstate.Sources{}, errors.New("bounded lifecycle capability has closed")
	}
	if v.transaction {
		return desiredstate.Sources{}, errors.New("a lifecycle transaction reads only its selected input revision")
	}
	if id == v.workspace.revision {
		return v.workspace.inputs, nil
	}
	sources, found := v.workspace.revisions[id]
	if !found {
		return desiredstate.Sources{}, errors.New("referenced input revision is missing or unsafe")
	}
	return sources, nil
}

// Controller mirrors the reservations this workspace holds into the controller
// record, as the store's controller record carries them.
func (v *testView) Controller() prerequisites.StorageView {
	view := v.workspace.controller
	view.State.Reservations = append(slices.Clone(v.workspace.reservations), v.workspace.foreign...)
	return view
}
func (v *testView) Evidence() []byte { return slices.Clone(v.workspace.evidence) }

func (v *testView) Operations() operationstore.Area {
	if v.operations != nil {
		return v.operations
	}
	return v.workspace.area
}

func (v *testView) WriteContextJournal(_ context.Context, write func(operationstore.Area) error) error {
	if !v.journalLease || v.workspace.journal == nil || v.closed == nil || v.closed.Load() {
		return errors.New("the test view holds no journal")
	}
	return write(&heldArea{memoryArea: v.workspace.journal, writable: true, closed: v.closed})
}

func (v *testView) ReadContextJournal(_ context.Context, read func(operationstore.Area) error) error {
	if v.workspace.journal == nil {
		return nil
	}
	return read(&heldArea{memoryArea: v.workspace.journal, closed: v.closed})
}

func (v *testView) Logs() operationstore.Area {
	if v.logs != nil {
		return v.logs
	}
	return v.workspace.logArea
}

func (v *testView) Runs() operationstore.Area {
	if v.runs != nil {
		return v.runs
	}
	return v.workspace.runArea
}

func (v *testView) PublishEvidence(_ context.Context, data []byte) error {
	previous, held := reconciliation.ReadMutationRecord(v.workspace.evidence)
	next, qualified := reconciliation.ReadMutationRecord(data)
	if !qualified || held && !previous.ImmediatelyPrecedes(next) {
		return errors.New("context mutation record must advance exactly one generation")
	}
	if err := v.killed("publish evidence"); err != nil {
		return err
	}
	if v.workspace.failPublish != nil {
		return v.workspace.failPublish
	}
	v.workspace.evidence = slices.Clone(data)
	failed := v.workspace.landThenFail
	v.workspace.landThenFail = nil
	return failed
}

// Bind records the relationship the way the store does: a first apply
// establishes it, a later one revalidates exactly it, and a different Machine
// or host refuses instead of replacing it. It names a Machine, and binds only
// the host the controller record identifies.
func (v *testView) Bind(_ context.Context, machine string, host evidence.InstalledHostIdentity) error {
	if machine == "" {
		return errors.New("a controller binding requires the selected Machine name")
	}
	if !v.workspace.controller.State.Host.Equal(host) {
		return failure("controller.identity", "this host is not the host this controller state belongs to", "")
	}
	if err := v.killed("publish binding"); err != nil {
		return err
	}
	digest, err := host.PrivateDigest()
	if err != nil {
		return err
	}
	v.workspace.binds++
	for _, binding := range v.workspace.controller.State.Bindings {
		if binding.Context != v.Identity().Name {
			continue
		}
		if binding.Machine != machine || binding.HostDigest != digest {
			return failure("controller.identity", "this context is already bound to another controller Machine or host", "")
		}
		return nil
	}
	v.workspace.controller.State.Bindings = append(v.workspace.controller.State.Bindings,
		prerequisites.ControllerBinding{Context: v.Identity().Name, Machine: machine, HostDigest: digest})
	return nil
}

func (v *testView) Reserve(_ context.Context, reservations []infrastructureservices.HostReservation) error {
	for _, reservation := range reservations {
		if reservation.Context != v.Identity().Name {
			return errors.New("a lifecycle reservation must belong to its own context")
		}
	}
	if err := v.killed("publish reservations"); err != nil {
		return err
	}
	v.workspace.reservations = slices.Clone(reservations)
	return nil
}

func (v *testView) Claim(_ context.Context, reservation infrastructureservices.HostReservation) error {
	if reservation.Context != v.Identity().Name {
		return errors.New("a lifecycle reservation must belong to its own context")
	}
	for _, held := range v.workspace.foreign {
		for _, key := range held.Keys {
			if slices.Contains(reservation.Keys, key) && !held.Shared && !reservation.Shared {
				return failure("controller.conflict", "host resource "+key+" is already reserved by context "+held.Context, "")
			}
		}
	}
	if err := v.killed("publish claim"); err != nil {
		return err
	}
	for _, held := range v.workspace.reservations {
		if held.Kind == reservation.Kind && held.Service == reservation.Service {
			reservation.Releasing = held.Releasing
		}
	}
	next := []infrastructureservices.HostReservation{reservation}
	for _, held := range v.workspace.reservations {
		if held.Kind != reservation.Kind || held.Service != reservation.Service {
			next = append(next, held)
		}
	}
	slices.SortFunc(next, func(x, y infrastructureservices.HostReservation) int {
		return strings.Compare(x.Kind+"\x00"+x.Service, y.Kind+"\x00"+y.Service)
	})
	v.workspace.reservations = next
	return nil
}

func (v *testView) ReleaseReservations(context.Context) error {
	if err := v.killed("release reservations"); err != nil {
		return err
	}
	v.workspace.reservations = nil
	return nil
}

func (v *testView) ReproveReservations(_ context.Context, check func([]infrastructureservices.HostReservation) error, releasing func(infrastructureservices.HostReservation) bool) error {
	if err := v.killed("reprove reservations"); err != nil {
		return err
	}
	if err := check(append(slices.Clone(v.workspace.reservations), v.workspace.foreign...)); err != nil || releasing == nil {
		return err
	}
	for index, reservation := range v.workspace.reservations {
		if releasing(reservation) {
			v.workspace.reservations[index].Releasing = true
		}
	}
	return nil
}

// killed asks the workspace's kill hook whether this publication may land.
func (v *testView) killed(point string) error {
	if v.workspace.kill == nil {
		return nil
	}
	return v.workspace.kill(point)
}

// ClientArea models the shared host area the controller stage publishes into:
// only a closure's digest names one, the reservation is recorded before the area exists, and a sealed closure reopens
// read-only.
func (v *testView) ClientArea(_ context.Context, id string) (prerequisites.BundleArea, error) {
	if decoded, err := hex.DecodeString(id); err != nil || len(decoded) != 32 {
		return nil, errors.New("controller client area identity is invalid")
	}
	if v.workspace.areas == nil {
		v.workspace.areas = map[string]bool{}
	}
	if v.workspace.clientFiles == nil {
		v.workspace.clientFiles = map[string][]byte{}
	}
	if _, exists := v.workspace.areas[id]; !exists {
		v.workspace.areas[id] = false
		v.workspace.controller.Areas = append(slices.Clone(v.workspace.controller.Areas), prerequisites.HeldArea{ID: id})
	}
	return &clientArea{workspace: v.workspace, id: id, closed: v.closed}, nil
}

// clientArea is one client closure a view opened. It refuses a write once the
// closure is sealed, and every call once the view's callback returned, as the
// store's area does; a file, once written, is never replaced.
type clientArea struct {
	workspace *testWorkspace
	id        string
	closed    *atomic.Bool
}

func (a *clientArea) usable(ctx context.Context, write bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.closed != nil && a.closed.Load() || write && a.workspace.areas[a.id] {
		return errors.New("controller bundle capability is closed or read-only")
	}
	return nil
}

func (a *clientArea) Read(ctx context.Context, name string, maximum int) ([]byte, error) {
	if err := a.usable(ctx, false); err != nil {
		return nil, err
	}
	data, exists := a.workspace.clientFiles[a.id+"/"+name]
	if !exists || len(data) > maximum {
		return nil, errors.New("controller bundle read failed or exceeded its bound")
	}
	return slices.Clone(data), nil
}

func (a *clientArea) Write(ctx context.Context, name string, data []byte, _ bool) error {
	if err := a.usable(ctx, true); err != nil {
		return err
	}
	if _, exists := a.workspace.clientFiles[a.id+"/"+name]; exists {
		return errors.New("controller bundle file exists")
	}
	a.workspace.clientFiles[a.id+"/"+name] = slices.Clone(data)
	return nil
}

func (a *clientArea) EnsureDirectory(ctx context.Context, _ string) error { return a.usable(ctx, true) }
func (a *clientArea) Verify(ctx context.Context) error                    { return a.usable(ctx, false) }

func (a *clientArea) Entries(ctx context.Context) ([]prerequisites.BundleEntry, error) {
	if err := a.usable(ctx, false); err != nil {
		return nil, err
	}
	entries := []prerequisites.BundleEntry{}
	for _, name := range slices.Sorted(maps.Keys(a.workspace.clientFiles)) {
		if rest, ok := strings.CutPrefix(name, a.id+"/"); ok {
			entries = append(entries, prerequisites.BundleEntry{Path: rest, Size: int64(len(a.workspace.clientFiles[name]))})
		}
	}
	return entries, nil
}

func (a *clientArea) Location(ctx context.Context) (prerequisites.BundleLocation, error) {
	if err := a.usable(ctx, false); err != nil {
		return prerequisites.BundleLocation{}, err
	}
	sealed := a.workspace.areas[a.id]
	return prerequisites.BundleLocation{Writable: !sealed, Sealed: sealed}, nil
}

func (v *testView) SealClientArea(_ context.Context, id string) error {
	sealed, exists := v.workspace.areas[id]
	if !exists {
		return errors.New("area is not attributed")
	}
	if !sealed {
		v.workspace.areas[id] = true
	}
	bindings := slices.Clone(v.workspace.controller.State.Bindings)
	for index := range bindings {
		if bindings[index].Context == v.Identity().Name {
			bindings[index].Tools = id
		}
	}
	v.workspace.controller.State.Bindings = bindings
	return nil
}

// RetireToolAreas names current on this context's binding, as the store does,
// and drops every sealed area no binding names.
func (v *testView) RetireToolAreas(ctx context.Context, current string) error {
	if current != "" {
		if err := v.SealClientArea(ctx, current); err != nil {
			return err
		}
	} else {
		bindings := slices.Clone(v.workspace.controller.State.Bindings)
		for index := range bindings {
			if bindings[index].Context == v.Identity().Name {
				bindings[index].Tools = ""
			}
		}
		v.workspace.controller.State.Bindings = bindings
	}
	named := map[string]bool{}
	for _, binding := range v.workspace.controller.State.Bindings {
		named[binding.Tools] = true
	}
	for id, sealed := range v.workspace.areas {
		if sealed && !named[id] {
			delete(v.workspace.areas, id)
		}
	}
	v.workspace.controller.Areas = slices.DeleteFunc(slices.Clone(v.workspace.controller.Areas), func(area prerequisites.HeldArea) bool {
		_, held := v.workspace.areas[area.ID]
		return !held
	})
	return nil
}

// Secrets lends the context's secret area only inside a transaction, as the
// store does. The custody doubles these tests use keep their entries
// themselves, so the area holds no files; it holds the store's lending rules.
func (v *testView) Secrets(ctx context.Context, callback func(secretstore.Context, secretstore.Area) error) error {
	if callback == nil {
		return errors.New("lifecycle secret callback is missing")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !v.workspace.transacting {
		return errors.New("a secret area is lent only inside a lifecycle transaction")
	}
	area := &lentSecrets{active: true}
	defer func() { area.active = false }()
	return callback(secretstore.Context{Name: testContextName, Mode: "ready", Revision: v.workspace.revision}, area)
}

// lentSecrets is the area testView.Secrets lends. As the store's area does
// (internal/workspace/contextfs/secrets_linux_amd64.go), it serves only its
// own callback, and once a store record publication commits in it, it
// refuses every further publication; a custody double reports each
// publication it models through publishLent and each loan through lendLent.
type lentSecrets struct {
	secretstore.Area
	active, committed bool
}

func finishedSecrets() error {
	return secretstore.Failure("store.conflict", "secret storage callback has already finished")
}

func lendLent(area secretstore.Area) error {
	if lent, ok := area.(*lentSecrets); !ok || !lent.active {
		return finishedSecrets()
	}
	return nil
}

func publishLent(area secretstore.Area) error {
	lent, ok := area.(*lentSecrets)
	if !ok || !lent.active || lent.committed {
		return finishedSecrets()
	}
	lent.committed = true
	return nil
}

// RetainDependencies records the tool sources it was asked to retain and keeps
// them in the controller record as the store does: a source is never replaced
// under its identity.
func (v *testView) RetainDependencies(_ context.Context, sources []prerequisites.DependencySource) error {
	retained := slices.Clone(v.workspace.controller.State.ToolSources)
	for _, source := range sources {
		index := slices.IndexFunc(retained, func(item prerequisites.DependencySource) bool { return item.ID == source.ID })
		if index >= 0 && retained[index] != source {
			return errors.New("a retained controller dependency source cannot be replaced")
		}
		if index < 0 {
			retained = append(retained, source)
		}
	}
	v.workspace.retained = append(v.workspace.retained, sources...)
	v.workspace.controller.State.ToolSources = retained
	return nil
}

// testCapability records what the engine asked it to do and replays scripted
// outcomes, so every orchestration rule is observable without an adapter. The
// engine calls it from each running block's own goroutine, so what it records
// is guarded.
type testCapability struct {
	// declared and keptOnline replace, per block, the kept declaration and
	// the kept online fact doubleFacts derives.
	declared   map[string]KeptDeclaration
	keptOnline map[string]bool
	// attemptLends counts, per block, each lend of bound material to an
	// attempt (lendBound under engine.attempt), read from the declaration it
	// consults.
	attemptLends map[string]int
	requestOnly  bool
	mutex        sync.Mutex
	definitions  []reconciliation.BlockDefinition
	reservations []infrastructureservices.HostReservation
	sshClaims    []SSHReservation
	secrets      []string
	warnings     []diagnostics.Diagnostic
	unsupported  []Refusal
	applies      []string
	destroys     []string
	observes     []string
	// calls is every attempt and observation in the order the engine made
	// them, so a test can prove what ran before what without reading two
	// lists that each know only their own half.
	calls        []string
	outcomes     []Result
	observations []Observation
	// rejects, when set, is the capability's evidence validator.
	rejects func(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
	planErr error
	// planned runs first in every plan, so a test can see where planning ran.
	planned func()
	// removed is the same moment of a removal.
	removed    func()
	applyErr   error
	material   []map[string]secrets.Material
	executions []Execution
	extraGroup string
	// groupBytes is what the pull-image group reports while it runs.
	groupBytes ByteProgress
	probes     []string
	// probed is every execution a probe presents, in the order it ran.
	probed       []Execution
	quiescence   map[string]Quiescence
	quiescentErr error
	observeErr   error
	removals     []string
	removalErr   error
	removalErrs  map[string]error
	factsErr     error
	consumes     map[string][]string
	// effects are the located effects each block's removal declares, and
	// noAction the blocks whose removal declares no action of its own.
	effects  map[string][]reconciliation.LocatedEffect
	noAction map[string]bool
	unread   map[string]bool
	// unremovable answers RemovalPrerequisites per block, and unreadable
	// names a block whose request it cannot read.
	unremovable map[string][]Unremovable
	unreadable  string
	// hold runs at the start of an attempt and released at its end, so a test
	// can keep blocks in flight and observe exactly which of them overlap.
	// observeHold is the same moment of an observation.
	hold        func(string)
	released    func(string)
	observeHold func(string)
	destroyHold func(string)
	probeHold   func(string)
	// outcomeFor and errorFor answer per block. Blocks running together finish
	// in no fixed order, so a queue of scripted outcomes would be handed out by
	// a race rather than by the test.
	outcomeFor map[string]Result
	errorFor   map[string]error
	// claims are the keys a done block's evidence names, by block.
	claims map[string][]string
	// verbose, when set, is how many more bytes an attempt prints on its
	// adapter output, asked as it prints them.
	verbose func() int
	// access names, per block, the Secrets it reads as access credentials it
	// presents; presenting answers an attempt or removal before anything
	// else does when it reports false, as an endpoint refusing the material
	// it was handed answers.
	access     map[string][]string
	presenting func(Execution) bool
	// anchors names, per block, the Secrets it reads as trust anchors, and
	// unclassified those it references without naming a class; every other
	// reference is effect material.
	anchors      map[string][]string
	unclassified map[string][]string
	// keyRoles names, per block, the role of each SSH key Secret it references.
	keyRoles map[string][]secrets.KeyReference
	// expiring names, per block, the objects whose proofs it finds expired,
	// and expiries how many of its attempts find them so.
	expiring map[string][]string
	expiries map[string]int
	// identity names the identity a produced output presents; nil presents
	// one identity per block and output.
	identity func(string, secrets.Material) string
	// outputs names, per block, the outputs its proved effect places in
	// custody, at outputAt or, by default, a location of its own that its
	// removal removes, so its withdrawal is silent.
	outputs  map[string][]string
	outputAt map[string]string
	// undeclared keeps an offered output out of the declaration; otherwise
	// the double declares each output it offers.
	undeclared bool
}

// declaredOutputs answers from the fixture.
func (c *testCapability) declaredOutputs(block reconciliation.Block) []ProducedOutput {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	location := c.outputAt[block.ID]
	if location == "" {
		location = ownAccess(block.ID)
	}
	var outputs []ProducedOutput
	for _, name := range c.outputs[block.ID] {
		outputs = append(outputs, ProducedOutput{Name: name, Location: location})
	}
	return outputs
}

func ownAccess(block string) string { return "external/" + block }

func (c *testCapability) declare(block string, names ...string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.outputs == nil {
		c.outputs = map[string][]string{}
	}
	for _, name := range names {
		if !slices.Contains(c.outputs[block], name) {
			c.outputs[block] = append(c.outputs[block], name)
		}
	}
}

// identified stamps each offered output with the identity the fixture names,
// and declares it unless the fixture keeps it undeclared.
func (c *testCapability) identified(block reconciliation.Block, produced []Produced) []Produced {
	c.mutex.Lock()
	identity, undeclared := c.identity, c.undeclared
	c.mutex.Unlock()
	for _, output := range produced {
		if !undeclared && !slices.ContainsFunc(c.declaredOutputs(block), func(declared ProducedOutput) bool { return declared.Name == output.Name }) {
			c.declare(block.ID, output.Name)
		}
	}
	for index := range produced {
		if produced[index].Identity != "" {
			continue
		}
		produced[index].Identity = "test identity of " + block.ID + "/" + produced[index].Name
		if identity != nil {
			produced[index].Identity = identity(produced[index].Name, produced[index].Material)
		}
	}
	return produced
}

// KeyRoles answers from the fixture.
func (c *testCapability) KeyRoles(block reconciliation.Block) ([]secrets.KeyReference, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return slices.Clone(c.keyRoles[block.ID]), nil
}

// SecretClasses answers from the fixture.
func (c *testCapability) RemovalPrerequisites(block reconciliation.Block) ([]Unremovable, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if block.ID == c.unreadable {
		return nil, errors.New("the request does not decode")
	}
	return slices.Clone(c.unremovable[block.ID]), nil
}

func (c *testCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	references, err := c.SecretReferences(block)
	if err != nil {
		return nil, err
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	classes := secrets.Classes{}
	for _, reference := range references {
		switch {
		case slices.Contains(c.unclassified[block.ID], reference):
		case slices.Contains(c.access[block.ID], reference):
			classes.Add(secrets.AccessCredential, reference)
		case slices.Contains(c.anchors[block.ID], reference):
			classes.Add(secrets.TrustAnchor, reference)
		default:
			classes.Add(secrets.EffectMaterial, reference)
		}
	}
	return classes, nil
}

// SecretReferences answers as a capability does from its own request: the
// values of the members whose names end in Ref. Its first block also names
// each Secret its plan binds that no block's request names, as a capability
// names every Secret it binds.
func (c *testCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	names, err := requestRefs(block.Request)
	if err != nil {
		return nil, err
	}
	c.mutex.Lock()
	if c.attemptLends != nil && lendingAnAttempt() {
		c.attemptLends[block.ID]++
	}
	definitions, bound, requestOnly := slices.Clone(c.definitions), slices.Clone(c.secrets), c.requestOnly
	c.mutex.Unlock()
	if requestOnly || len(definitions) == 0 || definitions[0].ID != block.ID {
		return names, nil
	}
	requested := map[string]bool{}
	for _, definition := range definitions {
		refs, _ := requestRefs(definition.Request)
		for _, ref := range refs {
			requested[ref] = true
		}
	}
	for _, name := range bound {
		if !requested[name] {
			names = append(names, name)
		}
	}
	return SecretNames(names...), nil
}

func requestRefs(request json.RawMessage) ([]string, error) {
	var members map[string]any
	if err := json.Unmarshal(request, &members); err != nil {
		return nil, err
	}
	var names []string
	for key, value := range members {
		if name, ok := value.(string); ok && strings.HasSuffix(key, "Ref") {
			names = append(names, name)
		}
	}
	return SecretNames(names...), nil
}

// refused reports whether the endpoint refuses what this execution presents.
func (c *testCapability) refused(execution Execution) bool {
	c.mutex.Lock()
	presenting := c.presenting
	c.mutex.Unlock()
	return presenting != nil && !presenting(execution)
}

// print writes what a verbose adapter prints beside its fixed lines.
func (c *testCapability) print(execution Execution) {
	c.mutex.Lock()
	verbose := c.verbose
	c.mutex.Unlock()
	if verbose != nil && execution.Output != nil {
		_, _ = execution.Output.Write([]byte(strings.Repeat("x", verbose())))
	}
}

// record appends what one call saw under the fixture's own lock, so blocks
// running at the same time never race what it remembers. The lock is never
// held across the call itself, because a test that holds one block until
// another starts would otherwise deadlock on the bookkeeping.
func (c *testCapability) record(target *[]string, value string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	*target = append(*target, value)
}

func (c *testCapability) recordExecution(execution Execution) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.executions = append(c.executions, execution)
}

// Removal answers from the fixture. It records which frozen blocks a removal
// read, so a test can prove a plan came from them rather than from input.
func (c *testCapability) Removal(_ context.Context, block reconciliation.Block) (Removal, error) {
	if c.removed != nil {
		c.removed()
	}
	c.record(&c.removals, block.ID)
	if c.removalErr != nil {
		return Removal{}, c.removalErr
	}
	if err := c.removalErrs[block.ID]; err != nil {
		return Removal{}, err
	}
	removal := Removal{
		Description: "remove " + block.Object,
		Impacts:     []string{"remove-" + block.Object},
		Groups:      []reconciliation.Group{{ID: "remove", Description: "remove it", Machines: []string{block.Object}}},
		Effects:     slices.Concat(c.effects[block.ID], dataLossOf(block, c.consumes[block.ID])),
		Reads:       !c.unread[block.ID],
	}
	if outputs := c.declaredOutputs(block); len(outputs) != 0 && outputs[0].Location == ownAccess(block.ID) && !c.noAction[block.ID] {
		removal.Effects = append(removal.Effects, reconciliation.RemovedEffect(reconciliation.EffectConfiguration, ownAccess(block.ID), "what "+block.Object+" opens"))
	}
	if c.noAction[block.ID] {
		removal.Impacts, removal.TakesNoAction = nil, true
		if len(removal.Effects) == 0 {
			removal.Effects = keptEffects(block.Object + ", which this removal leaves to its operator")
		}
	}
	return removal, nil
}

// Quiescent answers from the fixture, and settles by default so a removal that
// is not exercising the gate is not written as though it were.
func (c *testCapability) Contract() capability.Contract {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	var outputs []capability.Output
	for _, block := range slices.Sorted(maps.Keys(c.outputs)) {
		for _, name := range c.outputs[block] {
			if !slices.ContainsFunc(outputs, func(output capability.Output) bool { return output.Name == name }) {
				output := capability.Output{Name: name, Identity: capability.IdentityEvidence, Borrowable: true, Reveal: "cluster kubeconfig"}
				if strings.HasSuffix(name, "-update") {
					output.Reveal = ""
				}
				outputs = append(outputs, output)
			}
		}
	}
	return capability.Contract{Outputs: outputs}
}

func (*testCapability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []OwnedBlock) (Unresolved, bool) {
	return Unresolved{}, false
}

func (c *testCapability) Quiescent(_ context.Context, probe Probe) (Quiescence, error) {
	c.record(&c.probes, probe.Block.ID)
	c.mutex.Lock()
	c.probed = append(c.probed, probe.Execution())
	hold := c.probeHold
	c.mutex.Unlock()
	if hold != nil {
		hold(probe.Block.ID)
	}
	if c.quiescentErr != nil {
		return Quiescence{}, c.quiescentErr
	}
	if state, found := c.quiescence[probe.Block.ID]; found {
		return state, nil
	}
	return Quiescence{State: Quiescent, Reason: "nothing it owns is in use"}, nil
}

func (c *testCapability) Plan(_ context.Context, input PlanInput) (CapabilityPlan, error) {
	if c.planned != nil {
		c.planned()
	}
	if c.planErr != nil {
		return CapabilityPlan{}, c.planErr
	}
	definitions := make([]reconciliation.BlockDefinition, 0, len(c.definitions))
	for _, definition := range c.definitions {
		definitions = append(definitions, applying(definition))
	}
	return CapabilityPlan{Definitions: definitions, Reservations: c.reservations, SSHReservations: c.sshClaims, Secrets: c.secrets, Warnings: c.warnings}, nil
}

// applying declares a double's data-loss as the overwrite its apply performs,
// and dataLossOf as the data its removal removes, so the engine derives it.
func applying(definition reconciliation.BlockDefinition) reconciliation.BlockDefinition {
	if slices.Contains(definition.Consumes, reconciliation.AuthorizationDataLoss) {
		definition.Applies = append(slices.Clone(definition.Applies), reconciliation.RemovedEffect(reconciliation.EffectDiskOverwrite, reconciliation.ExternalOf(definition.ID), "whatever "+definition.Object+" held"))
	}
	definition.Consumes = nil
	return definition
}

func dataLossOf(block reconciliation.Block, tokens []string) []reconciliation.LocatedEffect {
	if !slices.Contains(tokens, reconciliation.AuthorizationDataLoss) {
		return nil
	}
	return []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.ExternalOf(block.ID), "the data of "+block.Object)}
}

func (c *testCapability) Unsupported(*compilation.State) []Refusal { return c.unsupported }

// Claimed holds every object of a kind the double plans blocks of, as a
// capability bound to that kind would.
func (c *testCapability) Claimed(catalog api.Catalog) []string {
	return plannedKinds(c.definitions, catalog)
}

func plannedKinds(definitions []reconciliation.BlockDefinition, catalog api.Catalog) []string {
	var claimed []string
	for _, object := range catalog.Objects() {
		if slices.ContainsFunc(definitions, func(definition reconciliation.BlockDefinition) bool { return definition.Kind == string(object.Kind()) }) {
			claimed = append(claimed, object.Identity())
		}
	}
	return claimed
}

func (c *testCapability) next(outcomes *[]Result) Result {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if len(*outcomes) == 0 {
		return Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}
	}
	value := (*outcomes)[0]
	*outcomes = (*outcomes)[1:]
	return value
}

func (c *testCapability) ProvedClaim(contextName string, block reconciliation.Block, _ json.RawMessage) (infrastructureservices.HostReservation, bool, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	keys, found := c.claims[block.ID]
	return infrastructureservices.HostReservation{Context: contextName, Kind: "substrate-physical", Service: block.ID, Keys: keys}, found, nil
}

func (c *testCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	c.mutex.Lock()
	rejects := c.rejects
	c.mutex.Unlock()
	if rejects == nil {
		return nil
	}
	return rejects(block, verb, evidence)
}

func (c *testCapability) Apply(ctx context.Context, execution Execution) (Result, error) {
	c.mutex.Lock()
	c.applies = append(c.applies, execution.Block.ID)
	c.calls = append(c.calls, "apply:"+execution.Block.ID)
	c.material = append(c.material, maps.Clone(execution.Material))
	c.executions = append(c.executions, execution)
	hold, released, scripted, failure := c.hold, c.released, c.outcomeFor[execution.Block.ID], c.errorFor[execution.Block.ID]
	if c.expiries[execution.Block.ID] > 0 {
		c.expiries[execution.Block.ID]--
		failure = ProofExpired{Objects: c.expiring[execution.Block.ID], Refusal: errors.New("the proof expired")}
	}
	c.mutex.Unlock()
	if hold != nil {
		hold(execution.Block.ID)
	}
	if released != nil {
		defer released(execution.Block.ID)
	}
	if scripted.Outcome != "" || failure != nil {
		if failure != nil {
			return Result{Outcome: reconciliation.OutcomeFailed}, failure
		}
		scripted.Produced = c.identified(execution.Block, scripted.Produced)
		return scripted, nil
	}
	if c.refused(execution) {
		return Result{Outcome: reconciliation.OutcomeFailed}, errors.New("the endpoint refused the credential")
	}
	if execution.Progress != nil {
		execution.Progress(ctx, "pull-image", "running", c.groupBytes)
		execution.Progress(ctx, "pull-image", "ok", ByteProgress{})
	}
	if c.extraGroup != "" {
		execution.Progress(ctx, c.extraGroup, "ok", ByteProgress{})
	}
	if execution.Output != nil {
		_, _ = execution.Output.Write([]byte("TASK [acquire the image]\nok: [controller]\n"))
	}
	c.print(execution)
	if c.applyErr != nil {
		return Result{Outcome: reconciliation.OutcomeFailed}, c.applyErr
	}
	result := c.next(&c.outcomes)
	result.Produced = c.identified(execution.Block, result.Produced)
	if result.Outcome == reconciliation.OutcomeFailed {
		return result, errors.New("capability failed")
	}
	return result, nil
}

func (c *testCapability) Destroy(_ context.Context, execution Execution) (Result, error) {
	c.record(&c.destroys, execution.Block.ID)
	c.recordExecution(execution)
	c.mutex.Lock()
	hold := c.destroyHold
	c.mutex.Unlock()
	if hold != nil {
		hold(execution.Block.ID)
	}
	c.print(execution)
	if c.refused(execution) {
		return Result{Outcome: reconciliation.OutcomeFailed}, errors.New("the endpoint refused the credential")
	}
	return c.next(&c.outcomes), nil
}

func (c *testCapability) Observe(_ context.Context, execution Execution) (Observation, error) {
	return c.observe("observe:", execution)
}

// ObserveRemoval answers from the same script as Observe, and names itself in
// calls, so a test proves which of the two a resolution asked.
func (c *testCapability) ObserveRemoval(_ context.Context, execution Execution) (Observation, error) {
	return c.observe("observe-removal:", execution)
}

func (c *testCapability) observe(call string, execution Execution) (Observation, error) {
	c.record(&c.observes, execution.Block.ID)
	c.record(&c.calls, call+execution.Block.ID)
	c.recordExecution(execution)
	c.mutex.Lock()
	hold := c.observeHold
	c.mutex.Unlock()
	if hold != nil {
		hold(execution.Block.ID)
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.observeErr != nil {
		return Observation{}, c.observeErr
	}
	if len(c.observations) == 0 {
		return Observation{Effect: reconciliation.EffectUnknown}, nil
	}
	value := c.observations[0]
	c.observations = c.observations[1:]
	c.mutex.Unlock()
	value.Produced = c.identified(execution.Block, value.Produced)
	c.mutex.Lock()
	return value, nil
}

type testResolver struct {
	capability Capability
	bindings   []CapabilityBinding
	missing    bool
}

func (testResolver) Agree() error { return nil }

func (r testResolver) Bindings() []CapabilityBinding {
	if len(r.bindings) != 0 {
		return r.bindings
	}
	return []CapabilityBinding{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}}
}

func (r testResolver) Resolve(kind, implementation string) (Capability, bool) {
	if r.missing || !slices.Contains(r.Bindings(), CapabilityBinding{Kind: kind, Implementation: implementation}) {
		return nil, false
	}
	return r.capability, true
}

type testCompiler struct {
	state *compilation.State
	err   error
}

func (c testCompiler) Compile(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	if c.err != nil {
		return nil, nil, c.err
	}
	return c.state, &compilation.Report{}, nil
}

type testBinder struct {
	bound    []string
	released []string
	issued   int
	// producedReads counts each produced entry custody unseals.
	producedReads int
	material      map[string]secrets.Material
	bindErr       error
	// releaseErr fails every Release, as a custody store that cannot drop a
	// binding does, before anything is released.
	releaseErr error
	// bindingsErr fails every listing, as a custody store that cannot be read
	// does.
	bindingsErr error
	// heldErr fails every metadata listing of custody, as a keyring that
	// cannot read its metadata does.
	heldErr error
	// lost names bindings the store no longer lists although no Release took
	// them, as an earlier defect or an operator's edit of the keyring leaves;
	// unreadable fails the Reopen of a binding it still lists with the error the
	// store gives for material it cannot read.
	lost       []string
	unreadable map[string]error
	// kill runs first in every Bind and Release, and in every Produce and
	// Withdraw that publishes, named by the point it would publish, so a test
	// can stop an invocation there; an error it returns fails it before
	// anything is bound, released, produced or withdrawn.
	kill func(point string) error
	// produced holds each produced entry's bytes by "<block>/<name>", as the
	// custody store keys it; journal lists every produced publication and
	// withdrawal in order. produceErr and withdrawErr fail every Produce and
	// Withdraw before anything changes.
	produced    map[string]string
	unproved    map[string]bool
	identities  map[string]string
	journal     []string
	produceErr  error
	withdrawErr error
	// readErr fails the read of a produced entry by "<block>/<name>", as a
	// custody store that cannot be read or a cancelled read does.
	readErr map[string]error
	// versions names each Secret's current version once a test tracks them;
	// a binding then pins the versions current when it was issued, and a
	// version's material comes from versionMaterial. rebinds lists every
	// rebind in order.
	versions        map[string]string
	pins            map[string]map[string]string
	versionMaterial map[string]secrets.Material
	rebinds         []custody.RebindRequest
	// binds lists every bind request in order.
	binds []custody.BindRequest
	// declared is each tracked Secret's type and source, as a pin read sees them.
	declared map[string]secrets.VersionDeclaration
}

// Pins models a material-free read of what each live binding pins and what is current.
func (b *testBinder) Pins(context.Context, custody.PinsRequest) (custody.Pins, error) {
	pins := custody.Pins{Bindings: map[string]map[string]string{}, Current: map[string]secretstore.Version{}, Versions: map[string]secrets.VersionDeclaration{}}
	declaration := func(name string) secrets.VersionDeclaration {
		declared := b.declared[name]
		declared.Name = name
		return declared
	}
	for binding, pinned := range b.pins {
		if slices.Contains(b.released, binding) {
			continue
		}
		pins.Bindings[binding] = maps.Clone(pinned)
		for name, version := range pinned {
			pins.Versions[version] = declaration(name)
		}
	}
	for name, version := range b.versions {
		pins.Versions[version] = declaration(name)
		pins.Current[name] = secretstore.Version{ID: version, Declaration: declaration(name)}
	}
	return pins, nil
}

// PrepareRebind models the store's rebind inside a lent area.
func (b *testBinder) PrepareRebind(_ context.Context, request custody.RebindRequest) (custody.ScopedRebind, error) {
	return func(ctx context.Context, _ secretstore.Context, area secretstore.Area) (secretstore.Binding, error) {
		if err := lendLent(area); err != nil {
			return secretstore.Binding{}, err
		}
		return b.Rebind(ctx, request)
	}, nil
}

func (b *testBinder) PinsInArea(ctx context.Context, _ secretstore.Context, area secretstore.Area) (custody.Pins, error) {
	if err := lendLent(area); err != nil {
		return custody.Pins{}, err
	}
	return b.Pins(ctx, custody.PinsRequest{})
}

// pinCurrent pins binding to the versions of names current now.
func (b *testBinder) pinCurrent(binding string, names []string) {
	if b.versions == nil {
		return
	}
	if b.pins == nil {
		b.pins = map[string]map[string]string{}
	}
	pinned := map[string]string{}
	for _, name := range names {
		pinned[name] = b.versions[name]
	}
	b.pins[binding] = pinned
}

// versioned is the bound material of one Secret at one version.
func (b *testBinder) versioned(name, version string) secretstore.BoundMaterial {
	value, ok := b.versionMaterial[version]
	if !ok {
		value = b.material[name]
	}
	parts := map[secrets.Part][]byte{}
	for _, part := range value.Parts() {
		parts[part], _ = value.Part(part)
	}
	return secretstore.BoundMaterial{
		Version:  secretstore.Version{ID: version, Declaration: secrets.VersionDeclaration{Name: name}},
		Material: secrets.NewMaterial(parts),
	}
}

// Rebind models the store: a new binding pins what the old one pins except
// each named Secret, pinned to its current version.
func (b *testBinder) Rebind(ctx context.Context, request custody.RebindRequest) (secretstore.Binding, error) {
	if err := ctx.Err(); err != nil {
		return secretstore.Binding{}, err
	}
	if b.kill != nil {
		if err := b.kill("publish secret binding"); err != nil {
			return secretstore.Binding{}, err
		}
	}
	if b.bindErr != nil {
		return secretstore.Binding{}, b.bindErr
	}
	pinned, held := b.pins[request.BindingID]
	if !held {
		return secretstore.Binding{}, secretstore.Failure("input", "secret binding does not exist")
	}
	next := maps.Clone(pinned)
	for _, name := range request.Names {
		next[name] = b.versions[name]
	}
	b.issued++
	binding := fmt.Sprintf("bind-%d", b.issued)
	b.pins[binding] = next
	b.rebinds = append(b.rebinds, request)
	return secretstore.Binding{ID: binding}, nil
}

// Produce models the custody store: one publication for the block, which an
// output equal to its entry does not need.
func (b *testBinder) Produce(ctx context.Context, selected secretstore.Context, area secretstore.Area, request custody.ProduceRequest) ([]secretstore.Produced, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if selected.Name != testContextName || selected.Mode != "ready" {
		return nil, errors.New("produced material was offered for another context")
	}
	next := maps.Clone(b.produced)
	if next == nil {
		next = map[string]string{}
	}
	unproved := maps.Clone(b.unproved)
	if unproved == nil {
		unproved = map[string]bool{}
	}
	identities := maps.Clone(b.identities)
	if identities == nil {
		identities = map[string]string{}
	}
	result := make([]secretstore.Produced, 0, len(request.Outputs))
	for _, output := range request.Outputs {
		key := request.Block + "/" + output.Name
		entry := secretstore.Produced{Block: request.Block, Name: output.Name, Version: "ver-" + request.Block + "-" + output.Name}
		if _, held := next[key]; held && output.Unproved {
			result = append(result, entry)
			continue
		}
		value, _ := output.Material.Part(secrets.ValuePart)
		next[key] = string(value)
		clear(value)
		if output.Identity != "" {
			identities[key] = output.Identity
		}
		if output.Unproved {
			unproved[key] = true
		} else {
			delete(unproved, key)
		}
		result = append(result, entry)
	}
	if maps.Equal(next, b.produced) && maps.Equal(unproved, b.unproved) && maps.Equal(identities, b.identities) {
		return result, nil
	}
	if b.kill != nil {
		if err := b.kill("publish produced material"); err != nil {
			return nil, err
		}
	}
	if b.produceErr != nil {
		return nil, b.produceErr
	}
	if err := publishLent(area); err != nil {
		return nil, err
	}
	event := "produce "
	if slices.ContainsFunc(request.Outputs, func(output secretstore.ProducedInput) bool { return output.Unproved }) {
		event = "produce unproved "
	}
	b.produced, b.unproved, b.identities = next, unproved, identities
	b.journal = append(b.journal, event+request.Block)
	return result, nil
}

// Holds reports whether custody holds the entry of block and name.
func (b *testBinder) Holds(ctx context.Context, selected secretstore.Context, area secretstore.Area, block, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := lendLent(area); err != nil {
		return false, err
	}
	if selected.Name != testContextName {
		return false, errors.New("produced material was read from another context")
	}
	_, held := b.produced[block+"/"+name]
	return held, nil
}

// producedEntries names every produced entry with its bytes, sorted, an
// unproved one marked so.
func (b *testBinder) producedEntries() []string {
	entries := make([]string, 0, len(b.produced))
	for key, value := range b.produced {
		if b.unproved[key] {
			key += " (unproved)"
		}
		entries = append(entries, key+"="+value)
	}
	slices.Sort(entries)
	return entries
}

// HeldProduced names every entry custody holds, from metadata alone.
func (b *testBinder) HeldProduced(ctx context.Context, request custody.ReadProducedRequest) ([]secretstore.Produced, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.ContextName != testContextName {
		return nil, nil
	}
	if b.heldErr != nil {
		return nil, b.heldErr
	}
	return b.heldEntries(), nil
}

// HeldProducedInArea names, through the lent area, every entry custody holds.
func (b *testBinder) HeldProducedInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area) ([]secretstore.Produced, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := lendLent(area); err != nil {
		return nil, err
	}
	if selected.Name != testContextName {
		return nil, nil
	}
	if b.heldErr != nil {
		return nil, b.heldErr
	}
	return b.heldEntries(), nil
}

func (b *testBinder) heldEntries() []secretstore.Produced {
	var held []secretstore.Produced
	for _, key := range slices.Sorted(maps.Keys(b.produced)) {
		block, name, _ := strings.Cut(key, "/")
		held = append(held, secretstore.Produced{Block: block, Name: name, Version: "ver-" + block + "-" + name, Unproved: b.unproved[key], Identity: b.identities[key]})
	}
	return held
}

func (b *testBinder) WithdrawBlocks(ctx context.Context, selected secretstore.Context, area secretstore.Area, blocks []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if selected.Name != testContextName {
		return false, errors.New("produced material was withdrawn from another context")
	}
	var named []string
	for key := range b.produced {
		if slices.Contains(blocks, strings.SplitN(key, "/", 2)[0]) {
			named = append(named, key)
		}
	}
	if len(named) == 0 {
		return false, nil
	}
	if b.kill != nil {
		if err := b.kill("withdraw produced material"); err != nil {
			return false, err
		}
	}
	if b.withdrawErr != nil {
		return false, b.withdrawErr
	}
	if err := publishLent(area); err != nil {
		return false, err
	}
	for _, key := range named {
		delete(b.produced, key)
		delete(b.unproved, key)
		delete(b.identities, key)
	}
	slices.Sort(named)
	b.journal = append(b.journal, "withdraw "+strings.Join(named, " "))
	return true, nil
}

func (b *testBinder) Bind(_ context.Context, request custody.BindRequest) (secretstore.Binding, error) {
	if b.kill != nil {
		if err := b.kill("publish secret binding"); err != nil {
			return secretstore.Binding{}, err
		}
	}
	if b.bindErr != nil {
		return secretstore.Binding{}, b.bindErr
	}
	b.bound = append(b.bound, request.Names...)
	b.binds = append(b.binds, request)
	b.issued++
	b.pinCurrent(fmt.Sprintf("bind-%d", b.issued), request.Names)
	return secretstore.Binding{ID: fmt.Sprintf("bind-%d", b.issued)}, nil
}

// Reopen models the store: a released binding is gone, so an operation that
// still needs its material can no longer acquire it.
func (b *testBinder) Reopen(_ context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	if slices.Contains(b.released, request.BindingID) {
		return nil, errors.New("secret binding does not exist")
	}
	if slices.Contains(b.lost, request.BindingID) {
		return nil, secretstore.Failure("input", "secret binding does not exist")
	}
	if err := b.unreadable[request.BindingID]; err != nil {
		return nil, err
	}
	if pinned, held := b.pins[request.BindingID]; held {
		out := []secretstore.BoundMaterial{}
		for _, name := range slices.Sorted(maps.Keys(pinned)) {
			out = append(out, b.versioned(name, pinned[name]))
		}
		return out, nil
	}
	out := []secretstore.BoundMaterial{}
	for name, value := range b.material {
		out = append(out, secretstore.BoundMaterial{
			Version:  secretstore.Version{Declaration: secrets.VersionDeclaration{Name: name}},
			Material: value,
		})
	}
	return out, nil
}

// Bindings lists what the store still holds: every binding issued and not yet
// released.
func (b *testBinder) Bindings(context.Context, custody.BindingsRequest) ([]string, error) {
	if b.bindingsErr != nil {
		return nil, b.bindingsErr
	}
	held := []string{}
	for issued := 1; issued <= b.issued; issued++ {
		if binding := fmt.Sprintf("bind-%d", issued); !slices.Contains(b.released, binding) && !slices.Contains(b.lost, binding) {
			held = append(held, binding)
		}
	}
	return held, nil
}

// Release refuses a cancelled context before anything else, as the custody
// store does.
func (b *testBinder) Release(ctx context.Context, request custody.BindingRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if b.kill != nil {
		if err := b.kill("release secret binding"); err != nil {
			return false, err
		}
	}
	if b.releaseErr != nil {
		return false, b.releaseErr
	}
	b.released = append(b.released, request.BindingID)
	return true, nil
}

type testHost struct {
	identity evidence.InstalledHostIdentity
}

func (h testHost) Identity(context.Context) (evidence.InstalledHostIdentity, error) {
	return h.identity, nil
}

type testAutomation struct{ digest string }

func (a testAutomation) CatalogDigest() string { return a.digest }

// testGuard stands in for the controller runtime's launch guard. Blocks
// running at the same time each enter it, exactly as they do the real one, so
// what it counts is guarded. An unpublished runtime refuses every launch.
type testGuard struct {
	mutex       sync.Mutex
	calls       int
	launched    []prerequisites.Runtime
	unpublished bool
}

func (g *testGuard) WithPython(ctx context.Context, runtime prerequisites.Runtime, use func(prerequisites.PythonLaunch) error) error {
	g.mutex.Lock()
	g.calls++
	g.launched = append(g.launched, runtime)
	unpublished := g.unpublished
	g.mutex.Unlock()
	if unpublished {
		return prerequisites.ErrRuntimeUnavailable
	}
	return use(prerequisites.PythonLaunch{Program: "/runtime/bin/python", Shim: "/runtime/bootwright-python"})
}

func (g *testGuard) Published(context.Context, prerequisites.Runtime) (bool, error) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return !g.unpublished, nil
}

// testSetup stands in for the controller setup record every launch reads.
type testSetup struct {
	mutex sync.Mutex
	view  prerequisites.SetupView
	reads int
}

func (s *testSetup) ReadSetup(context.Context) (prerequisites.SetupView, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.reads++
	return s.view, nil
}

func (s *testSetup) set(view prerequisites.SetupView) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.view = view
}

// testLock is the runtime lock the harness's build embeds.
var testLock = RuntimeLock{Digest: strings.Repeat("4", 64), AnsibleCore: "2.21.5"}

// completedSetup is a setup record whose receipt chose the interpreter of
// one Python ABI.
func completedSetup(abi, version string) prerequisites.SetupView {
	return prerequisites.SetupView{Exists: true, State: prerequisites.SetupState{
		Format: prerequisites.SetupStateFormat,
		Receipt: &prerequisites.HostReceipt{Lock: testLock.Digest, Runtime: prerequisites.ReceiptRuntime{
			Interpreter: "/usr/bin/python" + abi, Python: version, ABI: abi, AnsibleCore: testLock.AnsibleCore,
		}},
	}}
}

func (g *testGuard) entered() int {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return g.calls
}

type testConfirmer struct {
	asked     int
	decline   bool
	questions []confirm.Question
}

func (*testConfirmer) Interactive() bool { return true }

// unanswered is an operator who is present but whom no prompt reaches: a run
// that skips its confirmation proceeds attended, and one that asks refuses.
var unanswered = confirm.Func(func(context.Context, confirm.Question) error { return errors.New("no operator answers") })

func (c *testConfirmer) Confirm(_ context.Context, asked confirm.Question) error {
	c.asked++
	c.questions = append(c.questions, asked)
	if c.decline {
		return errors.New("declined")
	}
	return nil
}

type testPresenter struct{ presented []PlanResult }

func (p *testPresenter) PresentLifecyclePlan(_ context.Context, result PlanResult) error {
	p.presented = append(p.presented, result)
	return nil
}

// testClock advances a second per reading so records carry distinct stamps.
// Blocks running at the same time stamp their own records through it, so it is
// guarded: the production clock is the wall clock, which needs no guard.
type testClock struct {
	mutex  sync.Mutex
	moment time.Time
}

func (c *testClock) Now() time.Time {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.moment = c.moment.Add(time.Second)
	return c.moment
}

func (h *harness) update(revision string, sources desiredstate.Sources) {
	h.workspace.update(revision, sources)
}

func (w *testWorkspace) update(revision string, sources desiredstate.Sources) {
	if w.revisions == nil {
		w.revisions = map[string]desiredstate.Sources{}
	}
	w.revisions[w.revision] = w.inputs
	w.revision = fixtureRevision(revision)
	w.inputs = sources
}

// publishEdit publishes a new revision of the workspace whose objects differ
// from the ones the service compiled before, and returns the service reading it.
func publishEdit(t *testing.T, w *testWorkspace, service Service) Service {
	t.Helper()
	frozen, _, err := service.compiler.Compile(t.Context(), w.inputs)
	if err != nil {
		t.Fatal(err)
	}
	sources := diffSources("kind: Environment\n# edited\n")
	compiler := sourcesCompiler{states: map[string]*compilation.State{
		digestOf(w.inputs): frozen, digestOf(sources): diffState(serverObject("edited", "v1")),
	}}
	w.update("rev-edited", sources)
	return service.reconfigured(func(c *TestConfig) { c.Compiler = compiler })
}

type harness struct {
	service    Service
	workspace  *testWorkspace
	capability *testCapability
	binder     *testBinder
	confirmer  *testConfirmer
	presenter  *testPresenter
	guard      *testGuard
	setup      *testSetup
	entropy    []byte
	nonces     uint64
}

func definition(id string) reconciliation.BlockDefinition {
	return reconciliation.BlockDefinition{
		ID: id, Description: "serve " + id, Stage: reconciliation.StageInfrastructureServices,
		Kind: "ArtifactServer", Object: id,
		Implementation: "artifact-server-nginx-v1", ContentDigest: strings.Repeat("c", 64),
		Request: json.RawMessage(`{"name":"` + id + `"}`),
		Groups:  []reconciliation.Group{{ID: "pull-image", Description: "acquire the pinned server image", Machines: []string{"controller"}}},
	}
}

func newHarness(t *testing.T, blocks ...string) *harness {
	t.Helper()
	definitions := make([]reconciliation.BlockDefinition, 0, len(blocks))
	for _, id := range blocks {
		definitions = append(definitions, definition(id))
	}
	return newPlannedHarness(t, definitions)
}

func newPlannedHarness(t *testing.T, definitions []reconciliation.BlockDefinition) *harness {
	t.Helper()
	return newTestService(t, definitions)
}

// newTestService is the one builder of a test Service: the default ports over
// the given block definitions, changed by options before the Service is built.
func newTestService(t *testing.T, definitions []reconciliation.BlockDefinition, options ...testOption) *harness {
	t.Helper()
	host, err := evidence.NewInstalledHostIdentity(evidence.LinuxInstalledIdentityV1,
		"0123456789abcdef0123456789abcdef", "12345678-1234-5678-9abc-def012345678", "fedcba98-7654-3210-fedc-ba9876543210")
	if err != nil {
		t.Fatal(err)
	}
	digest, err := host.PrivateDigest()
	if err != nil {
		t.Fatal(err)
	}
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(
		api.FieldValue{Name: "controller", Value: api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})},
	))})
	pristine, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	workspace := &testWorkspace{
		area: newArea(), logArea: newArea(), runArea: newArea(), journal: newArea(), evidence: pristine, revision: testRevision,
		inputs: desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
			desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\n")),
		}},
		controller: prerequisites.StorageView{
			Exists: true, Initialized: true, Prepared: true,
			State: prerequisites.HostState{
				Host:     host,
				Bindings: []prerequisites.ControllerBinding{{Context: testContextName, Machine: "controller", HostDigest: digest}},
			},
		},
	}
	capability := &testCapability{definitions: definitions, secrets: []string{"artifact-server-tls"}}
	binder := &testBinder{material: pinnedHostMaterial()}
	binder.material["artifact-server-tls"] = secrets.NewMaterial(nil)
	confirmer := &testConfirmer{}
	presenter := &testPresenter{}
	guard := &testGuard{}
	setup := &testSetup{view: completedSetup("3.14", "3.14.8")}
	clock := &testClock{moment: time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)}
	h := &harness{workspace: workspace, capability: capability, binder: binder, confirmer: confirmer, presenter: presenter, guard: guard, setup: setup}
	h.entropy = []byte{1}
	config := TestConfig{Workspace: workspace, Compiler: testCompiler{state: compilation.NewState(catalog, catalog, nil)}, Binder: binder,
		Host: testHost{identity: host}, Automation: testAutomation{digest: testAutomaton}, Guard: guard, Capabilities: testResolver{capability: capability},
		Options: Options{
			Contracts: func(block reconciliation.Block) (ExecutionContract, bool) {
				for _, definition := range h.capability.definitions {
					if definition.ID == block.ID {
						return ExecutionContract{ContentDigest: definition.ContentDigest, Fingerprint: strings.Repeat("4", 64)}, true
					}
				}
				return ExecutionContract{ContentDigest: block.ContentDigest, Fingerprint: strings.Repeat("4", 64)}, true
			},
			Confirmer: confirmer, Presenter: presenter, Clock: clock, EffectBearing: domainEffects,
			Entropy: func(buffer []byte) (int, error) {
				// A journal nonce draws from its own counter, so the
				// operation identities a journey names stay where they were.
				if len(buffer) == 32 {
					h.nonces++
					for index := range buffer {
						buffer[index] = byte(h.nonces >> (8 * (index % 8)))
					}
					return len(buffer), nil
				}
				for index := range buffer {
					buffer[index] = h.entropy[0]
				}
				h.entropy[0]++
				return len(buffer), nil
			},
			// One block at a time, so a journey asserting an exact order reads
			// one schedule rather than a race. The scheduler's own suite raises
			// the bound and asserts what running blocks together proves.
			Concurrency: 1,
			Selection:   func(context.Context) (string, error) { return testContextName, nil },
			Executable:  Executable{Version: "devel", Commit: "abcdef1"},
			JournalActor: func(context.Context) (operationstore.JournalActor, error) {
				return operationstore.JournalActor{UID: 1000, Login: "operator"}, nil
			},
			Operations: func(records, logs operationstore.Area) OperationStore {
				return testOperationStore(records, logs, clock.Now)
			},
			Setup: setup,
			Lock:  testLock,
		}}
	for _, option := range options {
		option(&config)
	}
	h.service = NewForTest(config)
	return h
}

func TestFreshApplyRegistersExecutesAndPublishesEvidence(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result == nil {
		t.Fatalf("apply = %+v (%v)", result, err)
	}
	if result.Receipt.State != "done" || result.Receipt.Next != "none" || !reconciliation.ValidOperationID(result.Receipt.Operation) {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.applies, []string{"artifact-server-lab"}) {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
	if !slices.Equal(h.binder.bound, []string{"artifact-server-tls"}) {
		t.Fatalf("bound secrets = %v", h.binder.bound)
	}
	applied, err := reconciliation.EvidenceFor(reconciliation.Apply, reconciliation.OperationDone, false)
	if err != nil {
		t.Fatal(err)
	}
	want := recordOf(t, applied)
	if !sameEvidence(h.workspace.evidence, want) {
		t.Fatalf("evidence = %q, want %q", h.workspace.evidence, want)
	}
	if len(h.workspace.reservations) == 0 && len(h.capability.reservations) != 0 {
		t.Fatal("the operation did not publish its host reservations")
	}
	if h.guard.calls != 1 {
		t.Fatalf("execution guard calls = %d", h.guard.calls)
	}
	if len(result.Logs) == 0 {
		t.Fatal("the operation created no private log")
	}
}

// Setup prepares a host without claiming any context, so the first apply is
// what records this context against it. A later apply revalidates exactly that
// relationship instead of publishing another one.
func TestFirstApplyBindsTheContextToItsControllerHost(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.workspace.controller.State.Bindings = nil
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	bindings := h.workspace.controller.State.Bindings
	if len(bindings) != 1 || bindings[0].Context != testContextName || bindings[0].Machine != "controller" {
		t.Fatalf("bindings = %#v", bindings)
	}
	if h.workspace.binds != 1 {
		t.Fatalf("binds = %d", h.workspace.binds)
	}
	// Destroying and applying again revalidates the same binding.
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.workspace.controller.State.Bindings) != 1 {
		t.Fatalf("a repeated apply republished the binding: %#v", h.workspace.controller.State.Bindings)
	}
}

// A context already bound to another controller Machine is never silently
// rebound, and the refusal happens before the operation registers.
func TestApplyRefusesToRebindAnEstablishedContext(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.workspace.controller.State.Bindings = []prerequisites.ControllerBinding{
		{Context: testContextName, Machine: "replacement", HostDigest: h.workspace.controller.State.Bindings[0].HostDigest},
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if diagnostics.Of(err)[0].Code != "controller.identity" {
		t.Fatalf("rebind error = %v", err)
	}
	if len(h.capability.applies) != 0 {
		t.Fatalf("a refused binding still executed %v", h.capability.applies)
	}
}

// An unprepared host refuses before any effect and names setup, because no
// context can claim a host that has none of the shared prerequisites.
func TestApplyRefusesAnUnpreparedControllerHost(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.workspace.controller.Prepared = false
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if diagnostics.Of(err)[0].Code != "engine.controller-unprepared" || !strings.Contains(diagnostics.Of(err)[0].Remediation, "bootwright install") {
		t.Fatalf("unprepared host error = %v", err)
	}
	if len(h.capability.applies) != 0 || h.workspace.binds != 0 {
		t.Fatalf("a refused host still executed %v", h.capability.applies)
	}
}

// testProgress collects the stream the presenter would render. Blocks running
// at the same time report from their own goroutines, exactly as they do to the
// real presenter, so this one is guarded the same way.
type testProgress struct {
	mutex          sync.Mutex
	rows           []string
	bytes          []ByteProgress
	location       string
	named          LogLocation
	rowsAtLocation int
}

func (p *testProgress) ReportProgress(_ context.Context, event ProgressEvent) {
	row := event.Description + ":" + event.Detail + ":" + event.Status
	if event.Total != 0 {
		row += ":" + strconv.Itoa(event.Position) + "/" + strconv.Itoa(event.Total)
	}
	if event.Phase != EffectPhase {
		row = event.Phase + ":" + row
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.rows = append(p.rows, row)
	if event.Bytes.Known() {
		p.bytes = append(p.bytes, event.Bytes)
	}
}

func (p *testProgress) ReportLogLocation(_ context.Context, location LogLocation) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.location, p.named = location.Path, location
	p.rowsAtLocation = len(p.rows)
}

// reported copies the stream so an assertion reads a stable list.
func (p *testProgress) reported() []string {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return slices.Clone(p.rows)
}

// Progress names each block by its description and each group by the frozen
// plan's own description of it, so the operator never reads an identifier.
func TestProgressNamesBlocksAndGroupsFromTheFrozenPlan(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"serve artifact-server-lab::running:1/1",
		"serve artifact-server-lab:acquire the pinned server image:running:1/1",
		"serve artifact-server-lab:acquire the pinned server image:ok:1/1",
		"serve artifact-server-lab::done:1/1",
	}
	if !slices.Equal(progress.rows, want) {
		t.Fatalf("progress = %q, want %q", progress.rows, want)
	}
}

// A group's byte progress rides its running row to the reporter and moves
// neither the row text nor the count of settled groups.
func TestProgressCarriesAGroupsBytesWithoutChangingItsRows(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	h.capability.groupBytes = ByteProgress{Completed: 512, Total: 2048}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if want := []ByteProgress{{Completed: 512, Total: 2048}}; !slices.Equal(progress.bytes, want) {
		t.Fatalf("reported bytes = %+v, want %+v", progress.bytes, want)
	}
	if len(progress.rows) != 4 {
		t.Fatalf("progress = %q", progress.rows)
	}
}

func TestAGroupsNoteReplacesItsRowsDescriptionWhileItRuns(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	progress := &testProgress{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	h.capability.groupBytes = ByteProgress{Note: "waiting for the image registry, no answer for 3 min (refused)"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	noted := slices.IndexFunc(progress.rows, func(row string) bool {
		return strings.Contains(row, ":waiting for the image registry, no answer for 3 min (refused):running")
	})
	if noted < 0 || len(progress.rows) != 4 {
		t.Fatalf("progress = %q, want the running row worded by its note", progress.rows)
	}
}

func TestBusyLifecycleRecoveryDoesNotPromptOrPublish(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "artifact-server-lab")
	request := ApplyRequest{ContextName: "lab"}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	first, err := h.service.Apply(ctx, request)
	if err == nil || first == nil || first.Receipt.State != "failed" {
		t.Fatalf("first apply = %+v, %v", first, err)
	}
	records := maps.Clone(h.workspace.area.files)
	mutations := h.workspace.mutations
	h.workspace.transacting = true
	status, err := h.service.Status(ctx, StatusRequest{ContextName: "lab"})
	if err != nil || !status.MutationActive || status.Lifecycle.Operation != first.Receipt.Operation {
		t.Fatalf("status during mutation = %+v, %v", status, err)
	}
	for _, run := range []func() (*OperationResult, error){
		func() (*OperationResult, error) { return h.service.Apply(ctx, ApplyRequest{ContextName: "lab"}) },
		func() (*OperationResult, error) { return h.service.Destroy(ctx, DestroyRequest{ContextName: "lab"}) },
	} {
		result, err := run()
		reported := diagnostics.Of(err)
		if result != nil || len(reported) != 1 || reported[0].Code != "context.busy" ||
			!strings.Contains(reported[0].Remediation, "bootwright status --context lab") {
			t.Fatalf("busy operation = %+v, diagnostics = %#v", result, reported)
		}
	}
	if h.confirmer.asked != 1 || len(h.presenter.presented) != 1 || h.workspace.mutations != mutations ||
		!maps.EqualFunc(records, h.workspace.area.files, slices.Equal[[]byte]) {
		t.Fatal("a busy invocation presented a plan, prompted or mutated")
	}
	h.workspace.transacting = false
	status, err = h.service.Status(ctx, StatusRequest{ContextName: "lab"})
	if err != nil || status.MutationActive {
		t.Fatalf("status after release = %+v, %v", status, err)
	}
	if result, err := h.service.Apply(ctx, request); err != nil || result.Receipt.State != "done" || result.Receipt.Operation != first.Receipt.Operation {
		t.Fatalf("retry after release = %+v, %v", result, err)
	}
}

func TestDeclinedConfirmationRegistersNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.confirmer.decline = true
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab"}); err == nil {
		t.Fatal("a declined apply succeeded")
	}
	if h.confirmer.asked != 1 || len(h.presenter.presented) != 1 {
		t.Fatalf("confirmation asked=%d presented=%d", h.confirmer.asked, len(h.presenter.presented))
	}
	if len(h.workspace.area.files) != 0 {
		t.Fatalf("a declined apply wrote operation records: %v", slices.Collect(maps.Keys(h.workspace.area.files)))
	}
	if len(h.binder.bound) != 0 || len(h.workspace.reservations) != 0 || h.workspace.mutations != 0 {
		t.Fatal("a declined apply bound, reserved or mutated")
	}
	pristine, _ := reconciliation.InitialMutationRecord().Bytes()
	if !sameEvidence(h.workspace.evidence, pristine) {
		t.Fatal("a declined apply changed the context evidence")
	}
}

// A token no step consumes is refused once the plan that shows the consuming
// steps is presented; borrowed credentials are refused before any plan is.
func TestASuperfluousTokenRefusesAfterPresentingItsPlanAndBorrowedCredentialsBeforeAnyRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", Authorizations: []string{"data-loss"}, SkipConfirmation: true})
	refusedAs(t, err, authorizeUnneeded)
	if len(h.presenter.presented) != 1 || h.workspace.mutations != 0 {
		t.Fatal("a superfluous token refused without presenting its plan, or mutated")
	}
	_, err = h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true, SSH: borrowedOptions()})
	if code := firstCode(err); !refusedAsStop(code, engineBorrowedSSH) {
		t.Fatalf("borrowed credential refusal = %q", code)
	}
	if len(h.presenter.presented) != 1 || h.workspace.mutations != 0 {
		t.Fatal("a refused request presented a plan or mutated")
	}
}

// Each object a capability refuses is its own diagnostic, carrying the object,
// the reason the capability gave and its remedy, so plan and apply say why a
// cluster or Machine is refused and what to change rather than only naming it.
// An object two capabilities refuse alike is reported once, a refusal that
// names no remedy directs the operator to the object itself, and a refusal of
// one field carries that field's path.
func TestUnsupportedObjectsRefuseBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	cluster := Refusal{
		Kind: "OpenShiftCluster", Name: "sno",
		Reason:      "a declared node selects an install profile, so two installations would write its disk",
		Remediation: "remove spec.os.install from Machine/sno-01 or drop it from OpenShiftCluster/sno",
	}
	h.capability.unsupported = []Refusal{
		{Kind: "Machine", Name: "guest", Field: "$.spec.os.install.profileRef", Reason: "the install profile selects spec.subscription"},
		cluster, cluster,
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	want := []diagnostics.Diagnostic{
		{
			Severity: "error", Code: "plan.object-unsupported", Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone, Exits: planObjectUnsupported.Exits, Message: "the install profile selects spec.subscription", Field: "$.spec.os.install.profileRef", Remediation: "correct Machine/guest",
			Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: "Machine", Name: "guest"},
		},
		{
			Severity: "error", Code: "plan.object-unsupported", Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone, Exits: planObjectUnsupported.Exits, Message: cluster.Reason, Remediation: cluster.Remediation,
			Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: "OpenShiftCluster", Name: "sno"},
		},
	}
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
		t.Fatalf("unsupported refusal = %+v, want %+v", reported, want)
	}
	if len(h.workspace.area.files) != 0 || h.workspace.mutations != 0 {
		t.Fatal("an unsupported graph registered an operation")
	}
}

// An object of a kind no capability claims is refused by the engine itself,
// naming the object, that no capability realizes it, and the supported shape.
func TestAnUnclaimedObjectRefusesNamingItsReasonAndRemedy(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: withEnabledPlaybook()} })
	_, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	want := []diagnostics.Diagnostic{{
		Severity: "error", Code: "plan.object-unsupported", Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone, Exits: planObjectUnsupported.Exits, Message: "no capability of this executable runs an enabled CustomPlaybook",
		Remediation: "remove CustomPlaybook/tune from the selected Environment, or use an example within the supported shape such as " + supportedExample,
		Object:      &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: "CustomPlaybook", Name: "tune"},
	}}
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
		t.Fatalf("unclaimed refusal = %+v, want %+v", reported, want)
	}
}

// Repeating a completed apply over the same desired state is the ordinary way
// an operator asks whether anything is left to do. It settles without an
// effect, so a script may repeat the verb, and the destroy that follows still
// removes exactly what the first apply created.
func TestAppliedContextRepeatsWithoutEffectAndDestroysInstead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	first, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	applies, mutations, bound := len(h.capability.applies), h.workspace.mutations, len(h.binder.bound)
	repeated, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a repeated apply failed: %v", err)
	}
	if !repeated.Settled || repeated.Receipt.State != "done" || repeated.Receipt.Next != "none" {
		t.Fatalf("repeated apply = %+v", repeated.Receipt)
	}
	if repeated.Receipt.Operation != first.Receipt.Operation {
		t.Fatalf("a repeated apply named operation %q, want the completed %q", repeated.Receipt.Operation, first.Receipt.Operation)
	}
	if len(h.capability.applies) != applies {
		t.Fatalf("a repeated apply ran %d blocks", len(h.capability.applies)-applies)
	}
	if h.workspace.mutations != mutations {
		t.Fatal("a repeated apply opened a mutation transaction")
	}
	if len(h.binder.bound) != bound {
		t.Fatal("a repeated apply bound Secret material")
	}
	if len(repeated.Blocks) != 1 || repeated.Blocks[0].State != "done" {
		t.Fatalf("repeated apply blocks = %+v", repeated.Blocks)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != "done" || result.Receipt.Next != "none" {
		t.Fatalf("destroy = %+v (%v)", result, err)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
	pristine, _ := reconciliation.InitialMutationRecord().Bytes()
	if !sameEvidence(h.workspace.evidence, pristine) {
		t.Fatalf("a completed destroy left evidence %q", h.workspace.evidence)
	}
	if len(h.workspace.reservations) != 0 {
		t.Fatal("a completed destroy retained its host reservations")
	}
	if len(h.binder.released) == 0 {
		t.Fatal("a completed destroy retained its Secret bindings")
	}
}

// A context that owns nothing is already in the state a removal would leave
// it in, so the verb succeeds having done nothing rather than refusing.
func TestDestroyWithNothingOwnedSucceedsWithoutEffects(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("destroy without apply = %v", err)
	}
	if !result.Settled || result.Receipt.State != "done" || result.Receipt.Next != "none" {
		t.Fatalf("destroy without apply = %+v", result.Receipt)
	}
	if result.Receipt.Operation != "none" || len(result.Blocks) != 0 {
		t.Fatalf("destroy without apply named %q over %d blocks", result.Receipt.Operation, len(result.Blocks))
	}
	if len(h.capability.destroys) != 0 || h.workspace.mutations != 0 {
		t.Fatal("destroy without apply performed work")
	}
	if h.confirmer.asked != 0 {
		t.Fatal("destroy without apply asked for confirmation")
	}
}

// A completed removal leaves nothing to remove, so repeating it settles too.
func TestDestroyOverACompletedDestroySucceedsWithoutEffects(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	removals := len(h.capability.destroys)
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || !result.Settled || result.Receipt.State != "done" {
		t.Fatalf("repeated destroy = %+v (%v)", result, err)
	}
	if len(h.capability.destroys) != removals {
		t.Fatal("a repeated destroy removed something again")
	}
}

// A new content address over a completed apply is drift even when its objects
// repeat the applied ones: the apply settles it without running a block, and a
// changed object refuses (TestIncompatibleChangesOverACompletedApplyRefuse).
func TestApplyOverACompletedApplyWithAnInertRevisionSettlesWithoutABlock(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.update("rev-edited", desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\n# edited\n")),
	}})
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != "done" || len(result.Blocks) != 0 {
		t.Fatalf("apply over an inert revision = %v (%+v)", err, result)
	}
	if len(h.capability.applies) != 1 {
		t.Fatalf("an inert settlement ran %d blocks", len(h.capability.applies))
	}
}

func TestFailedBlockLeavesTheOperationContinuable(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || result == nil || result.Receipt.State != "failed" || result.Receipt.Next != "continue-apply" {
		t.Fatalf("failed apply = %+v (%v)", result, err)
	}
	applied, _ := reconciliation.EvidenceFor(reconciliation.Apply, reconciliation.OperationFailed, false)
	want := recordOf(t, applied)
	if !sameEvidence(h.workspace.evidence, want) {
		t.Fatalf("evidence = %q", h.workspace.evidence)
	}
	retried, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || retried.Receipt.State != "done" {
		t.Fatalf("retry = %+v (%v)", retried, err)
	}
	if len(h.capability.applies) != 2 {
		t.Fatalf("retry ran %d attempts", len(h.capability.applies))
	}
	if h.presenter.presented[1].Continuation != true {
		t.Fatal("a continuation was presented as a fresh plan")
	}
}

// A resolution is not an attempt: a block the live evidence proves unfinished
// is retried by the same invocation, and one it leaves unknown is not.
func TestUnknownOutcomeIsResolvedFromLiveEvidence(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		effect  reconciliation.EffectState
		state   string
		next    string
		retried bool
	}{
		"completed": {reconciliation.EffectCompleted, "done", "none", false},
		"no effect": {reconciliation.EffectNoEffect, "done", "none", true},
		"partial":   {reconciliation.EffectPartial, "done", "none", true},
		"unknown":   {reconciliation.EffectUnknown, "unknown", "resolve", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
			result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if err == nil || result.Receipt.State != "unknown" || result.Receipt.Next != "resolve" {
				t.Fatalf("unknown apply = %+v (%v)", result, err)
			}
			h.capability.observations = []Observation{{Effect: tc.effect}}
			resolved, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if resolved.Receipt.State != tc.state || resolved.Receipt.Next != tc.next {
				t.Fatalf("resolution = %+v (%v), want %s/%s", resolved.Receipt, err, tc.state, tc.next)
			}
			if len(h.capability.observes) != 1 {
				t.Fatalf("observations = %v", h.capability.observes)
			}
			wanted := 1
			if tc.retried {
				wanted = 2
			}
			if len(h.capability.applies) != wanted {
				t.Fatalf("applies = %v, want %d", h.capability.applies, wanted)
			}
		})
	}
}

// An observation that could not be performed is not an inconclusive
// observation. The operator needs the reason it never ran, because the
// unresolved diagnosis sends them to restore a target that was already
// reachable, and repeating the operation reproduces the same silence.
func TestAnObservationThatNeverRanReportsWhy(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved effect completed")
	}
	h.capability.observeErr = diagnostics.NewFailureWithRemediation(
		"controller.identity", "the controller runtime is unavailable", "", "run bootwright install")
	resolved, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil {
		t.Fatalf("a failed observation resolved cleanly = %+v", resolved.Receipt)
	}
	var named bool
	for _, reported := range diagnostics.Of(err) {
		if reported.Code == "controller.identity" && reported.Remediation == "run bootwright install" {
			named = true
		}
		if strings.HasPrefix(reported.Message, "the outcome of artifact-server-lab is still unknown") {
			t.Fatalf("a failed observation was reported as an inconclusive one = %+v", reported)
		}
	}
	if !named {
		t.Fatalf("resolution discarded why the observation never ran = %+v", diagnostics.Of(err))
	}
	if resolved.Receipt.State != "unknown" || resolved.Receipt.Next != "resolve" {
		t.Fatalf("receipt = %+v", resolved.Receipt)
	}
}

// A target the capability proves is part way realized and its own is the
// ordinary outcome of an interrupted effect. Resolving it to failed is what
// lets the operation converge it: an unknown block would start no retry, no
// removal and no deletion, so the context would have nowhere to go. The
// invocation that resolved it retries it, so one repetition is enough.
func TestAPartlyRealizedBlockIsConvergedByTheOperationThatResolvesIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved effect completed")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	resolved, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || resolved.Receipt.State != "done" {
		t.Fatalf("partial resolution = %+v (%v)", resolved.Receipt, err)
	}
	if len(h.capability.applies) != 2 || len(h.capability.observes) != 1 {
		t.Fatalf("applies = %v, observes = %v", h.capability.applies, h.capability.observes)
	}
}

// A partial resolution whose retry fails again leaves the block failed with the
// retry's own error as the way on, and the repetition retries it again.
func TestAPartlyRealizedBlockWhoseRetryFailsIsConvergedByRepeatingTheOperation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved effect completed")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	h.capability.errorFor = map[string]error{"artifact-server-lab": errors.New("the retry failed")}
	resolved, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || resolved.Receipt.State != "failed" {
		t.Fatalf("partial resolution = %+v (%v)", resolved.Receipt, err)
	}
	if len(h.capability.applies) != 2 || len(h.capability.observes) != 1 {
		t.Fatalf("applies = %v, observes = %v", h.capability.applies, h.capability.observes)
	}
	h.capability.errorFor = nil
	converged, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || converged.Receipt.State != "done" {
		t.Fatalf("convergence = %+v (%v)", converged.Receipt, err)
	}
	if len(h.capability.applies) != 3 || len(h.capability.observes) != 1 {
		t.Fatalf("applies = %v, observes = %v", h.capability.applies, h.capability.observes)
	}
}

// The same resolution frees a removal, because a failed operation admits a
// fresh destroy while an unknown one admits nothing at all. The resolving
// apply's own retry fails here, so the block is still there to take back.
func TestAPartlyRealizedBlockIsAlsoRemovable(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved effect completed")
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown block admitted a removal")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	h.capability.errorFor = map[string]error{"artifact-server-lab": errors.New("the retry failed")}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a partial resolution whose retry failed completed the operation")
	}
	removed, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || removed.Receipt.State != "done" {
		t.Fatalf("removal after a partial resolution = %+v (%v)", removed, err)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
}

// An interrupted removal is converged the same way, so a partial resolution is
// not an apply-only road out: the destroy that resolves it retries it.
func TestAPartlyRemovedBlockIsConvergedByTheRemovalThatResolvesIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unproved removal completed")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}}
	resolved, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || resolved.Receipt.State != "done" || resolved.Receipt.Verb != "destroy" {
		t.Fatalf("partial removal resolution = %+v (%v)", resolved.Receipt, err)
	}
	if len(h.capability.destroys) != 2 || len(h.capability.observes) != 1 {
		t.Fatalf("destroys = %v, observes = %v", h.capability.destroys, h.capability.observes)
	}
}

// The gate runs while no operation exists, so it is none of the plan's
// effects: it reports one check step and makes every block it probes a
// sub-step of it. Reported as an effect row per block, it printed the whole
// removal once before the log location and again after it, so an operator read
// every step twice and the second reading was the only real one.
func TestTheQuiescenceGateReportsOneCheckAheadOfEveryEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	progress := &testProgress{rowsAtLocation: -1}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	gate := []string{
		"check:prove nothing this removal takes back is still in use:ArtifactServer/artifact-server-lab:running",
		"check:prove nothing this removal takes back is still in use:ArtifactServer/machine-rhel-01:running",
		"check:prove nothing this removal takes back is still in use::ok",
	}
	if len(progress.rows) < len(gate) || !slices.Equal(progress.rows[:len(gate)], gate) {
		t.Fatalf("the gate reported %q, want %q", progress.rows, gate)
	}
	if progress.rowsAtLocation != len(gate) {
		t.Fatalf("the log location followed %d rows, want the %d the gate reported", progress.rowsAtLocation, len(gate))
	}
	for _, row := range progress.rows[len(gate):] {
		if strings.HasPrefix(row, CheckPhase+":") {
			t.Fatalf("a check reported after the log location: %q", row)
		}
	}
}

// A check closes with what it proved, exactly as a step does: the refusal is
// why the removal stopped, and a probe that never answered leaves the gate
// with no outcome to claim.
func TestTheQuiescenceGateClosesWithWhatItProved(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		arrange func(*harness)
		want    string
	}{
		"live": {
			arrange: func(h *harness) {
				h.capability.quiescence = map[string]Quiescence{
					"machine-rhel-01": {State: Live, Reason: "its domain is running"},
				}
			},
			want: "check:prove nothing this removal takes back is still in use::failed",
		},
		"faulted": {
			arrange: func(h *harness) { h.capability.quiescentErr = errors.New("the probe could not run") },
			want:    "check:prove nothing this removal takes back is still in use::unknown",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
				t.Fatal(err)
			}
			progress := &testProgress{}
			h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
			tc.arrange(h)
			if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
				t.Fatal("the gate admitted the removal")
			}
			if len(progress.rows) == 0 || progress.rows[len(progress.rows)-1] != tc.want {
				t.Fatalf("the gate closed with %q, want %q", progress.rows, tc.want)
			}
		})
	}
}

// A removal takes dependents before dependencies, so a gate that only checked
// each effect as it ran would delete the quiescent leaves and then stop at the
// running machine, leaving a context that can only continue a destroy it
// should never have started. Nothing is registered until every owned asset is
// proved idle.
func TestFreshDestroyRefusesLiveStateBeforeRegistering(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	registered := h.workspace.area.clone()
	h.capability.quiescence = map[string]Quiescence{
		"machine-rhel-01": {State: Live, Reason: "its domain is running", Stop: "bootwright machine stop --name rhel-01"},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "destroy.in-use" {
		t.Fatalf("destroy over a running machine = %q (%v)", code, err)
	}
	reported := diagnostics.Of(err)[0]
	if !strings.Contains(reported.Message, "its domain is running") {
		t.Fatalf("the refusal did not say what is in use: %q", reported.Message)
	}
	if !strings.Contains(reported.Remediation, "bootwright machine stop --name rhel-01") {
		t.Fatalf("the refusal did not name the command that stops it: %q", reported.Remediation)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("a refused removal destroyed %v", h.capability.destroys)
	}
	if !maps.EqualFunc(h.workspace.area.files, registered.files, slices.Equal) {
		t.Fatal("a refused removal changed durable operation state")
	}
	// A removal inherits its apply's binding rather than acquiring one, so a
	// refusal must leave it alone: releasing it would leave a context whose
	// effects no later removal could present the material for.
	if len(h.binder.released) != 0 {
		t.Fatalf("a refused removal released %v", h.binder.released)
	}
}

// Every block is probed, so an operator is told everything to stop rather than
// discovering the next obstacle each time they repeat the command.
func TestFreshDestroyProbesEveryBlockAndNamesEachLiveOne(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.quiescence = map[string]Quiescence{
		"artifact-server-lab": {State: Live, Reason: "a fetch is in flight"},
		"machine-rhel-01":     {State: Live, Reason: "its domain is running", Stop: "bootwright machine stop --name rhel-01"},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	message := diagnostics.Of(err)[0].Message
	for _, named := range []string{"a fetch is in flight", "its domain is running"} {
		if !strings.Contains(message, named) {
			t.Fatalf("the refusal omitted %q: %q", named, message)
		}
	}
	if len(h.capability.probes) != 2 {
		t.Fatalf("probed %v, want every block", h.capability.probes)
	}
}

// The probes are independent reads, so two slow ones run at once: each waits
// for the other to start, which a probe-at-a-time gate never lets happen.
func TestFreshDestroyProbesIndependentBlocksAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 2 })
	var arrived sync.WaitGroup
	arrived.Add(2)
	both := make(chan struct{})
	go func() {
		arrived.Wait()
		close(both)
	}()
	var calls atomic.Int64
	h.capability.probeHold = func(string) {
		if calls.Add(1) > 2 {
			return
		}
		arrived.Done()
		select {
		case <-both:
		case <-time.After(5 * time.Second):
			t.Error("a probe waited alone: the quiescence probes ran one at a time")
		}
	}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.probes) != 2 {
		t.Fatalf("probed %v, want both blocks", h.capability.probes)
	}
}

type checkEvents struct {
	mutex  sync.Mutex
	events []ProgressEvent
}

func (c *checkEvents) ReportProgress(_ context.Context, event ProgressEvent) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if event.Phase == CheckPhase && event.Block == quiescenceCheck {
		c.events = append(c.events, event)
	}
}

func (c *checkEvents) ReportLogLocation(context.Context, LogLocation) {}

// The gate's row advances as each probe settles, whichever finishes first, so
// probes running at once still count up to every block before it closes.
func TestTheQuiescenceGateCountsEachProbeAsItSettles(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01", "machine-rhel-02")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 3 })
	recorded := &checkEvents{}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = recorded })
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	events := recorded.events
	if len(events) != 4 || events[3].Status != "ok" {
		t.Fatalf("the gate reported %+v", events)
	}
	groups := []string{}
	for index, event := range events[:3] {
		if event.Status != "running" || event.Completed != index+1 || event.Declared != 3 || event.Detail != "ArtifactServer/"+event.Group {
			t.Fatalf("row %d = %+v, want running with %d of 3 settled", index, event, index+1)
		}
		groups = append(groups, event.Group)
	}
	slices.Sort(groups)
	if !slices.Equal(groups, []string{"artifact-server-lab", "machine-rhel-01", "machine-rhel-02"}) {
		t.Fatalf("settled groups %v", groups)
	}
}

// An environment that cannot prove it is idle is never assumed to be.
func TestUnprovedActivityCountsAsLive(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.quiescence = map[string]Quiescence{
		"artifact-server-lab": {State: Unproved, Reason: "its state could not be read"},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "destroy.in-use" {
		t.Fatalf("destroy over an unprovable target = %q", code)
	}
}

// A removal that supersedes a failed one is a fresh removal, so it is gated
// exactly like any other: repairing an adapter never buys a way past the gate.
func TestASupersedingRemovalIsGatedToo(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "machine-rhel-01")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("the seeded apply failure did not fire")
	}
	h.capability.quiescence = map[string]Quiescence{
		"machine-rhel-01": {State: Live, Reason: "its domain is running"},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "destroy.in-use" {
		t.Fatalf("a superseding removal over a running machine = %q", code)
	}
}

// A continuation is not gated before registration: its operation already
// exists, its effects were authorized when it registered, and each one
// revalidates in the adapter that performs it.
func TestContinuedDestroyIsNotGatedBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("the seeded unproved removal did not fire")
	}
	probes := len(h.capability.probes)
	h.capability.quiescence = map[string]Quiescence{
		"artifact-server-lab": {State: Live, Reason: "a fetch is in flight"},
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("a continued removal was gated: %v", err)
	}
	if len(h.capability.probes) != probes {
		t.Fatalf("a continued removal probed %v", h.capability.probes[probes:])
	}
}

func TestContinuationRefusesDriftedInputExecutableOrHost(t *testing.T) {
	t.Parallel()
	for name, corrupt := range map[string]func(*harness){
		"changed automation and block": func(h *harness) {
			h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
			h.capability.definitions[0].ContentDigest = strings.Repeat("8", 64)
		},
		"changed input": func(h *harness) {
			h.update("rev-edited", desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
				desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment # edited\n")),
			}})
		},
		"unbound host": func(h *harness) {
			h.workspace.controller.State.Bindings = nil
		},
		"incomplete setup": func(h *harness) {
			h.workspace.controller.Prepared = false
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
				t.Fatal("the first attempt should have failed")
			}
			before := len(h.capability.applies)
			corrupt(h)
			_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if err == nil {
				t.Fatal("a drifted continuation ran")
			}
			if len(h.capability.applies) != before {
				t.Fatal("a drifted continuation performed an effect")
			}
		})
	}
}

func TestMissingImplementationRefusesTheBlock(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{missing: true} })
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil {
		t.Fatal("a missing capability still ran")
	}
}

// The cause a failed attempt reported outlives the invocation: its record,
// its log and status all say why the block failed.
func TestAFailedAttemptsCauseIsKeptAndShown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.errorFor = map[string]error{"artifact-server-lab": diagnostics.NewFailureWithRemediation("lifecycle.state", "the adapter operation did not complete", "", "read its output")}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if reported := diagnostics.Of(err); len(reported) == 0 || reported[0].Object == nil || reported[0].Object.Name != h.capability.definitions[0].Object {
		t.Fatalf("the failed block's cause names no block object: %+v", reported)
	}
	operation, states := durableOperation(t, h)
	if states["artifact-server-lab"] != reconciliation.BlockFailed {
		t.Fatalf("block states = %v", states)
	}
	record, err := lineageReader(h).Attempt(context.Background(), operation.ID, "artifact-server-lab", 1)
	want := operationstore.ObservationFailure{Code: "lifecycle.state", Message: "the adapter operation did not complete", Remediation: "read its output"}
	if err != nil || record.Failure == nil || *record.Failure != want {
		t.Fatalf("the attempt record kept %+v (%v)", record.Failure, err)
	}
	events := string(h.workspace.logArea.files[path.Join(operation.ID, "blocks", "artifact-server-lab", "attempt-000001.jsonl")])
	cause := strings.Index(events, `"event":"cause"`)
	if cause < 0 || !strings.Contains(events, "lifecycle.state: the adapter operation did not complete") || cause > strings.Index(events, `"event":"outcome"`) {
		t.Fatalf("the attempt log does not record its cause before its outcome:\n%s", events)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range status.Lifecycle.Blocks {
		if block.ID == "artifact-server-lab" {
			if block.Failure == nil || block.Failure.Code != "lifecycle.state" || block.Failure.Remedy != "read its output" {
				t.Fatalf("status shows the failed block's cause as %+v", block.Failure)
			}
			return
		}
	}
	t.Fatal("status lists no failed block")
}

// A block an apply left pending names the unfinished blocks it waits for, and
// a removal's names the dependents it removes first.
func TestAPendingBlockNamesWhatItWaitsFor(t *testing.T) {
	t.Parallel()
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{
		stagedDefinition("provider", reconciliation.StageSubstrates),
		stagedDefinition("node", reconciliation.StageMachines, "provider"),
		stagedDefinition("cluster", reconciliation.StageClusters, "node"),
	})
	if err != nil {
		t.Fatal(err)
	}
	apply := blockResults(plan, map[string]reconciliation.BlockState{"provider": reconciliation.BlockFailed})
	waitsFor(apply, plan)
	if !slices.Equal(apply[1].WaitsFor, []string{"provider"}) || !slices.Equal(apply[2].WaitsFor, []string{"node"}) || apply[0].WaitsFor != nil {
		t.Fatalf("apply blocks = %+v", apply)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	remove := blockResults(inverse, map[string]reconciliation.BlockState{"cluster": reconciliation.BlockFailed})
	waitsFor(remove, inverse)
	if remove[0].ID != "cluster" || remove[0].WaitsFor != nil ||
		remove[1].ID != "node" || !slices.Equal(remove[1].WaitsFor, []string{"cluster"}) ||
		remove[2].ID != "provider" || !slices.Equal(remove[2].WaitsFor, []string{"node"}) {
		t.Fatalf("removal blocks = %+v", remove)
	}
}

// A block whose record write meets a full disk names the fault by its errno,
// never by the error's text, which may hold a private path.
func TestABlockStoppedByAFullDiskNamesTheFault(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.workspace.area.landing = func(operation, target string, _ map[string][]byte) error {
		if operation == "replace" && strings.HasSuffix(target, "/blocks/artifact-server-lab/attempt-000001.json") {
			return &os.PathError{Op: "write", Path: "/var/lib/private-path", Err: syscall.ENOSPC}
		}
		return nil
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "engine.records-full" || !strings.Contains(reported[0].Message, "had no room (no space left on device)") ||
		strings.Contains(reported[0].Message, "private-path") || !strings.Contains(reported[0].Remediation, "free space") {
		t.Fatalf("a full disk reported %+v", reported)
	}
}

// A capability's own errno is the capability's: only a write to the record or
// log stores blames them, so a full disk the capability met is an escaped
// failure, never the stores' fault.
func TestACapabilityFullDiskIsNotBlamedOnTheRecordStores(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.errorFor = map[string]error{"artifact-server-lab": &os.PathError{Op: "write", Path: "/var/lib/private-path", Err: syscall.ENOSPC}}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != engineEscaped.Code || strings.Contains(reported[0].Message, "no room") || strings.Contains(reported[0].Message, "private-path") {
		t.Fatalf("a capability's full disk reported %+v", reported)
	}
}

// A required-log failure is a durable fault of the operation, not of the
// invocation that met it: a later invocation starts nothing until it has
// proved the boundary writable again, and only that proof clears the fault.
func TestRequiredLogFaultStopsTheOperation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	operationLog := "append " + path.Join("op-"+strings.Repeat("01", 16), "operation.jsonl")
	h.workspace.logArea.fail[operationLog] = errors.New("no space")
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" {
		t.Fatalf("log fault = %q (%v)", code, err)
	}
	if remedy := diagnostics.Of(err)[0].Remediation; remedy != "make /var/log/bootwright/contexts/lab writable before repeating the operation" {
		t.Fatalf("the log fault names the remedy %q, want the context's log directory", remedy)
	}
	if len(h.capability.applies) != 0 {
		t.Fatal("an effect ran after the logging boundary failed")
	}
	if record, _ := durableOperation(t, h); !record.LogFault {
		t.Fatal("the log fault was not recorded on the operation")
	}
	_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" {
		t.Fatalf("an unrestored boundary = %q (%v)", code, err)
	}
	if record, _ := durableOperation(t, h); len(h.capability.applies) != 0 || !record.LogFault {
		t.Fatalf("an unrestored boundary admitted work: applies=%v fault=%t", h.capability.applies, record.LogFault)
	}
	delete(h.workspace.logArea.fail, operationLog)
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("a restored boundary = %+v (%v)", result, err)
	}
	if record, _ := durableOperation(t, h); record.LogFault || len(h.capability.applies) != 1 {
		t.Fatalf("restoration left fault=%t after applies=%v", record.LogFault, h.capability.applies)
	}
}

// The log fault names the errno class of the write and, without echoing the
// error's own text, says the invocation canceled what was in flight and that
// apply and destroy stay refused until the tree is writable; the exit it names
// is admitted once the tree is.
func TestALogFaultNamesItsCauseAndTheCanceledSteps(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		cause error
		want  string
	}{
		"no room":   {&os.PathError{Op: "write", Path: "/var/log/private-path", Err: syscall.ENOSPC}, "the filesystem had no room (no space left on device)"},
		"read-only": {&os.PathError{Op: "write", Path: "/var/log/private-path", Err: syscall.EROFS}, "the filesystem is read-only"},
		"device":    {&os.PathError{Op: "write", Path: "/var/log/private-path", Err: syscall.EIO}, "the device reported an error (input/output error)"},
		"no class":  {errors.New("private-path exploded"), "the write failed for a cause of no known class"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, "artifact-server-lab")
			operationLog := "append " + path.Join("op-"+strings.Repeat("01", 16), "operation.jsonl")
			h.workspace.logArea.fail[operationLog] = test.cause
			_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			reported := diagnostics.Of(err)
			if len(reported) == 0 || reported[0].Code != "engine.log-unmaintained" || !strings.Contains(reported[0].Message, ": "+test.want+";") ||
				!strings.Contains(reported[0].Message, "canceled any step in flight and recorded it unknown") ||
				!strings.Contains(reported[0].Message, "apply and destroy are refused while /var/log/bootwright/contexts/lab is not writable") ||
				strings.Contains(reported[0].Message, "private-path") {
				t.Fatalf("the log fault reported %+v, want %q", reported, test.want)
			}
			delete(h.workspace.logArea.fail, operationLog)
			if result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the repeat after the tree was writable = %+v (%v)", result, err)
			}
		})
	}
}

// The first required-log failure latches: it requests cancellation of the work
// in flight and records the fault, and every later failure reports that fault.
func TestALogFaultLatchesCancellationAndItsRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	store := operationstore.New(h.workspace.area, h.workspace.logArea, (&testClock{moment: time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)}).Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logging := newLogBoundary(store, currentOperation(t, h), cancel)
	first := logging.fail(ctx, errors.New("no space"))
	if code := firstCode(first); code != "engine.log-unmaintained" || ctx.Err() == nil {
		t.Fatalf("fault = %q, cancellation requested %t", code, ctx.Err() != nil)
	}
	if record, _ := durableOperation(t, h); !record.LogFault {
		t.Fatal("the latched fault was not recorded")
	}
	if again := logging.fail(ctx, errors.New("denied")); again != first || !logging.faulted() {
		t.Fatalf("a second failure = %v, want the latched %v", again, first)
	}
}

// A fault the latch could not write when it met it is still recorded as the
// operation settles, so the record never depends on that one write.
func TestALogFaultTheLatchCouldNotRecordIsRecordedAsTheOperationSettles(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	operation := "op-" + strings.Repeat("01", 16)
	record := "replace " + path.Join(operation, "status.json")
	h.capability.hold = func(block string) {
		failDuring(h, path.Join(operation, "blocks", block, "attempt-000001.jsonl"))(block)
		h.workspace.area.mutex.Lock()
		defer h.workspace.area.mutex.Unlock()
		h.workspace.area.fail[record] = errors.New("no space")
	}
	// The block's settled row comes after the latch tried and before the
	// operation settles.
	h.reconfigure(func(c *TestConfig) {
		c.Options.Progress = progressFunc(func(_ context.Context, event ProgressEvent) {
			if event.Block != "" && event.Group == "" && event.Status != "running" {
				h.workspace.area.mutex.Lock()
				defer h.workspace.area.mutex.Unlock()
				delete(h.workspace.area.fail, record)
			}
		})
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); firstCode(err) != "engine.log-unmaintained" {
		t.Fatalf("apply = %v", err)
	}
	if settled, _ := durableOperation(t, h); !settled.LogFault {
		t.Fatal("the fault was lost when the latch could not record it")
	}
}

// failDuring makes one path's appends fail from the moment a capability call
// reaches it, so the log it names opened cleanly and fails part way through.
func failDuring(h *harness, target string) func(string) {
	return func(string) {
		h.workspace.logArea.mutex.Lock()
		defer h.workspace.logArea.mutex.Unlock()
		h.workspace.logArea.fail["append "+target] = errors.New("no space")
	}
}

// An attempt log that cannot be created runs no effect, and one that fails
// after its effect ran admits nothing further, even beside a block that
// completed. A typed failure it could not log proves less than completion, so
// it is recorded unknown for an observation to resolve.
func TestAFailedAttemptLogStopsTheInvocationAndLeavesTheAttemptUnknown(t *testing.T) {
	t.Parallel()
	attemptLog := path.Join("op-"+strings.Repeat("01", 16), "blocks", "alpha", "attempt-000001.jsonl")
	for name, tc := range map[string]struct {
		arrange   func(*harness)
		reported  reconciliation.Outcome
		applies   []string
		operation reconciliation.OperationState
		alpha     reconciliation.BlockState
		recorded  reconciliation.Outcome
	}{
		"never created": {
			func(h *harness) { h.workspace.logArea.fail["append "+attemptLog] = errors.New("no space") },
			reconciliation.OutcomeFailed, nil, reconciliation.OperationUnknown, reconciliation.BlockUnknown, reconciliation.OutcomeUnknown,
		},
		"failed after a typed failure": {
			func(h *harness) { h.capability.hold = failDuring(h, attemptLog) },
			reconciliation.OutcomeFailed, []string{"alpha"}, reconciliation.OperationUnknown, reconciliation.BlockUnknown, reconciliation.OutcomeUnknown,
		},
		"failed after a completed effect": {
			func(h *harness) { h.capability.hold = failDuring(h, attemptLog) },
			reconciliation.OutcomeChanged, []string{"alpha"}, reconciliation.OperationRunning, reconciliation.BlockDone, reconciliation.OutcomeChanged,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")})
			h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: tc.reported}}
			tc.arrange(h)
			result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			if code := firstCode(err); code != "engine.log-unmaintained" || result == nil || result.Receipt.State != string(tc.operation) {
				t.Fatalf("apply = %+v (%q, %v)", result, code, err)
			}
			if !slices.Equal(h.capability.applies, tc.applies) {
				t.Fatalf("applies = %v, want %v", h.capability.applies, tc.applies)
			}
			record, states := durableOperation(t, h)
			if !record.LogFault || states["alpha"] != tc.alpha || states["bravo"] != reconciliation.BlockPending {
				t.Fatalf("durable operation = fault %t with %v", record.LogFault, states)
			}
			attempt := string(h.workspace.area.files[path.Join(record.ID, "blocks", "alpha", "attempt-000001.json")])
			if !strings.Contains(attempt, `"outcome":"`+string(tc.recorded)+`"`) {
				t.Fatalf("attempt record = %s", attempt)
			}
		})
	}
}

// A resolution first restores the operation's logging boundary and then
// creates its own log. Either failing observes nothing and leaves the block and
// the operation as they were; the resolution identity it allocated is never
// reused.
func TestAResolutionWithoutItsLogsObservesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	operation := currentOperation(t, h)
	blocks := path.Join(operation, "blocks", "artifact-server-lab")
	for _, broken := range []string{
		path.Join(operation, "operation.jsonl"),
		path.Join(operation, "blocks", "artifact-server-lab", "attempt-000001-resolution-000001.jsonl"),
	} {
		h.workspace.logArea.fail["append "+broken] = errors.New("no space")
		_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
		if code := firstCode(err); code != "engine.log-unmaintained" {
			t.Fatalf("%s: apply = %q (%v)", broken, code, err)
		}
		delete(h.workspace.logArea.fail, "append "+broken)
		record, states := durableOperation(t, h)
		if len(h.capability.observes) != 0 || !record.LogFault ||
			record.State != reconciliation.OperationUnknown || states["artifact-server-lab"] != reconciliation.BlockUnknown {
			t.Fatalf("%s: observes=%v fault=%t state=%s blocks=%v", broken, h.capability.observes, record.LogFault, record.State, states)
		}
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("a restored resolution = %v", err)
	}
	if _, found := h.workspace.area.files[path.Join(blocks, "attempt-000001-resolution-000002.json")]; !found {
		t.Fatal("the resolution reused the identity a failed one allocated")
	}
	if record, _ := durableOperation(t, h); record.LogFault || record.State != reconciliation.OperationDone {
		t.Fatalf("restored operation = %s, fault %t", record.State, record.LogFault)
	}
}

// A removal's resolution that proves its block still records the transition
// when its log fails, but the fault refuses the removal before it registers,
// and a later removal restores the boundary before it proceeds.
func TestALogFaultDuringARemovalsResolutionRefusesTheRemoval(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	applied := currentOperation(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	h.capability.observeHold = failDuring(h, path.Join(applied, "blocks", "artifact-server-lab", "attempt-000001-resolution-000001.jsonl"))
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" {
		t.Fatalf("destroy = %q (%v)", code, err)
	}
	record, states := durableOperation(t, h)
	if record.ID != applied || !record.LogFault || states["artifact-server-lab"] != reconciliation.BlockDone || len(h.capability.destroys) != 0 {
		t.Fatalf("after the fault: current %s fault %t blocks %v destroys %v", record.ID, record.LogFault, states, h.capability.destroys)
	}
	h.capability.observeHold = nil
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("a restored removal = %v", err)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroys = %v", h.capability.destroys)
	}
	store := operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Unix(0, 0) })
	if restored, err := store.ReadOperation(context.Background(), applied); err != nil || restored.LogFault {
		t.Fatalf("the replaced operation = %+v (%v)", restored, err)
	}
}

// A completed removal whose last log write failed holds the fault too: it
// still releases what it no longer needs, and the next apply restores its
// boundary before it registers anything.
func TestAFreshApplyRestoresTheBoundaryACompletedRemovalFaulted(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	removal := "op-" + strings.Repeat("02", 16)
	h.capability.destroyHold = failDuring(h, path.Join(removal, "blocks", "artifact-server-lab", "attempt-000001.jsonl"))
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("destroy = %+v (%q, %v)", result, code, err)
	}
	if record, _ := durableOperation(t, h); record.ID != removal || !record.LogFault {
		t.Fatalf("completed removal = %s, fault %t", record.ID, record.LogFault)
	}
	if !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("released bindings = %v", h.binder.released)
	}
	operationLog := "append " + path.Join(removal, "operation.jsonl")
	h.workspace.logArea.fail[operationLog] = errors.New("no space")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); firstCode(err) != "engine.log-unmaintained" {
		t.Fatalf("apply over an unrestored removal = %v", err)
	}
	if currentOperation(t, h) != removal || len(h.capability.applies) != 1 {
		t.Fatalf("an unrestored boundary registered %s after applies %v", currentOperation(t, h), h.capability.applies)
	}
	delete(h.workspace.logArea.fail, operationLog)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("apply over a restored removal = %v", err)
	}
	store := operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Unix(0, 0) })
	if restored, err := store.ReadOperation(context.Background(), removal); err != nil || restored.LogFault {
		t.Fatalf("restored removal = %+v (%v)", restored, err)
	}
}

// A removal restores the boundary of the operation it replaces before it
// proves, probes or registers anything, so a restoration that fails starts
// nothing and leaves the fault where it was, even when every effect of that
// operation is already proved.
func TestARemovalOverAnUnrestoredBoundaryStartsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	applied := currentOperation(t, h)
	store := operationstore.New(h.workspace.area, h.workspace.logArea, (&testClock{moment: time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)}).Now)
	if err := markLogFault(context.Background(), store, applied); err != nil {
		t.Fatal(err)
	}
	operationLog := "append " + path.Join(applied, "operation.jsonl")
	h.workspace.logArea.fail[operationLog] = errors.New("no space")
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" {
		t.Fatalf("destroy = %q (%v)", code, err)
	}
	record, _ := durableOperation(t, h)
	if record.ID != applied || !record.LogFault || len(h.capability.probes) != 0 || len(h.capability.destroys) != 0 {
		t.Fatalf("an unrestored boundary admitted work: current %s fault %t probes %v destroys %v",
			record.ID, record.LogFault, h.capability.probes, h.capability.destroys)
	}
	delete(h.workspace.logArea.fail, operationLog)
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("a restored removal = %v", err)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroys = %v", h.capability.destroys)
	}
}

// Restoration clears the fault only by a durable write, so a clear that fails
// starts nothing, even for an operation that is already running and so needs
// no other write before its next block.
func TestARestorationWhoseClearFailsStartsNothing(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")})
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeChanged}}
	operation := "op-" + strings.Repeat("01", 16)
	attemptLog := path.Join(operation, "blocks", "alpha", "attempt-000001.jsonl")
	h.capability.hold = failDuring(h, attemptLog)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); firstCode(err) != "engine.log-unmaintained" {
		t.Fatalf("apply = %v", err)
	}
	if record, _ := durableOperation(t, h); record.State != reconciliation.OperationRunning || !record.LogFault {
		t.Fatalf("faulted operation = %s, fault %t", record.State, record.LogFault)
	}
	h.capability.hold = nil
	delete(h.workspace.logArea.fail, "append "+attemptLog)
	h.workspace.area.fail["replace "+path.Join(operation, "status.json")] = errors.New("no space")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a restoration that could not clear the fault reported success")
	}
	if record, _ := durableOperation(t, h); !record.LogFault || !slices.Equal(h.capability.applies, []string{"alpha"}) {
		t.Fatalf("an uncleared fault admitted work: fault %t, applies %v", record.LogFault, h.capability.applies)
	}
}

// loggingCapability records through the attempt's own log before it applies,
// exactly as the adapter records each group it settles.
type loggingCapability struct {
	*testCapability
	log func(context.Context, Execution)
}

func (c *loggingCapability) Apply(ctx context.Context, execution Execution) (Result, error) {
	c.log(ctx, execution)
	return c.testCapability.Apply(ctx, execution)
}

// A record the adapter logs through its execution is a required-log write like
// any other: one the attempt log cannot keep latches the fault and cancels the
// run that made it, rather than letting it go on changing the host unlogged.
func TestALogRecordTheAttemptLogCannotKeepCancelsTheRun(t *testing.T) {
	t.Parallel()
	const block = "artifact-server-lab"
	h := newHarness(t, block)
	canceled := false
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &loggingCapability{testCapability: h.capability, log: func(ctx context.Context, execution Execution) {
			err := execution.Log(ctx, operationstore.LogRecord{Event: "group", Group: "pull-image", Detail: "ok"})
			canceled = err != nil && ctx.Err() != nil
		}}}
	})
	attemptLog := path.Join("op-"+strings.Repeat("01", 16), "blocks", block, "attempt-000001.jsonl")
	// The block's running row follows the attempt log's opening record.
	h.reconfigure(func(c *TestConfig) {
		c.Options.Progress = progressFunc(func(_ context.Context, event ProgressEvent) {
			if event.Block == block && event.Group == "" && event.Status == "running" {
				failDuring(h, attemptLog)(block)
			}
		})
	})
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" || !canceled {
		t.Fatalf("apply = %q (%v), run canceled %t", code, err, canceled)
	}
	if record, _ := durableOperation(t, h); !record.LogFault {
		t.Fatal("the log fault was not recorded on the operation")
	}
}

// A log that outgrew its bound is finalized with an explicit truncation marker,
// so a reader never mistakes it for a complete one, and a marker that cannot be
// written is a log fault like any other write.
func TestALogThatCannotBeFinalizedIsALogFault(t *testing.T) {
	t.Parallel()
	const block = "artifact-server-lab"
	h := newHarness(t, block)
	detail := strings.Repeat("x", 512)
	h.reconfigure(func(c *TestConfig) {
		c.Capabilities = testResolver{capability: &loggingCapability{testCapability: h.capability, log: func(ctx context.Context, execution Execution) {
			// Every record exceeds a kilobyte, so this many outgrow the bound.
			for range operationstore.MaxLogBytes/1024 + 1 {
				_ = execution.Log(ctx, operationstore.LogRecord{Event: "group", Group: detail, Detail: detail})
			}
		}}}
	})
	attemptLog := path.Join("op-"+strings.Repeat("01", 16), "blocks", block, "attempt-000001.jsonl")
	// The block's settled row follows its outcome record and precedes the
	// finalize, so only the truncation marker meets the failure.
	h.reconfigure(func(c *TestConfig) {
		c.Options.Progress = progressFunc(func(_ context.Context, event ProgressEvent) {
			if event.Block == block && event.Group == "" && event.Status != "running" {
				failDuring(h, attemptLog)(block)
			}
		})
	})
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "engine.log-unmaintained" {
		t.Fatalf("apply = %q (%v)", code, err)
	}
	if record, _ := durableOperation(t, h); !record.LogFault {
		t.Fatal("a log that could not be finalized recorded no fault")
	}
}

// A log is recorded rather than performed, so an interrupt reaches none of its
// writes and is never a log fault.
func TestAnInterruptIsNotALogFault(t *testing.T) {
	t.Parallel()
	store := operationstore.New(newArea(), newArea(), (&testClock{moment: time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)}).Now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	operation := "op-" + strings.Repeat("01", 16)
	logging := newLogBoundary(store, operation, nil)
	log, err := logging.open(ctx, operationstore.OperationLogPath(operation))
	if err != nil {
		t.Fatalf("an interrupted open = %v", err)
	}
	if err := logging.append(ctx, log, operationstore.LogRecord{Event: "outcome", Detail: "canceled"}); err != nil {
		t.Fatalf("an interrupted append = %v", err)
	}
	logging.close(ctx, log)
	if logging.faulted() {
		t.Fatalf("an interrupt latched %v", logging.err())
	}
}

// durableOperation reads the context's current operation record as the store
// holds it, including what no result reports, such as its log fault.
func durableOperation(t *testing.T, h *harness) (operationstore.Operation, map[string]reconciliation.BlockState) {
	t.Helper()
	ctx := context.Background()
	store := operationstore.New(h.workspace.area, h.workspace.logArea, func() time.Time { return time.Unix(0, 0) })
	index, err := store.Index(ctx)
	if err != nil || index.Current == "" {
		t.Fatalf("current operation = %q (%v)", index.Current, err)
	}
	operation, err := store.ReadOperation(ctx, index.Current)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.ReadPlan(ctx, operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	states, err := store.BlockStates(ctx, operation.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	return operation, states
}

// A resolution that cannot start performs no observation, so it proves nothing
// and moves nothing: an operation an executor died in stays running with its
// running block, whether a continuation or a removal tried and whatever step
// stopped it. Only a resolution log that cannot be created is a log fault.
func TestAResolutionThatCannotStartLeavesTheOperationUnchanged(t *testing.T) {
	t.Parallel()
	const block = "artifact-server-lab"
	repeats := map[string]func(*harness) error{
		"continuation": func(h *harness) error {
			_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
			return err
		},
		"removal": func(h *harness) error {
			_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
			return err
		},
	}
	for name, tc := range map[string]struct {
		arrange  func(t *testing.T, h *harness, operation string)
		logFault bool
	}{
		"its identity cannot be allocated": {arrange: func(_ *testing.T, h *harness, operation string) {
			h.workspace.area.fail["write "+path.Join(operation, "blocks", block, "attempt-000001-resolution-000001.json")] = errors.New("no space")
		}},
		"its log cannot be created": {arrange: func(_ *testing.T, h *harness, operation string) {
			h.workspace.logArea.fail["append "+path.Join(operation, "blocks", block, "attempt-000001-resolution-000001.jsonl")] = errors.New("no space")
		}, logFault: true},
		"its capability is missing": {arrange: func(_ *testing.T, h *harness, _ string) {
			h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{missing: true} })
		}},
		"its block records no attempt": {arrange: func(t *testing.T, h *harness, operation string) {
			target := path.Join(operation, "blocks", block, "state.json")
			h.workspace.area.mutex.Lock()
			defer h.workspace.area.mutex.Unlock()
			record := string(h.workspace.area.files[target])
			if !strings.Contains(record, `"attempts":1`) {
				t.Fatalf("block record = %s", record)
			}
			h.workspace.area.files[target] = []byte(strings.Replace(record, `"attempts":1`, `"attempts":0`, 1))
		}},
	} {
		for verb, repeat := range repeats {
			t.Run(name+"/"+verb, func(t *testing.T) {
				h := newHarness(t, block)
				h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
				if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
					t.Fatal("an unknown outcome reported success")
				}
				leaveExecutorDead(t, h, block)
				tc.arrange(t, h, currentOperation(t, h))
				err := repeat(h)
				if err == nil {
					t.Fatal("a resolution that could not start reported success")
				}
				if len(h.capability.observes) != 0 {
					t.Fatalf("observations = %v", h.capability.observes)
				}
				record, states := durableOperation(t, h)
				if record.State != reconciliation.OperationRunning || states[block] != reconciliation.BlockRunning {
					t.Fatalf("durable state = %s with %v, want it unchanged", record.State, states)
				}
				if record.LogFault != tc.logFault {
					t.Fatalf("log fault = %t, want %t", record.LogFault, tc.logFault)
				}
				if code := firstCode(err); tc.logFault && code != "engine.log-unmaintained" {
					t.Fatalf("refusal = %q (%v)", code, err)
				}
			})
		}
	}
}

// An apply that started nothing owns nothing, so removing it takes nothing
// back: the removal completes without an effect or a probe and leaves the
// context at rest, from which a fresh apply starts.
func TestADestroyOverAnApplyThatStartedNothingCompletes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	refuseStart(h, "artifact-server-lab", 1)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an apply that could not start its block reported success")
	}
	applied := currentOperation(t, h)
	if _, states := durableOperation(t, h); states["artifact-server-lab"] != reconciliation.BlockPending {
		t.Fatalf("the apply started %v", states)
	}
	allowStart(h)
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a removal of nothing refused: %+v", diagnostics.Of(err))
	}
	if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Operation == applied || len(result.Blocks) != 0 {
		t.Fatalf("receipt = %+v over %d blocks", result.Receipt, len(result.Blocks))
	}
	if len(h.capability.destroys) != 0 || len(h.capability.probes) != 0 || len(h.capability.observes) != 0 {
		t.Fatalf("a removal of nothing reached the host: destroys=%v probes=%v observes=%v",
			h.capability.destroys, h.capability.probes, h.capability.observes)
	}
	pristine, _ := reconciliation.InitialMutationRecord().Bytes()
	if !sameEvidence(h.workspace.evidence, pristine) || !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("evidence = %q, released bindings = %v", h.workspace.evidence, h.binder.released)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatalf("the context was not left at rest: %v", err)
	}
	if !slices.Equal(h.capability.applies, []string{"artifact-server-lab"}) {
		t.Fatalf("applies = %v", h.capability.applies)
	}
}

// Only an apply still running or paused may have started nothing, a completed
// apply's removal covers its whole frozen plan, and a failed removal left
// nothing to remove is finalized first. Any other operation whose
// records leave nothing to remove contradicts them, so its removal refuses
// before it registers, reaches a host, or releases the material the effects
// still on that host need.
func TestARemovalOverRecordsThatContradictThemselvesRefuses(t *testing.T) {
	t.Parallel()
	const block = "artifact-server-lab"
	for name, arrange := range map[string]func(*testing.T, *harness){
		"a failed apply that records no started block": func(t *testing.T, h *harness) {
			refuseStart(h, block, 1)
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
				t.Fatal("an apply that could not start its block reported success")
			}
			allowStart(h)
			rewriteState(t, h, path.Join(currentOperation(t, h), "status.json"), string(reconciliation.OperationFailed))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, block)
			arrange(t, h)
			current := currentOperation(t, h)
			h.capability.destroys, h.capability.probes, h.capability.observes = nil, nil, nil
			_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
			reported := diagnostics.Of(err)
			if len(reported) == 0 || !refusedAsStop(reported[0].Code, engineRecordsContradict) || !strings.Contains(reported[0].Message, "records no block") {
				t.Fatalf("destroy = %+v (%v)", reported, err)
			}
			if currentOperation(t, h) != current || len(h.binder.released) != 0 {
				t.Fatalf("the refusal registered %s or released %v", currentOperation(t, h), h.binder.released)
			}
			if len(h.capability.destroys) != 0 || len(h.capability.probes) != 0 || len(h.capability.observes) != 0 {
				t.Fatalf("the refusal reached the host: destroys=%v probes=%v observes=%v",
					h.capability.destroys, h.capability.probes, h.capability.observes)
			}
		})
	}
}

func TestPlanPreviewsWithoutWritingAnything(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	result, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if err != nil || result.Receipt.State != "preview" || result.Receipt.Next != "apply" || result.Receipt.Operation != "none" {
		t.Fatalf("plan = %+v (%v)", result, err)
	}
	if len(result.Steps) != 1 || result.Steps[0].ID != "artifact-server-lab" {
		t.Fatalf("steps = %+v", result.Steps)
	}
	if len(h.workspace.area.files) != 0 || h.workspace.mutations != 0 {
		t.Fatal("plan wrote durable state")
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	records, evidence, mutations := h.workspace.area.clone(), slices.Clone(h.workspace.evidence), h.workspace.mutations
	repeated, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if err != nil || !repeated.Settled || repeated.Verb != "apply" || len(repeated.Steps) != 0 || repeated.Receipt.Next != "none" {
		t.Fatalf("apply preview after completed apply = %+v (%v)", repeated, err)
	}
	after, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: "lab"})
	if err != nil || after.Receipt.Next != "destroy" || after.Verb != "destroy" {
		t.Fatalf("destroy preview after apply = %+v (%v)", after, err)
	}
	if !sameFiles(h.workspace.area, records) || !bytes.Equal(h.workspace.evidence, evidence) || h.workspace.mutations != mutations {
		t.Fatal("preview wrote state or took the exclusive lock")
	}
}

func TestStatusReportsDurableStateWithoutProbing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	before, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || before.Lifecycle != nil {
		t.Fatalf("status before apply = %+v (%v)", before, err)
	}
	if before.Context != (ContextIdentity{Name: testContextName, Revision: testRevision, Mode: "ready"}) {
		t.Fatalf("status context = %+v, want the view's identity", before.Context)
	}
	if len(before.SetupChecks) != 2 || before.SetupChecks[0].Status != "ready" {
		t.Fatalf("setup checks = %+v", before.SetupChecks)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	after, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || after.Lifecycle == nil || after.Lifecycle.State != "done" || after.Lifecycle.Next != "none" {
		t.Fatalf("status after apply = %+v (%v)", after, err)
	}
	// A finished context is offered no command, because every one it could be
	// offered would undo what it just proved.
	if len(after.NextSteps) != 0 {
		t.Fatalf("a completed apply still offers steps = %v", after.NextSteps)
	}
	if len(after.Lifecycle.Blocks) != 1 || after.Lifecycle.Blocks[0].State != "done" {
		t.Fatalf("status blocks = %+v", after.Lifecycle.Blocks)
	}
}

// A structured result names each log relative to the log root, so the
// operation log area's own place under it leads every path, in the apply's
// result and in status alike.
func TestAnOperationNamesItsLogsRelativeToTheLogRoot(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	operations := "contexts/" + testContextName + "/operations/" + result.Receipt.Operation + "/"
	if len(result.Logs) < 2 || result.Logs[0] != operations+"operation.jsonl" {
		t.Fatalf("the apply named its logs %v", result.Logs)
	}
	for _, named := range result.Logs {
		if !strings.HasPrefix(named, operations) {
			t.Fatalf("the apply named %q outside its operation's logs under the log root", named)
		}
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil || !slices.Equal(status.Lifecycle.Logs, result.Logs) {
		t.Fatalf("status named %+v, not the apply's %v (%v)", status.Lifecycle, result.Logs, err)
	}
}

// Status reports each setup check in the controller's readiness vocabulary:
// what stored evidence proves is ready, and anything it does not prove, a
// missing record or an interrupted setup alike, is not-ready. A binding the
// first apply publishes is pending while the context holds no operation, and
// not-ready once one exists without it.
func TestStatusSetupChecksUseTheReadinessVocabulary(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		applied         bool
		prepare         func(*prerequisites.StorageView)
		binding, bundle string
	}{
		"a bound context with a complete receipt": {prepare: func(*prerequisites.StorageView) {}, binding: "ready", bundle: "ready"},
		"an unbound context that holds no operation": {
			prepare: func(view *prerequisites.StorageView) { view.State.Bindings = nil },
			binding: "pending", bundle: "ready",
		},
		"an unbound context holding an operation": {
			applied: true,
			prepare: func(view *prerequisites.StorageView) { view.State.Bindings = nil },
			binding: "not-ready", bundle: "ready",
		},
		"no controller record, so no bundle and no binding yet": {
			prepare: func(view *prerequisites.StorageView) { view.Exists, view.Initialized = false, false },
			binding: "pending", bundle: "not-ready",
		},
		"an interrupted setup": {
			prepare: func(view *prerequisites.StorageView) { view.Prepared = false },
			binding: "ready", bundle: "not-ready",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			if test.applied {
				completeApply(t, h)
			}
			test.prepare(&h.workspace.controller)
			status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
			if err != nil {
				t.Fatal(err)
			}
			want := []SetupCheck{{ID: "controller-binding", Status: test.binding}, {ID: "execution-bundle", Status: test.bundle}}
			if !slices.Equal(status.SetupChecks, want) {
				t.Fatalf("setup checks = %+v, want %+v", status.SetupChecks, want)
			}
		})
	}
}

// A block retried by another invocation that failed again reads the state it
// found, so status reports the attempts its record counts.
func TestStatusReportsEachBlocksAttempts(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeFailed}}
	for attempt := range 2 {
		if result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil || result.Receipt.State != "failed" {
			t.Fatalf("apply %d = %+v (%v)", attempt+1, result, err)
		}
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil {
		t.Fatalf("status = %+v (%v)", status, err)
	}
	blocks := status.Lifecycle.Blocks
	if len(blocks) != 1 || blocks[0].State != "failed" || blocks[0].Attempts != 2 {
		t.Fatalf("status blocks = %+v, want one failed block attempted twice", blocks)
	}
}

func TestEmptyCurrentSelectionRefuses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.reconfigure(func(c *TestConfig) { c.Options.Selection = func(context.Context) (string, error) { return "", nil } })
	if _, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply}); firstCode(err) != "context.state" {
		t.Fatalf("empty selection = %v", err)
	}
}

func TestCancellationBeforeAnyEffectRegistersNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil {
		t.Fatalf("a canceled apply reported success: %+v", result)
	}
	if len(h.capability.applies) != 0 || len(h.workspace.area.files) != 0 {
		t.Fatalf("a canceled apply reached a host: applies=%v files=%d", h.capability.applies, len(h.workspace.area.files))
	}
}

// An interrupt arrives while a block is in flight, which is the only moment it
// can strand an effect. The records that say so are written under a boundary
// the interrupt does not reach, because a durable `running` block stays
// unproved until a later observation resolves it.
func TestAnInterruptedBlockIsRecordedUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	ctx, cancel := context.WithCancel(context.Background())
	h.capability.hold = func(string) { cancel() }
	h.capability.errorFor = map[string]error{"artifact-server-lab": context.Canceled}
	result, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil {
		t.Fatalf("an interrupted apply reported success: %+v", result)
	}
	if result == nil || result.Receipt.State != "unknown" || result.Receipt.Next != "resolve" {
		t.Fatalf("receipt = %+v", result)
	}
	// The interrupt reaches no log write, so it is never a log fault.
	if record, _ := durableOperation(t, h); record.LogFault || firstCode(err) == "engine.log-unmaintained" {
		t.Fatalf("an interrupt read as a log fault: fault %t (%v)", record.LogFault, err)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	if status.Lifecycle == nil || status.Lifecycle.State != "unknown" || status.Lifecycle.Next != "resolve" {
		t.Fatalf("durable operation = %+v", status.Lifecycle)
	}
	if len(status.Lifecycle.Blocks) != 1 || status.Lifecycle.Blocks[0].State != "unknown" {
		t.Fatalf("durable block = %+v", status.Lifecycle.Blocks)
	}
	unknown, err := reconciliation.EvidenceFor(reconciliation.Apply, reconciliation.OperationUnknown, false)
	if err != nil {
		t.Fatal(err)
	}
	expected := recordOf(t, unknown)
	if !sameEvidence(h.workspace.evidence, expected) {
		t.Fatalf("evidence = %q, want %q", h.workspace.evidence, expected)
	}
	h.capability.hold, h.capability.errorFor = nil, nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	resolved, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || resolved.Receipt.State != "done" || resolved.Receipt.Operation != result.Receipt.Operation {
		t.Fatalf("resolution = %+v (%v)", resolved, err)
	}
	if !slices.Equal(h.capability.observes, []string{"artifact-server-lab"}) {
		t.Fatalf("observations = %v", h.capability.observes)
	}
}

// Two blocks in flight both lose their outcome to one interrupt, so both are
// recorded rather than only the one whose goroutine noticed first.
func TestEveryInterruptedBlockIsRecordedUnknown(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")})
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 2 })
	ctx, cancel := context.WithCancel(context.Background())
	var started sync.WaitGroup
	started.Add(2)
	h.capability.hold = func(string) {
		started.Done()
		started.Wait()
		cancel()
	}
	h.capability.errorFor = map[string]error{"alpha": context.Canceled, "bravo": context.Canceled}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted apply reported success")
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	if status.Lifecycle == nil || status.Lifecycle.State != "unknown" {
		t.Fatalf("durable operation = %+v", status.Lifecycle)
	}
	for _, block := range status.Lifecycle.Blocks {
		if block.State != "unknown" {
			t.Fatalf("durable blocks = %+v", status.Lifecycle.Blocks)
		}
	}
}

// An observation interrupted part way leaves the block unknown, which is what
// it already was; what must not survive is a resolution record still claiming
// to be running, because the next resolution is allocated against it.
func TestAnInterruptedResolutionIsRecordedUnknown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.capability.observeHold = func(string) { cancel() }
	h.capability.observeErr = context.Canceled
	_, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil {
		t.Fatal("an interrupted resolution reported success")
	}
	if record, _ := durableOperation(t, h); record.LogFault || firstCode(err) == "engine.log-unmaintained" {
		t.Fatalf("an interrupt read as a log fault: fault %t (%v)", record.LogFault, err)
	}
	record := string(h.workspace.area.files[resolutionRecord(h, "artifact-server-lab")])
	if !strings.Contains(record, `"phase":"observed"`) || !strings.Contains(record, `"effect":"unknown"`) {
		t.Fatalf("resolution record = %q", record)
	}
}

// resolutionRecord names the durable resolution record of a block's attempt,
// which is where an interrupted observation is recorded. The attempt's log
// sits under the same block name, so the record is identified by its own
// subtree and extension rather than by the first match.
func resolutionRecord(h *harness, block string) string {
	var found []string
	for name := range h.workspace.area.files {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		if strings.Contains(name, "/blocks/"+block+"/attempt-") && strings.Contains(name, "-resolution-") {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

func TestBlocksExecuteInFrozenOrderAndSkipDoneWork(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	h.capability.outcomes = []Result{
		{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)},
		{Outcome: reconciliation.OutcomeFailed},
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("the second block should have failed")
	}
	if !slices.Equal(h.capability.applies, []string{"alpha", "bravo"}) {
		t.Fatalf("execution order = %v", h.capability.applies)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.capability.applies, []string{"alpha", "bravo", "bravo"}) {
		t.Fatalf("continuation re-ran a completed block: %v", h.capability.applies)
	}
}

func TestOperationRecordsSurviveAnInterruptedRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.workspace.area.fail["replace index.json"] = errors.New("interrupted")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted registration reported success")
	}
	if len(h.capability.applies) != 0 {
		t.Fatal("an effect ran before registration committed")
	}
	delete(h.workspace.area.fail, "replace index.json")
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || result.Receipt.State != "done" {
		t.Fatalf("recovery = %+v (%v)", result, err)
	}
}

func borrowedOptions() machine.SSHOptions { return machine.SSHOptions{User: "operator"} }

func firstCode(err error) string {
	reported := diagnostics.Of(err)
	if len(reported) == 0 {
		return ""
	}
	return reported[0].Code
}

func stagedDefinition(id string, stage reconciliation.Stage, dependencies ...string) reconciliation.BlockDefinition {
	block := definition(id)
	block.Stage = stage
	slices.Sort(dependencies)
	block.Dependencies = dependencies
	return block
}

// nestedDefinitions are the shape that makes stages a graph rather than
// strata: the KubeVirt substrate of a hub cluster cannot exist before the
// hosting cluster's virtualization add-on has been installed.
func nestedDefinitions() []reconciliation.BlockDefinition {
	return []reconciliation.BlockDefinition{
		stagedDefinition("artifacts", reconciliation.StageInfrastructureServices),
		stagedDefinition("provider-metal", reconciliation.StageSubstrates),
		stagedDefinition("host-node", reconciliation.StageMachines, "provider-metal"),
		stagedDefinition("host-cluster", reconciliation.StageClusters, "host-node"),
		stagedDefinition("host-virtualization", reconciliation.StageAddOns, "host-cluster"),
		stagedDefinition("provider-kubevirt", reconciliation.StageSubstrates, "host-virtualization"),
		stagedDefinition("hub-node", reconciliation.StageMachines, "provider-kubevirt"),
	}
}

func TestStagedApplyPausesAtTheStageBoundary(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	result, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	})
	if err != nil {
		t.Fatalf("a stage boundary reported a failure: %v", err)
	}
	if result.Receipt.State != string(reconciliation.OperationPaused) || result.Receipt.Next != "continue-apply" {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.applies, []string{"artifacts"}) {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
	paused, err := reconciliation.EvidenceFor(reconciliation.Apply, reconciliation.OperationPaused, false)
	if err != nil {
		t.Fatal(err)
	}
	want := recordOf(t, paused)
	if !sameEvidence(h.workspace.evidence, want) {
		t.Fatalf("evidence = %q, want %q", h.workspace.evidence, want)
	}
}

// A stage selection admits blocks by their effective stage and preserves the
// full plan, including the declared stage of a raised block.
func TestStagedApplyUsesEffectiveStagesAndPreservesTheFullPlan(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"substrates"},
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.capability.applies, []string{"provider-metal"}) {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
	presented := h.presenter.presented[0]
	if len(presented.Steps) != len(nestedDefinitions()) {
		t.Fatalf("the presented plan was narrowed to %d steps", len(presented.Steps))
	}
	marks := map[string]string{}
	for _, step := range presented.Steps {
		marks[step.ID] = step.Selection
		if step.ID == "provider-kubevirt" && (step.Stage != string(reconciliation.StageAddOns) || step.DeclaredStage != string(reconciliation.StageSubstrates)) {
			t.Fatalf("the nested substrate carries the wrong stages: %+v", step)
		}
	}
	if marks["provider-metal"] != StepStart || marks["artifacts"] != StepNotSelected {
		t.Fatalf("selection markers = %v", marks)
	}
	if marks["provider-kubevirt"] != StepNotSelected {
		t.Fatalf("the nested substrate is outside the selected stage: %v", marks)
	}
	if presented.Startable != 1 || presented.Deferred != len(nestedDefinitions())-1 {
		t.Fatalf("startable = %d, deferred = %d", presented.Startable, presented.Deferred)
	}
}

func TestContinuationAcceptsAWiderStageSetAndCompletes(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Next != "none" {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.applies, []string{
		"artifacts", "provider-metal", "host-node", "host-cluster", "host-virtualization", "provider-kubevirt", "hub-node",
	}) {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
}

// A pause owns exactly what it completed, so its removal covers those blocks
// and nothing the operation never started.
func TestDestroyFromAPausedApplyRemovesOnlyDoneBlocks(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services", "substrates"},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Next != "none" {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifacts", "provider-metal"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
}

// A failed block was permitted to change its target, so the context owns it.
// A removal covers every block the apply started and nothing it never did.
func TestDestroyOverAFailedApplyRemovesEveryStartedBlock(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.outcomes = []Result{
		{Outcome: reconciliation.OutcomeChanged},
		{Outcome: reconciliation.OutcomeChanged},
		{Outcome: reconciliation.OutcomeFailed},
	}
	applied, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || applied.Receipt.State != string(reconciliation.OperationFailed) {
		t.Fatalf("apply = %+v (%v)", applied.Receipt, err)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a failed apply refused its removal: %v", err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Next != "none" {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.destroys, []string{"host-cluster", "host-node", "provider-metal"}) {
		t.Fatalf("destroyed blocks = %v, applied = %v", h.capability.destroys, h.capability.applies)
	}
	pristine, _ := reconciliation.InitialMutationRecord().Bytes()
	if !sameEvidence(h.workspace.evidence, pristine) {
		t.Fatalf("evidence = %q", h.workspace.evidence)
	}
}

// A new planner default leaves the old request executable and removable.
func TestAPlannerDefaultChangeLeavesAFailedApplyContinuableAndDestroyable(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed block reported success")
	}
	h.reconfigure(func(c *TestConfig) { c.Automation = testAutomation{digest: strings.Repeat("9", 64)} })
	h.capability.definitions[0].Request = json.RawMessage(`{"name":"new-default"}`)
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("the new default prevented continuation: %v", err)
	}
	removed, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a repaired executable could not remove what it owns: %v", err)
	}
	if removed.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("removal receipt = %+v", removed.Receipt)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
	fresh, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil || fresh.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the context did not return to rest: %+v (%v)", fresh.Receipt, err)
	}
}

// A removal can fail the same way, so a fresh one supersedes it over exactly
// what it never proved gone. Both removals inherit the apply's own binding
// rather than minting one, so the replacement releases exactly that.
func TestDestroyOverAFailedDestroyCoversOnlyWhatRemains(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.secrets = []string{"lab-bmc-credentials"}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeChanged}, {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed removal reported success")
	}
	h.capability.destroys = nil
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a failed removal refused its replacement: %v", err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Next != "none" {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	want := []string{"provider-kubevirt", "host-virtualization", "host-cluster", "host-node", "artifacts", "provider-metal"}
	if !slices.Equal(h.capability.destroys, want) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
	if !slices.Equal(h.binder.released, []string{"bind-1"}) {
		t.Fatalf("released bindings = %v", h.binder.released)
	}
}

// An effect no observation can prove still admits no removal, because nothing
// says what it owns. The removal proves what it can and registers nothing.
func TestDestroyOverAnUnprovableBlockRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	current := currentOperation(t, h)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectUnknown}, {Effect: reconciliation.EffectUnknown}}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) == 0 || !unprovedCode(reported[len(reported)-1].Code) {
		t.Fatalf("refusal = %+v", reported)
	}
	if !strings.Contains(reported[len(reported)-1].Message, "artifact-server-lab") {
		t.Fatalf("the refusal does not name the effect it could not prove: %+v", reported)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("an unprovable block was destroyed: %v", h.capability.destroys)
	}
	if !slices.Equal(h.capability.observes, []string{"artifact-server-lab", "artifact-server-lab"}) {
		t.Fatalf("observations = %v", h.capability.observes)
	}
	if after := currentOperation(t, h); after != current {
		t.Fatalf("a refused removal registered an operation: %q became %q", current, after)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil || status.Lifecycle.State != "unknown" {
		t.Fatalf("durable operation = %+v (%v)", status.Lifecycle, err)
	}
	if len(h.binder.released) != 0 {
		t.Fatalf("a refused removal released the apply's binding: %v", h.binder.released)
	}
}

// An interrupted apply owns every block it started, including the one whose
// outcome it lost. The removal proves that outcome first, which is what admits
// the removal, and then takes back the whole set: by the apply's observation
// where it proves the block completed (D123), and otherwise by the removal's
// own check of what it takes back (D119), which reads an owned target as such
// and a target never created as absent.
func TestDestroyOverAnInterruptedApplyResolvesThenRemoves(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		effect  reconciliation.EffectState
		removal []Observation
	}{
		{"partly realized", reconciliation.EffectPartial, []Observation{{Effect: reconciliation.EffectPartial}}},
		{"completed", reconciliation.EffectCompleted, nil},
		{"never performed", reconciliation.EffectNoEffect, []Observation{{Effect: reconciliation.EffectCompleted}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")})
			h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 1 })
			h.capability.outcomeFor = map[string]Result{
				"alpha": {Outcome: reconciliation.OutcomeChanged},
				"bravo": {Outcome: reconciliation.OutcomeUnknown},
			}
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
				t.Fatal("an unknown outcome reported success")
			}
			h.capability.outcomeFor = nil
			h.capability.observations = append([]Observation{{Effect: tc.effect}}, tc.removal...)
			result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
			if err != nil {
				t.Fatalf("an interrupted apply refused its removal: %v", err)
			}
			if result.Receipt.State != string(reconciliation.OperationDone) || result.Receipt.Next != "none" {
				t.Fatalf("receipt = %+v", result.Receipt)
			}
			if want := slices.Repeat([]string{"bravo"}, 1+len(tc.removal)); !slices.Equal(h.capability.observes, want) {
				t.Fatalf("observations = %v", h.capability.observes)
			}
			if !slices.Equal(h.capability.destroys, []string{"alpha", "bravo"}) {
				t.Fatalf("destroyed blocks = %v", h.capability.destroys)
			}
			pristine, _ := reconciliation.InitialMutationRecord().Bytes()
			if !sameEvidence(h.workspace.evidence, pristine) {
				t.Fatalf("evidence = %q", h.workspace.evidence)
			}
			if !slices.Equal(h.binder.released, []string{"bind-1"}) {
				t.Fatalf("released bindings = %v", h.binder.released)
			}
		})
	}
}

// An executor that died mid-attempt leaves its block durably running, which is
// an unproved effect and not work in progress. A removal resolves it exactly as
// it resolves one the interrupt recorded.
func TestDestroyOverADeadExecutorResolvesTheRunningBlock(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	ctx, cancel := context.WithCancel(context.Background())
	h.capability.hold = func(string) { cancel() }
	h.capability.errorFor = map[string]error{"artifact-server-lab": context.Canceled}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted apply reported success")
	}
	leaveRunning(t, h, "artifact-server-lab")
	h.capability.hold, h.capability.errorFor = nil, nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectPartial}}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a dead executor refused its removal: %v", err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if !slices.Equal(h.capability.observes, []string{"artifact-server-lab", "artifact-server-lab"}) {
		t.Fatalf("observations = %v", h.capability.observes)
	}
	if !slices.Equal(h.capability.destroys, []string{"artifact-server-lab"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
}

// A removal observes only what is unproved. An apply stopped with nothing in
// flight is removed without reaching the host to ask about it.
func TestDestroyOverAnIncompleteApplyWithNothingUnprovedObservesNothing(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.outcomeFor = map[string]Result{"provider-metal": {Outcome: reconciliation.OutcomeChanged}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"substrates"},
	}); err != nil {
		t.Fatal(err)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil || status.Lifecycle.State != "paused" {
		t.Fatalf("durable operation = %+v (%v)", status.Lifecycle, err)
	}
	if !slices.Contains(status.NextSteps, "bootwright destroy --context lab") {
		t.Fatalf("next steps = %v", status.NextSteps)
	}
	result, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatalf("a paused apply refused its removal: %v", err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
	if len(h.capability.observes) != 0 {
		t.Fatalf("a proved apply was observed: %v", h.capability.observes)
	}
	if !slices.Equal(h.capability.destroys, []string{"provider-metal"}) {
		t.Fatalf("destroyed blocks = %v", h.capability.destroys)
	}
}

// Resolution and the quiescence gate compose: the removal proves every outcome
// first and then refuses because what it would take back is in use. The proof
// is durable, so repeating the removal does not observe the same effect again.
func TestDestroyOverAnInterruptedApplyIsStillGated(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectPartial}}
	h.capability.quiescence = map[string]Quiescence{
		"artifact-server-lab": {State: Live, Reason: "rhel-01 is running", Stop: "bootwright machine stop --name rhel-01"},
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	if code := firstCode(err); code != "destroy.in-use" {
		t.Fatalf("refusal = %q", code)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("a gated removal destroyed something: %v", h.capability.destroys)
	}
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil || status.Lifecycle == nil || status.Lifecycle.State != "failed" {
		t.Fatalf("the resolution was not recorded: %+v (%v)", status.Lifecycle, err)
	}
	h.capability.quiescence = nil
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.capability.observes, []string{"artifact-server-lab", "artifact-server-lab"}) {
		t.Fatalf("the second removal observed again: %v", h.capability.observes)
	}
}

// The decision is read under the shared lock and the effects run under the
// exclusive one. An operation that moved in between invalidates the frozen plan
// waiting to register, so the removal refuses instead of applying it.
func TestDestroyRefusesWhenTheOperationItReplacesMoved(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed block reported success")
	}
	h.workspace.beforeMutation = func() {
		h.workspace.beforeMutation = nil
		leaveRunning(t, h, "artifact-server-lab")
	}
	_, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || !refusedAsStop(reported[0].Code, enginePlanMoved) {
		t.Fatalf("refusal = %+v", reported)
	}
	if !strings.Contains(reported[0].Message, "no longer the one the context holds") {
		t.Fatalf("refusal message = %q", reported[0].Message)
	}
	if len(h.capability.destroys) != 0 {
		t.Fatalf("a stale removal destroyed something: %v", h.capability.destroys)
	}
}

// A continuation is decided under the shared lock too. A removal another
// invocation completed in between supersedes the operation it would continue,
// so it refuses rather than resume work that removal already took back.
func TestContinuationRefusesWhenTheContextChangedBeforeMutation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.outcomeFor = map[string]Result{"artifact-server-lab": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed block reported success")
	}
	h.capability.outcomeFor = nil
	continued := currentOperation(t, h)
	h.workspace.beforeMutation = func() {
		h.workspace.beforeMutation = nil
		if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	superseding := currentOperation(t, h)
	requireContextChanged(t, err, "apply", "it was planned from operation "+continued+" (failed), "+
		"and the context now holds operation "+superseding+" (done)")
	if len(h.capability.applies) != 1 {
		t.Fatalf("a stale continuation performed an effect: %v", h.capability.applies)
	}
	if superseding == continued {
		t.Fatal("the removal that superseded the operation is not the one the context holds")
	}
	operation, err := h.service.store(h.workspace.view()).ReadOperation(context.Background(), continued)
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != reconciliation.OperationFailed {
		t.Fatalf("a stale continuation reopened the superseded operation: %s", operation.State)
	}
}

// A fresh apply is decided under the shared lock as well. An apply another
// invocation registered in between now holds the context, and registering this
// one over it would leave that operation's effects owned by nothing.
func TestFreshApplyRefusesWhenTheContextChangedBeforeMutation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	applied := ""
	h.workspace.beforeMutation = func() {
		h.workspace.beforeMutation = nil
		if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
			t.Fatal(err)
		}
		applied = currentOperation(t, h)
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	requireContextChanged(t, err, "apply", "it was planned from no operation, "+
		"and the context now holds operation "+applied+" (done)")
	if len(h.capability.applies) != 1 || h.workspace.binds != 1 {
		t.Fatalf("a stale apply performed work: applies %v, binds %d", h.capability.applies, h.workspace.binds)
	}
	if current := currentOperation(t, h); applied == "" || current != applied {
		t.Fatalf("current operation = %q, want the one the other invocation registered, %q", current, applied)
	}
	if h.workspace.area.written("op-" + strings.Repeat("02", 16)) {
		t.Fatal("a stale apply registered an operation")
	}
	// The refused apply refuses in the transaction that protects the context,
	// before it binds anything, so the only binding is the one the registered
	// operation owns, and it is kept, as is that operation's evidence.
	if h.binder.issued != 1 || len(h.binder.released) != 0 {
		t.Fatalf("issued %d, released %v", h.binder.issued, h.binder.released)
	}
	if applied := evidenceBytes(t, reconciliation.Apply, reconciliation.OperationDone); !sameEvidence(h.workspace.evidence, applied) {
		t.Fatalf("evidence = %s, want the registered apply's %s", h.workspace.evidence, applied)
	}
}

// A continuation re-proves the block states it was planned from, not only
// which operation is current and its state. Another invocation that continued
// the same operation in between leaves it failed again, but at another block,
// so the retry this command presented is no longer the one it would run.
func TestContinuationRefusesWhenTheBlockStatesChangedBeforeMutation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha", "bravo")
	h.capability.outcomeFor = map[string]Result{"alpha": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed block reported success")
	}
	continued := currentOperation(t, h)
	h.workspace.beforeMutation = func() {
		h.workspace.beforeMutation = nil
		h.capability.outcomeFor = map[string]Result{"bravo": {Outcome: reconciliation.OutcomeFailed}}
		if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
			t.Fatal("a failed block reported success")
		}
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	requireContextChanged(t, err, "apply", "it was planned from operation "+continued+" (failed), "+
		"and the context now holds operation "+continued+" (failed) with different block states")
	if !slices.Equal(h.capability.applies, []string{"alpha", "alpha", "bravo"}) {
		t.Fatalf("a stale continuation performed an effect: %v", h.capability.applies)
	}
	store := h.service.store(h.workspace.view())
	frozen, err := store.ReadPlan(context.Background(), continued)
	if err != nil {
		t.Fatal(err)
	}
	states, err := store.BlockStates(context.Background(), continued, frozen)
	if err != nil {
		t.Fatal(err)
	}
	if states["alpha"] != reconciliation.BlockDone || states["bravo"] != reconciliation.BlockFailed {
		t.Fatalf("a stale continuation changed the block states: %v", states)
	}
}

// A fresh apply compiles its plan from the input the decision read. A revision
// published in between is input that plan was never compiled from, so the
// apply refuses rather than register it under the new revision and digest.
func TestFreshApplyRefusesWhenTheInputChangedBeforeMutation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	published := fixtureRevision("rev-fedcba9876543210fedcba9876543210")
	h.workspace.beforeMutation = func() {
		h.workspace.beforeMutation = nil
		h.update(published, desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
			desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\nmetadata: {name: changed}\n")),
		}})
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	requireContextChanged(t, err, "apply", "it was planned from no operation, "+
		"and the context now holds no operation at input revision "+published+" rather than "+testRevision)
	if len(h.capability.applies) != 0 || h.workspace.binds != 0 || len(h.workspace.reservations) != 0 {
		t.Fatalf("a stale apply performed work: applies %v, binds %d, reservations %v",
			h.capability.applies, h.workspace.binds, h.workspace.reservations)
	}
	if current := currentOperation(t, h); current != "" {
		t.Fatalf("a stale apply registered operation %q", current)
	}
	if h.workspace.area.written("op-" + strings.Repeat("01", 16)) {
		t.Fatal("a stale apply wrote operation records")
	}
	pristine, err := reconciliation.InitialMutationRecord().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !sameEvidence(h.workspace.evidence, pristine) {
		t.Fatalf("a stale apply published evidence: %s", h.workspace.evidence)
	}
	if h.binder.issued != 0 || len(h.binder.released) != 0 {
		t.Fatalf("a stale apply bound: issued %d, released %v", h.binder.issued, h.binder.released)
	}
}

// An incomplete removal is continued, never replaced by an apply.
func TestApplyOverAnIncompleteDestroyStillRefuses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed removal reported success")
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "engine.other-verb-incomplete" {
		t.Fatalf("refusal = %+v", reported)
	}
	if !strings.Contains(reported[0].Message, "an incomplete destroy must be continued") {
		t.Fatalf("refusal message = %q", reported[0].Message)
	}
}

// currentOperation names the operation the context holds, read the way the
// engine reads it.
// requireContextChanged asserts the refusal a transition returns when the
// context moved after the command read it, naming what it was planned from and
// what the context holds now.
func requireContextChanged(t *testing.T, err error, verb, moved string) {
	t.Helper()
	reported := diagnostics.Of(err)
	if len(reported) != 1 || !refusedAsStop(reported[0].Code, enginePlanMoved) ||
		reported[0].Remediation != "repeat bootwright "+verb+" --context lab to plan from what the context holds now" {
		t.Fatalf("refusal = %+v", reported)
	}
	if want := "the context changed after this command read it: " + moved; reported[0].Message != want {
		t.Fatalf("refusal message = %q, want %q", reported[0].Message, want)
	}
}

func currentOperation(t *testing.T, h *harness) string {
	t.Helper()
	status, err := h.service.Status(context.Background(), StatusRequest{ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	if status.Lifecycle == nil {
		return ""
	}
	return status.Lifecycle.Operation
}

// leaveRunning rewrites one block's durable state as an executor that died
// mid-attempt leaves it, which no interrupt this engine survives can produce.
func leaveRunning(t *testing.T, h *harness, block string) {
	t.Helper()
	leaveBlockRunning(t, h, currentOperation(t, h), block)
}

// leaveBlockRunning rewrites one block of operation as an executor that died
// mid-attempt leaves it: the block record running, and its last attempt
// record a start that never recorded an outcome.
func leaveBlockRunning(t *testing.T, h *harness, operation, block string) {
	t.Helper()
	target := path.Join(operation, "blocks", block, "state.json")
	rewriteState(t, h, target, string(reconciliation.BlockRunning))
	h.workspace.area.mutex.Lock()
	defer h.workspace.area.mutex.Unlock()
	var record operationstore.BlockRecord
	if err := json.Unmarshal(h.workspace.area.files[target], &record); err != nil || record.Attempts < 1 {
		t.Fatalf("block record %s = %+v (%v)", target, record, err)
	}
	number, err := reconciliation.FormatNumber(record.Attempts)
	if err != nil {
		t.Fatal(err)
	}
	attemptPath := path.Join(operation, "blocks", block, "attempt-"+number+".json")
	var attempt operationstore.Attempt
	if err := json.Unmarshal(h.workspace.area.files[attemptPath], &attempt); err != nil {
		t.Fatalf("attempt record %s: %v", attemptPath, err)
	}
	attempt.Phase, attempt.Outcome, attempt.Effect, attempt.Evidence, attempt.Failure, attempt.Warnings = "running", "", "", nil, nil, nil
	data, err := canonicaljson.Encode(attempt, canonicaljson.Line)
	if err != nil {
		t.Fatal(err)
	}
	h.workspace.area.files[attemptPath] = data
}

// leaveExecutorDead rewrites the current operation and one of its blocks as an
// executor that died mid-attempt leaves both: running, with nothing recorded.
func leaveExecutorDead(t *testing.T, h *harness, block string) {
	t.Helper()
	leaveRunning(t, h, block)
	rewriteState(t, h, path.Join(currentOperation(t, h), "status.json"), string(reconciliation.OperationRunning))
}

func rewriteState(t *testing.T, h *harness, target, state string) {
	t.Helper()
	h.workspace.area.mutex.Lock()
	defer h.workspace.area.mutex.Unlock()
	current, ok := h.workspace.area.files[target]
	if !ok {
		t.Fatalf("%s has no durable record", target)
	}
	const field = `"state":"`
	start := strings.Index(string(current), field)
	if start < 0 {
		t.Fatalf("record has no state: %q", current)
	}
	start += len(field)
	end := strings.Index(string(current[start:]), `"`)
	if end < 0 {
		t.Fatalf("record has no state: %q", current)
	}
	tail := string(current[start+end:])
	if path.Base(target) == "status.json" {
		// Preserve the canonical status shape when a scenario changes the
		// observed state without going through a real invocation.
		const pause = `","pauseCause":"boundary"`
		if strings.HasPrefix(tail, pause) {
			tail = `"` + strings.TrimPrefix(tail, pause)
		}
		if state == string(reconciliation.OperationPaused) {
			tail = pause + strings.TrimPrefix(tail, `"`)
		}
	}
	h.workspace.area.files[target] = []byte(string(current[:start]) + state + tail)
}

func TestStageSelectionWithNothingStartableRefuses(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	_, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"clusters"},
	})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "apply.stage-empty" {
		t.Fatalf("fresh refusal = %+v", reported)
	}
	if !strings.Contains(reported[0].Remediation, "infrastructure-services") {
		t.Fatalf("the refusal does not name a stage that would unblock work: %+v", reported[0])
	}
	if len(h.workspace.area.files) != 0 || h.workspace.mutations != 0 {
		t.Fatal("a refused stage selection registered an operation")
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err != nil {
		t.Fatal(err)
	}
	_, err = h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"clusters"},
	})
	if code := firstCode(err); code != "apply.stage-empty" {
		t.Fatalf("continuation refusal = %q", code)
	}
}

func TestFailedBlockOutsideTheSelectionRefusesRetry(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err == nil {
		t.Fatal("a failed block reported success")
	}
	_, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"substrates"},
	})
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "apply.stage-excludes-retry" || !strings.Contains(reported[0].Remediation, "infrastructure-services") {
		t.Fatalf("retry refusal = %+v", reported)
	}
}

// A stage refusal names the exact apply that unblocks work. That apply is
// authorized against its reachable work, so it carries the token that permits
// the widened invocation to start.
func TestAStageRefusalNamesAnApplyThatPassesAuthorization(t *testing.T) {
	t.Parallel()
	install := stagedDefinition("install", reconciliation.StageMachines, "artifacts")
	install.Consumes = []string{reconciliation.AuthorizationDataLoss}
	definitions := []reconciliation.BlockDefinition{stagedDefinition("artifacts", reconciliation.StageInfrastructureServices), install}
	h := newPlannedHarness(t, definitions)
	authorized := []string{reconciliation.AuthorizationDataLoss}
	want := "repeat bootwright apply --context lab --stage infrastructure-services,machines --authorize " + shownBinding(t, h, "lab")
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true, Stages: []string{"machines"}, Authorizations: authorized})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "apply.stage-empty" || reported[0].Remediation != want {
		t.Fatalf("fresh refusal = %+v, want the remedy %q", reported, want)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err != nil {
		t.Fatal(err)
	}
	_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"}, Authorizations: authorized})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "apply.stage-empty" || reported[0].Remediation != want {
		t.Fatalf("continuation refusal = %+v, want the remedy %q", reported, want)
	}
	result, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services", "machines"}, Authorizations: authorized,
	})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the named apply = %+v (%v), want it to complete the operation", result, err)
	}

	h = newPlannedHarness(t, definitions)
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true, Authorizations: authorized}); err == nil {
		t.Fatal("a failed block reported success")
	}
	_, err = h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true, Stages: []string{"machines"}, Authorizations: authorized})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "apply.stage-excludes-retry" || reported[0].Remediation != want {
		t.Fatalf("retry refusal = %+v, want the remedy %q", reported, want)
	}
	result, err = h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services", "machines"}, Authorizations: authorized,
	})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the named retry = %+v (%v), want it to complete the operation", result, err)
	}
}

// Resolution is read-only, so an unproved effect is observed whatever stages
// the invocation selects; nothing else may start until it is resolved.
func TestUnknownBlockIsResolvedRegardlessOfStage(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err == nil {
		t.Fatal("an unknown effect reported success")
	}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`)}}
	result, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"substrates"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.capability.observes, []string{"artifacts"}) {
		t.Fatalf("observed blocks = %v", h.capability.observes)
	}
	if !slices.Equal(h.capability.applies, []string{"artifacts", "provider-metal"}) {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
	if result.Receipt.State != string(reconciliation.OperationPaused) {
		t.Fatalf("receipt = %+v", result.Receipt)
	}
}

func TestPlanPreviewMarksStartDeferredAndNotSelected(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	result, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab", Stages: []string{"substrates"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Stages, []string{"substrates"}) || result.Startable != 1 {
		t.Fatalf("preview = %+v", result)
	}
	if result.Receipt.State != "preview" || h.workspace.mutations != 0 {
		t.Fatalf("a preview allocated state: %+v", result.Receipt)
	}
	plain, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range plain.Steps {
		if step.Selection != "" {
			t.Fatalf("a preview without a selection marked %s as %q", step.ID, step.Selection)
		}
		if step.Stage == "" {
			t.Fatalf("step %s carries no stage", step.ID)
		}
	}
}

// Every plan block needs a resolved capability, so an object of a kind no
// capability claims refuses the whole operation before it registers.
func TestUnclaimedKindsRefuseBeforeRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	catalog := api.NewCatalog([]api.Object{
		api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(
			api.FieldValue{Name: "controller", Value: api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})},
		)),
		api.NewObject(api.Proxy, "lab-proxy", api.Value{}, api.MapValue(
			api.FieldValue{Name: "management", Value: api.StringValue("managed")},
		)),
		api.NewObject(api.Proxy, "upstream", api.Value{}, api.MapValue(
			api.FieldValue{Name: "management", Value: api.StringValue("external")},
		)),
		api.NewObject(api.CephCluster, "ceph", api.Value{}, api.MapValue()),
		api.NewObject(api.LoadBalancer, "lab-balancer", api.Value{}, api.MapValue(api.FieldValue{Name: "management", Value: api.StringValue("managed")})),
		api.NewObject(api.Machine, "bare", api.Value{}, api.MapValue(
			api.FieldValue{Name: "os", Value: api.MapValue(api.FieldValue{Name: "clusterInstalled", Value: api.MapValue()})},
		)),
		api.NewObject(api.Machine, "installed", api.Value{}, api.MapValue(
			api.FieldValue{Name: "os", Value: api.MapValue(api.FieldValue{Name: "provided", Value: api.MapValue()})},
		)),
	})
	h.reconfigure(func(c *TestConfig) { c.Compiler = testCompiler{state: compilation.NewState(catalog, catalog, nil)} })
	_, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	// The external proxy is an input and a Machine whose operating system is
	// provided needs no installation, so neither is refused. Each other object
	// is its own diagnostic, naming itself, the kind or shape no capability
	// realizes, and the remedy of leaving it out.
	unclaimed := func(kind, name, reason string) diagnostics.Diagnostic {
		return diagnostics.Diagnostic{
			Severity: "error", Code: "plan.object-unsupported", Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone, Exits: planObjectUnsupported.Exits, Message: reason,
			Remediation: "remove " + kind + "/" + name + " from the selected Environment, or use an example within the supported shape such as " + supportedExample,
			Object:      &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: name},
		}
	}
	want := []diagnostics.Diagnostic{
		unclaimed("CephCluster", "ceph", "no capability of this executable realizes the CephCluster kind"),
		{Severity: "error", Code: "plan.object-unsupported", Cause: diagnostics.CauseBuild, Recovery: diagnostics.RecoveryChangeInput, Certainty: diagnostics.CertaintyNone, Exits: planObjectUnsupported.Exits, Message: "no capability of this executable manages the LoadBalancer kind",
			Remediation: "declare spec.management: external, without machineRef, implementation or image, on LoadBalancer/lab-balancer to use a LoadBalancer the operator runs, or remove it from the selected Environment",
			Object:      &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: "LoadBalancer", Name: "lab-balancer"}},
		unclaimed("Machine", "bare", "no capability of this executable realizes a Machine whose operating system is not provided"),
		unclaimed("Proxy", "lab-proxy", "no capability of this executable manages the Proxy kind"),
	}
	if reported := diagnostics.Of(err); !reflect.DeepEqual(reported, want) {
		t.Fatalf("unclaimed refusal = %+v, want %+v", reported, want)
	}
}

// The clients a controller block installs are what every other block's adapter
// runs, so the engine makes each of them wait for it. The edge is a real block
// dependency, frozen with the plan, not a rule about stage order.
func TestControllerBlockPrecedesEveryOtherBlock(t *testing.T) {
	t.Parallel()
	definitions := append([]reconciliation.BlockDefinition{
		fullControllerDefinition("controller-prerequisites"),
	}, nestedDefinitions()...)
	h := newPlannedHarness(t, definitions)
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.applies) == 0 || h.capability.applies[0] != "controller-prerequisites" {
		t.Fatalf("applied blocks = %v", h.capability.applies)
	}
}

// Selecting only a later stage therefore starts nothing at all, and the refusal
// names the stage that would unblock the operation.
func TestSelectingALaterStageWaitsForTheControllerBlock(t *testing.T) {
	t.Parallel()
	definitions := append([]reconciliation.BlockDefinition{
		fullControllerDefinition("controller-prerequisites"),
	}, nestedDefinitions()...)
	h := newPlannedHarness(t, definitions)
	_, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	})
	if !refusedAsStop(diagnostics.Of(err)[0].Code, applyStageEmpty) || !strings.Contains(diagnostics.Of(err)[0].Remediation, "--stage controller") {
		t.Fatalf("selection error = %v", err)
	}
	if len(h.capability.applies) != 0 {
		t.Fatalf("a refused selection still executed %v", h.capability.applies)
	}
}

// A plan without a controller block keeps exactly the dependencies its
// capabilities declared.
func TestPlanWithoutAControllerBlockGainsNoDependency(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, nestedDefinitions())
	result, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Steps) != len(nestedDefinitions()) {
		t.Fatalf("steps = %+v", result.Steps)
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{
		ContextName: "lab", SkipConfirmation: true, Stages: []string{"infrastructure-services"},
	}); err != nil {
		t.Fatalf("an unrelated selection was refused: %v", err)
	}
}

// A registered operation owns its binding until a completed destroy releases
// it. Releasing it when an effect fails would strand the operation: every
// continuation reopens that exact binding.
func TestFailedExecutionKeepsItsBindingAndFailedRegistrationReleasesIt(t *testing.T) {
	t.Parallel()
	failed := newHarness(t, "artifact-server-lab")
	failed.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}}
	if _, err := failed.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("a failed block reported success")
	}
	if len(failed.binder.released) != 0 {
		t.Fatalf("a registered operation released its binding: %v", failed.binder.released)
	}

	refused := newHarness(t, "artifact-server-lab")
	refused.workspace.area.fail["replace index.json"] = errors.New("interrupted")
	if _, err := refused.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an interrupted registration reported success")
	}
	if !slices.Equal(refused.binder.released, []string{"bind-1"}) {
		t.Fatalf("a failed registration retained its binding: %v", refused.binder.released)
	}
}

// The terminal state alone says only that the operation did not complete. A
// block that refused for a nameable reason must carry that reason out with it.
func TestFailedBlockReportsItsOwnCauseBesideTheTerminalState(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.capability.applyErr = diagnostics.NewFailureWithRemediation(
		"secret.part", "the serving certificate does not cover every address its HTTPS endpoints answer on",
		"", "add 192.0.2.1 to the certificate's subject alternative names and regenerate it")
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err == nil || result == nil || result.Receipt.State != "failed" {
		t.Fatalf("failed apply = %+v (%v)", result, err)
	}
	codes := map[string]string{}
	for _, reported := range diagnostics.Of(err) {
		codes[reported.Code] = reported.Remediation
	}
	if _, ok := codes["apply.incomplete"]; !ok {
		t.Fatalf("the terminal state was dropped: %v", diagnostics.Of(err))
	}
	if codes["secret.part"] != "add 192.0.2.1 to the certificate's subject alternative names and regenerate it" {
		t.Fatalf("the block cause did not reach the caller: %v", diagnostics.Of(err))
	}
}

// A controller block is the one block that extends the host's shared
// prerequisites, so the engine hands it the publication boundary that work
// needs: the retained setup evidence, the shared client area and its sealing,
// the durable identity record, the before-state publication and the native
// package lock it has to hand back before its own transaction.
func TestControllerBlockReceivesItsPublicationBoundary(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		fullControllerDefinition("controller-prerequisites"),
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.executions) != 1 {
		t.Fatalf("executions = %d", len(h.capability.executions))
	}
	execution := h.capability.executions[0]
	if execution.Attempt != 1 || execution.Resolution != 0 {
		t.Fatalf("attempt identity = %d/%d", execution.Attempt, execution.Resolution)
	}
	if execution.Stage == nil {
		t.Fatal("the controller block received no publication boundary")
	}
	if !execution.Stage.Setup.Exists || !execution.Stage.Setup.Prepared {
		t.Fatalf("setup evidence = %+v", execution.Stage.Setup)
	}
	for name, supplied := range map[string]bool{
		"ClientArea":         execution.Stage.ClientArea != nil,
		"SealClientArea":     execution.Stage.SealClientArea != nil,
		"RetireToolAreas":    execution.Stage.RetireToolAreas != nil,
		"RetainDependencies": execution.Stage.RetainDependencies != nil,
		"Prepare":            execution.Stage.Prepare != nil,
	} {
		if !supplied {
			t.Fatalf("the controller block received no %s capability", name)
		}
	}
	if err := execution.Stage.RetainDependencies(context.Background(), nil); err != nil {
		t.Fatalf("retention refused: %v", err)
	}
	if _, err := execution.Stage.ClientArea(context.Background(), strings.Repeat("d", 64)); err != nil {
		t.Fatalf("client area refused: %v", err)
	}
	if err := execution.Stage.SealClientArea(context.Background(), strings.Repeat("d", 64)); err != nil {
		t.Fatalf("sealing refused: %v", err)
	}
}

// Every block outside the controller stage receives no publication boundary at
// all, so one capability's specifics cannot reach another's attempt.
func TestOnlyTheControllerBlockReceivesThePublicationBoundary(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		stagedDefinition("artifact-server-lab", reconciliation.StageInfrastructureServices),
	})
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.executions) != 1 {
		t.Fatalf("executions = %d", len(h.capability.executions))
	}
	if h.capability.executions[0].Stage != nil {
		t.Fatal("a block outside the controller stage reached that stage's boundary")
	}
}

// An observation is read-only. It may never authorize a host effect, so the
// before-state publication that precedes one is refused during a resolution.
func TestObservationCannotAuthorizeAHostEffect(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{
		fullControllerDefinition("controller-prerequisites"),
	})
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted, Evidence: json.RawMessage(`{"ok":true}`)}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown attempt reported success")
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if len(h.capability.observes) != 1 {
		t.Fatalf("observations = %v", h.capability.observes)
	}
	observation := h.capability.executions[len(h.capability.executions)-1]
	if observation.Resolution == 0 {
		t.Fatalf("the observation carries no resolution identity: %+v", observation)
	}
	if err := observation.Stage.Prepare(context.Background(), prerequisites.StagePreparation{}); err == nil {
		t.Fatal("an observation published a before-state")
	}
}

// A run that completes retains what its adapter printed, exactly as a failed
// one does, and its attempt log names the file and what it holds. Nothing about
// that retention reaches the outcome the operation records.
func TestASucceededAttemptRetainsWhatItsAdapterPrinted(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("apply state = %q", result.Receipt.State)
	}
	var output, attempt string
	for name := range h.workspace.logArea.files {
		if strings.HasSuffix(name, "attempt-000001.output") {
			output = name
		}
		if strings.HasSuffix(name, "attempt-000001.jsonl") {
			attempt = name
		}
	}
	if output == "" {
		t.Fatalf("a completed run retained no adapter output: %v", slices.Sorted(maps.Keys(h.workspace.logArea.files)))
	}
	if !strings.Contains(string(h.workspace.logArea.files[output]), "TASK [acquire the image]") {
		t.Fatalf("retained output = %q", h.workspace.logArea.files[output])
	}
	record := string(h.workspace.logArea.files[attempt])
	if !strings.Contains(record, `"event":"adapter-output"`) || !strings.Contains(record, "attempt-000001.output, 42 bytes") {
		t.Fatalf("the attempt log did not record the retained output: %q", record)
	}
}

// Completion is measured against what the block froze, so a group the plan
// never declared cannot push a step past the work it declared.
func TestOnlyDeclaredGroupsAdvanceCompletion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	var reported []ProgressEvent
	h.reconfigure(func(c *TestConfig) {
		c.Options.Progress = progressFunc(func(_ context.Context, event ProgressEvent) {
			reported = append(reported, event)
		})
	})
	h.capability.extraGroup = "never-declared"
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	injected := false
	for _, event := range reported {
		if event.Group == "never-declared" {
			injected = true
		}
		if event.Declared > 0 && event.Completed > event.Declared {
			t.Fatalf("an undeclared group advanced completion to %d of %d", event.Completed, event.Declared)
		}
	}
	if !injected {
		t.Fatal("the undeclared group never reached the presenter, so nothing was proved")
	}
}

type progressFunc func(context.Context, ProgressEvent)

func (f progressFunc) ReportProgress(ctx context.Context, event ProgressEvent) { f(ctx, event) }

func (progressFunc) ReportLogLocation(context.Context, LogLocation) {}

// The log location is named before the first effect runs, because an operator
// who reads it afterwards cannot follow the work it was written for.
func TestLogLocationIsNamedBeforeTheFirstEffect(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	progress := &testProgress{rowsAtLocation: -1}
	h.reconfigure(func(c *TestConfig) { c.Options.Progress = progress })
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	want := "/var/log/bootwright/contexts/lab/operations/" + result.Receipt.Operation
	if progress.location != want {
		t.Fatalf("reported location = %q, want %q", progress.location, want)
	}
	if progress.rowsAtLocation != 0 {
		t.Fatalf("the location followed %d progress rows, want none", progress.rowsAtLocation)
	}
	if result.LogLocation != want {
		t.Fatalf("result location = %q, want %q", result.LogLocation, want)
	}
}

// Every block of one operation runs inside the same controller runtime, so
// the operation locates it once before it registers rather than once per
// block, and every block launches that one runtime.
func TestAnOperationLocatesItsRuntimeOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab", "artifact-server-spare")
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if h.setup.reads != 1 {
		t.Fatalf("the controller runtime was located %d times", h.setup.reads)
	}
	if len(h.capability.applies) != 2 || len(h.guard.launched) != 2 || h.guard.launched[0].Digest != h.guard.launched[1].Digest {
		t.Fatalf("applied %v launching %+v", h.capability.applies, h.guard.launched)
	}
}

// A removal proves what it is about to take back and then takes it back, both
// in the one runtime it located however many blocks it covers.
func TestARemovalLocatesItsRuntimeOnce(t *testing.T) {
	t.Parallel()
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{definition("alpha"), definition("bravo")})
	h.reconfigure(func(c *TestConfig) { c.Options.Concurrency = 2 })
	h.capability.outcomeFor = map[string]Result{
		"alpha": {Outcome: reconciliation.OutcomeUnknown},
		"bravo": {Outcome: reconciliation.OutcomeUnknown},
	}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: "lab", SkipConfirmation: true}); err == nil {
		t.Fatal("an unknown outcome reported success")
	}
	applied := h.setup.reads
	h.capability.outcomeFor = nil
	h.capability.observations = []Observation{{Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectPartial}, {Effect: reconciliation.EffectPartial}}
	if _, err := h.service.Destroy(context.Background(), DestroyRequest{ContextName: "lab", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if located := h.setup.reads - applied; located != 1 {
		t.Fatalf("the removal located its runtime %d times, want once to prove and remove", located)
	}
	if len(h.capability.observes) != 4 || len(h.capability.destroys) != 2 {
		t.Fatalf("observed %v and destroyed %v", h.capability.observes, h.capability.destroys)
	}
}

func TestApplyResultsDescribeDurableAttemptsAndOutcomes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeFailed}, {Outcome: reconciliation.OutcomeChanged}}
	_, _ = h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Blocks) != 1 || result.Blocks[0].Attempts != 2 || result.Blocks[0].Outcome != "changed" {
		t.Fatalf("blocks = %+v", result.Blocks)
	}
	settled, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil {
		t.Fatal(err)
	}
	if settled.Blocks[0].Attempts != 2 || settled.Blocks[0].Outcome != "changed" {
		t.Fatalf("settled blocks = %+v", settled.Blocks)
	}
}

func TestUnknownApplyResultNamesItsRecovery(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	h.capability.outcomes = []Result{{Outcome: reconciliation.OutcomeUnknown}}
	result, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err == nil {
		t.Fatal("unknown apply succeeded")
	}
	if result == nil || len(result.Blocks) != 1 {
		t.Fatalf("result = %+v", result)
	}
	block := result.Blocks[0]
	if block.Attempts != 1 || block.Outcome != "unknown" || block.Unresolved == nil || block.Unresolved.Reason == "" || block.Unresolved.Remedy == "" {
		t.Fatalf("block = %+v", block)
	}
}

func (c *testCapability) keptDeclared(block reconciliation.Block) (KeptDeclaration, bool, bool) {
	declaration, set := c.declared[block.ID]
	return declaration, c.keptOnline[block.ID], set
}

func (c *testCapability) Facts(block reconciliation.Block) (Facts, error) {
	if c.factsErr != nil {
		return ownFacts(c, block), c.factsErr
	}
	return doubleFacts(c, block)
}

func (*testCapability) FieldCoverage() []FieldCoverage { return nil }
