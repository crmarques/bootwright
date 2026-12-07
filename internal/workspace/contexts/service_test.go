package contexts_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/desiredstate/customplaybooks"
	"github.com/crmarques/bootwright/internal/desiredstate/yamlstream"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/environment"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/contextguard"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const pristineEvidence = `{"version":1,"operation":"none","ownership":"none"}`

const orphanAction = "delete, abandoning the objects bootwright status --context example and bootwright diff --context example list, freeing the exclusive keys the plan names, and removing any custodied cluster kubeconfig (export it first with bootwright cluster kubeconfig --context example --name <cluster>)" + retainedAction + orphanNameWarning

const lostAction = "delete with orphaned objects that cannot be listed (its directory is gone)" + retainedAction + orphanNameWarning

const unreadableAction = "delete with orphaned objects that cannot be listed (its mutation evidence cannot be read), removing any custodied cluster kubeconfig (export it first with bootwright cluster kubeconfig --context example --name <cluster>)" + retainedAction + orphanNameWarning

const orphanNameWarning = " (remove the abandoned objects by hand and never use the same context name for a context again, on this controller or on another that shares a provider host)"

const retainedAction = ", and leaving on their hosts the native-side material those objects retain outside the keyring (Ceph keys and bootstrap material, erase custody and any installer work area), which goes only with them"

const environmentInput = `apiVersion: bootwright.io/v1alpha1
kind: Environment
metadata:
  name: example

spec:
  controller: {machineRef: controller}

  domains:
    base: example.test
`

const controllerInput = `apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata: {name: controller}
spec:
  os: {provided: {}}
  access: {local: {}}
`

type repository struct {
	t              *testing.T
	addsTo         string
	kept           contexts.KeptInputChange
	registry       contexts.Registry
	selection      contexts.Selection
	configurations map[string][]byte
	configInput    []byte
	calls          []string
	locked         bool
	leased         bool
	create         bool
	roots          []string
	evidence       map[string][]byte
	operationIndex map[string][]byte
	damage         []contexts.Damage
	current        map[string]contexts.CurrentOperation
	published      map[string]desiredstate.Sources
	revisions      int
	failure        string
	failureErr     error
	cancelAt       string
	cancel         context.CancelFunc
	emptyCallback  bool
	confirmed      string
	reservations   map[string][]string
	workAreas      map[string][]contexts.WorkArea
	owned          map[string][]contexts.OwnedObject
	ownedErr       error
	remains        map[string]reconciliation.Remains
	remainsErr     error
	deletion       string
	lost           string
	controller     []string
	updatePlan     *contexts.UpdatePlan
	deletionPlan   *contexts.DeletionPlan
	unreadable     error
	// shared marks an inspection: the shared root lock, under which every
	// write is a defect of the service.
	shared bool
	// confirming runs as a confirmation is given, with no lock held, so a
	// test can change the store between a prompt and its confirmation.
	confirming func()
}

func newRepository(t *testing.T) *repository {
	return &repository{t: t, registry: contexts.Registry{Version: contexts.RegistryVersion, Contexts: []contexts.Record{}}, configurations: map[string][]byte{}, evidence: map[string][]byte{}, published: map[string]desiredstate.Sources{}, failureErr: contexts.StateError("synthetic repository failure")}
}

func cloneRegistry(reg contexts.Registry) contexts.Registry {
	reg.Contexts = slices.Clone(reg.Contexts)
	return reg
}

func copySources(input desiredstate.Sources) desiredstate.Sources {
	return desiredstate.Sources{Roots: slices.Clone(input.Roots), Files: slices.Clone(input.Files), Markers: slices.Clone(input.Markers)}
}

func (r *repository) step(ctx context.Context, stage string) error {
	r.t.Helper()
	r.calls = append(r.calls, stage)
	if stage == r.cancelAt {
		r.cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if stage == r.failure {
		return r.failureErr
	}
	return nil
}

func (r *repository) CheckInputDirectory(ctx context.Context, path string) error {
	if r.locked || path == "" {
		r.t.Fatal("invalid state-root preflight")
	}
	return r.step(ctx, "preflight")
}

func (r *repository) CheckInputFile(ctx context.Context, path string) error {
	return r.CheckInputDirectory(ctx, filepath.Dir(path))
}

func (r *repository) ReadInputs(context.Context, string) (desiredstate.Sources, error) {
	r.t.Fatal("context management used the inspection input port")
	return desiredstate.Sources{}, nil
}

func (r *repository) View(ctx context.Context) (contexts.Registry, []contexts.Damage, error) {
	if r.locked {
		r.t.Fatal("read-only view was called inside a mutation")
	}
	if err := r.step(ctx, "view"); err != nil {
		return contexts.Registry{}, nil, err
	}
	return cloneRegistry(r.registry), slices.Clone(r.damage), nil
}

func (r *repository) Transact(ctx context.Context, create bool, roots []string, fn func(contexts.Transaction) error) error {
	if r.locked {
		r.t.Fatal("nested transaction")
	}
	if err := r.step(ctx, "transaction"); err != nil {
		return err
	}
	r.create, r.roots = create, slices.Clone(roots)
	if r.emptyCallback {
		return nil
	}
	r.locked = true
	defer func() { r.locked, r.leased = false, false }()
	return fn(transaction{r})
}

// TransactDeletion records the one context its deletion scopes and otherwise
// behaves as Transact, so a deletion's stages read as every transaction's do.
func (r *repository) TransactDeletion(ctx context.Context, name string, fn func(contexts.Transaction) error) error {
	r.deletion = name
	return r.Transact(ctx, false, nil, fn)
}

// Inspect takes the shared hold a command presents its plan from, scoped to
// one deletion when name is set, and refuses every write under it.
func (r *repository) Inspect(ctx context.Context, name string, fn func(contexts.Transaction) error) error {
	if r.locked {
		r.t.Fatal("nested transaction")
	}
	if err := r.step(ctx, "inspection"); err != nil {
		return err
	}
	if name != "" {
		r.deletion = name
	}
	r.locked, r.shared = true, true
	defer func() { r.locked, r.leased, r.shared = false, false, false }()
	return fn(transaction{r})
}

// lostRefusal is a repository's refusal of a ready context whose directory is
// gone, as the store reports it.
type lostRefusal struct{ failure error }

func (e lostRefusal) Error() string { return e.failure.Error() }

func (e lostRefusal) Unwrap() error { return e.failure }

func (lostRefusal) Is(target error) bool { return target == contexts.ErrLostContext }

type transaction struct{ r *repository }

func (tx transaction) requireLock() {
	tx.r.t.Helper()
	if !tx.r.locked {
		tx.r.t.Fatal("transaction operation escaped the root lock")
	}
}

func (tx transaction) requireWrite() {
	tx.r.t.Helper()
	tx.requireLock()
	if tx.r.shared {
		tx.r.t.Fatal("a write escaped into the shared inspection")
	}
}

func (tx transaction) Registry() contexts.Registry {
	tx.requireLock()
	tx.r.calls = append(tx.r.calls, "registry")
	return cloneRegistry(tx.r.registry)
}

func (tx transaction) Reserve(ctx context.Context, name, directory string, data []byte) (contexts.Record, error) {
	tx.requireWrite()
	if err := tx.r.step(ctx, "reserve"); err != nil {
		return contexts.Record{}, err
	}
	for _, record := range tx.r.registry.Contexts {
		if record.Name == name {
			if record.Mode != contexts.Initializing || !reflect.DeepEqual(tx.r.configurations[record.Name], data) {
				return contexts.Record{}, contexts.StateError("pending init differs")
			}
			record.EnvironmentDirectory = directory
			return record, nil
		}
	}
	config, err := contexts.ParseConfiguration(name, data)
	if err != nil {
		return contexts.Record{}, err
	}
	record := contexts.Record{Name: name, Mode: contexts.Initializing, EnvironmentDirectory: directory, SecretStoreType: config.SecretStore.Type}
	tx.r.evidence[name] = []byte(pristineEvidence)
	tx.r.configurations[name] = slices.Clone(data)
	tx.r.registry.Contexts = append(tx.r.registry.Contexts, record)
	return record, nil
}

func (tx transaction) Configuration(ctx context.Context, name string) ([]byte, error) {
	tx.requireLock()
	if err := tx.r.step(ctx, "configuration"); err != nil {
		return nil, err
	}
	return slices.Clone(tx.r.configurations[name]), nil
}

func (tx transaction) InitializeSecrets(ctx context.Context, name string, callback func(secretstore.Area) error) error {
	tx.requireWrite()
	tx.r.leased = true
	if err := tx.r.step(ctx, "initialize"); err != nil {
		return err
	}
	return callback(nil)
}

func (tx transaction) MutationState(ctx context.Context, name string) ([]byte, error) {
	tx.requireLock()
	if err := tx.r.step(ctx, "lease"); err != nil {
		return nil, err
	}
	if name == tx.r.lost {
		return nil, lostRefusal{contexts.LostContext(name, "contexts/"+name, "no such file or directory")}
	}
	tx.r.leased = true
	if tx.r.unreadable != nil {
		return nil, tx.r.unreadable
	}
	return slices.Clone(tx.r.evidence[name]), nil
}

func (tx transaction) OperationIndex(_ context.Context, name string) ([]byte, error) {
	tx.requireLock()
	return slices.Clone(tx.r.operationIndex[name]), nil
}

func (tx transaction) CurrentOperation(_ context.Context, name string) (*contexts.CurrentOperation, error) {
	tx.requireLock()
	if current, held := tx.r.current[name]; held {
		return &current, nil
	}
	return nil, nil
}

func (tx transaction) SelectedInputs(_ context.Context, name string) (desiredstate.Sources, error) {
	tx.requireLock()
	for _, record := range tx.r.registry.Contexts {
		if record.Name == name {
			if input, exists := tx.r.published[record.Revision]; exists {
				return copySources(input), nil
			}
			return desiredstate.Sources{}, contexts.MissingInput(name)
		}
	}
	return desiredstate.Sources{}, contexts.AbsentContext(name)
}

func (tx transaction) Publish(ctx context.Context, name, directory string, input desiredstate.Sources, _ contexts.SelectionSummary) (string, error) {
	tx.requireWrite()
	if !tx.r.leased {
		tx.r.t.Fatal("publication escaped the context lease")
	}
	if err := tx.r.step(ctx, "publish"); err != nil {
		return "", err
	}
	if directory == "" || name == "" {
		tx.r.t.Fatal("publication omitted identity")
	}
	tx.r.revisions++
	revision := fmt.Sprintf("rev-%032x", tx.r.revisions)
	tx.r.published[revision] = copySources(input)
	return revision, nil
}

// CheckControllerInput records the controller Machine an update's input names
// and refuses as an injected failure at "controller" does.
func (tx transaction) CheckControllerInput(ctx context.Context, name, machine string) error {
	tx.requireLock()
	tx.r.controller = []string{name, machine}
	return tx.r.step(ctx, "controller")
}

// Unchanged reports input equal to what the selected revision published, by
// roots, paths, categories, bytes and Environment directory. A revision this
// double never published is unknown to it, so it is never unchanged.
func (tx transaction) Unchanged(ctx context.Context, name, directory string, input desiredstate.Sources) (bool, error) {
	tx.requireLock()
	if err := tx.r.step(ctx, "unchanged"); err != nil {
		return false, err
	}
	for _, record := range tx.r.registry.Contexts {
		if record.Name != name {
			continue
		}
		published, found := tx.r.published[record.Revision]
		return found && record.EnvironmentDirectory == directory && sameSources(published, input), nil
	}
	return false, nil
}

func sameSources(a, b desiredstate.Sources) bool {
	same := func(x, y []desiredstate.SourceFile) bool {
		return slices.EqualFunc(x, y, func(p, q desiredstate.SourceFile) bool {
			return p.Path() == q.Path() && string(p.Bytes()) == string(q.Bytes())
		})
	}
	return slices.Equal(a.Roots, b.Roots) && same(a.Files, b.Files) && same(a.Markers, b.Markers)
}

func (tx transaction) HostReservations(ctx context.Context, name string) ([]string, error) {
	tx.requireLock()
	if err := tx.r.step(ctx, "reservations"); err != nil {
		return nil, err
	}
	return slices.Clone(tx.r.reservations[name]), nil
}

func (tx transaction) ExclusiveHostReservations(_ context.Context, name string) ([]string, error) {
	tx.requireLock()
	return slices.DeleteFunc(slices.Clone(tx.r.reservations[name]), func(key string) bool { return strings.HasPrefix(key, "media:") }), nil
}

func (tx transaction) OwnedObjects(_ context.Context, name string) ([]contexts.OwnedObject, error) {
	tx.requireLock()
	if !tx.r.leased {
		tx.r.t.Fatal("owned objects read without the context lease")
	}
	return slices.Clone(tx.r.owned[name]), tx.r.ownedErr
}

func (tx transaction) Remains(_ context.Context, name string) (reconciliation.Remains, error) {
	tx.requireLock()
	return tx.r.remains[name], tx.r.remainsErr
}

func (tx transaction) InstallerWorkAreas(_ context.Context, name string) ([]contexts.WorkArea, error) {
	tx.requireLock()
	return slices.Clone(tx.r.workAreas[name]), nil
}

func (tx transaction) Delete(ctx context.Context, record contexts.Record) error {
	tx.requireWrite()
	if err := tx.r.step(ctx, "delete"); err != nil {
		return err
	}
	tx.r.registry.Contexts = slices.DeleteFunc(tx.r.registry.Contexts, func(r contexts.Record) bool { return r.Name == record.Name })
	delete(tx.r.configurations, record.Name)
	delete(tx.r.reservations, record.Name)
	return nil
}

func (tx transaction) Commit(ctx context.Context, reg contexts.Registry) error {
	tx.requireWrite()
	if err := tx.r.step(ctx, "commit"); err != nil {
		return err
	}
	tx.r.registry = cloneRegistry(reg)
	return nil
}

type directoryReader func(context.Context, string) (desiredstate.Sources, error)

func (f directoryReader) ReadDirectory(ctx context.Context, path string) (desiredstate.Sources, error) {
	return f(ctx, path)
}

type compilerFunc func(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error)

func (f compilerFunc) Compile(ctx context.Context, sources desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	return f(ctx, sources)
}

type guard struct{ r *repository }

func (g guard) Check(ctx context.Context, data []byte, current *contexts.CurrentOperation) (contexts.Disposition, error) {
	if !g.r.locked || !g.r.leased {
		g.r.t.Fatal("mutation guard ran outside root lock and context lease")
	}
	if err := g.r.step(ctx, "guard"); err != nil {
		return contexts.Disposition{}, err
	}
	return (contextguard.Guard{}).Check(ctx, data, current)
}

type confirmer struct{ r *repository }

func (confirmer) Interactive() bool { return true }

func (c confirmer) Confirm(ctx context.Context, asked confirm.Question) error {
	action, name := "update", asked.Context
	if asked.Kind == confirm.DeleteContext {
		action = asked.Detail
	}
	lost := action == lostAction && name == c.r.lost
	if c.r.locked || !slices.Contains(c.r.calls, "inspection") || !lost && c.r.unreadable == nil && !slices.Contains(c.r.calls, "guard") {
		c.r.t.Fatal("confirmation held a lock or preceded the inspected mutation safeguards", c.r.calls)
	}
	if c.r.confirming != nil {
		c.r.confirming()
	}
	named := (len(c.r.workAreas) != 0 || len(c.r.owned[name]) != 0) && strings.HasPrefix(action, "delete, abandoning") || len(c.r.remains) != 0 && strings.HasPrefix(action, "delete, leaving")
	named = named || errors.Is(c.r.ownedErr, contexts.ErrUnreadableEvidence) && strings.Contains(action, "its owned inventory cannot be read")
	if name == "" || action != "update" && action != "delete" && action != orphanAction && action != unreadableAction && !lost && !named {
		c.r.t.Fatal("unexpected confirmation request", action, name)
	}
	if len(c.r.calls) == 0 || c.r.calls[len(c.r.calls)-1] != "present" {
		c.r.t.Fatal("confirmation was not immediately preceded by its plan", c.r.calls)
	}
	c.r.confirmed = action
	return c.r.step(ctx, "confirm")
}

// presenter records each plan it is shown, after every safeguard an
// inspection ran and with no lock held, and fails as an injected failure at
// "present" does.
type presenter struct{ r *repository }

func (p presenter) PresentUpdate(ctx context.Context, plan contexts.UpdatePlan) error {
	if p.r.locked || !slices.Contains(p.r.calls, "inspection") || !slices.Contains(p.r.calls, "guard") || !slices.Contains(p.r.calls, "unchanged") {
		p.r.t.Fatal("the update plan preceded its safeguards", p.r.calls)
	}
	p.r.updatePlan = &plan
	return p.r.step(ctx, "present")
}

func (p presenter) PresentDeletion(ctx context.Context, plan contexts.DeletionPlan) error {
	if p.r.locked || !slices.Contains(p.r.calls, "inspection") || !slices.Contains(p.r.calls, "reservations") {
		p.r.t.Fatal("the deletion plan preceded its safeguards", p.r.calls)
	}
	p.r.deletionPlan = &plan
	return p.r.step(ctx, "present")
}

// reservedPlaybook declares a disabled CustomPlaybook, which admission accepts
// with one api.deferred warning.
const reservedPlaybook = "apiVersion: bootwright.io/v1alpha1\nkind: CustomPlaybook\nmetadata: {name: reserved}\nspec:\n  enabled: false\n  gates: machines\n  playbook: playbooks/site.yaml\n  target: {machines: [controller]}\n"

func sourceFixture(directory string) desiredstate.Sources {
	return desiredstate.Sources{Roots: []string{directory}, Files: []desiredstate.SourceFile{
		desiredstate.NewSourceFile(filepath.Join(directory, "environment.yaml"), []byte(environmentInput)),
		desiredstate.NewSourceFile(filepath.Join(directory, "controller.yaml"), []byte(controllerInput)),
	}}
}

func service(t *testing.T, r *repository, input desiredstate.Sources) contexts.Service {
	t.Helper()
	return serviceWith(t, r, input, confirmer{r}, presenter{r})
}

// serviceWith is service with the confirmer and presenter it binds, either of
// which may be absent.
func serviceWith(t *testing.T, r *repository, input desiredstate.Sources, confirmation confirm.Confirmer, presentation contexts.Presenter) contexts.Service {
	t.Helper()
	realCompiler := compilation.NewCompiler(yamlstream.Parser{}, nil,
		compilation.Rules{Normalize: environment.Normalize, Validate: testEnvironmentValidate},
		compilation.Rules{Normalize: secrets.Normalize, ValidateAuthored: secrets.ValidateAuthored, Validate: secrets.Validate},
		compilation.Rules{ValidateAuthored: customplaybooks.ValidateAuthored, ValidatePartial: customplaybooks.ValidatePartial, Validate: customplaybooks.Validate})
	reader := directoryReader(func(ctx context.Context, path string) (desiredstate.Sources, error) {
		if r.locked || slices.Contains(r.calls, "transaction") || slices.Contains(r.calls, "view") || !slices.Contains(r.calls, "preflight") {
			t.Fatal("input acquisition must follow read-only preflight and precede repository access")
		}
		if len(input.Roots) == 1 && path != input.Roots[0] {
			t.Fatal("directory request changed", path)
		}
		if err := r.step(ctx, "read"); err != nil {
			return desiredstate.Sources{}, err
		}
		return copySources(input), nil
	})
	compiler := compilerFunc(func(ctx context.Context, sources desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
		if r.locked && r.leased && !r.shared {
			for _, record := range r.registry.Contexts {
				if reflect.DeepEqual(sources, r.published[record.Revision]) {
					return realCompiler.Compile(ctx, sources)
				}
			}
			t.Fatal("only previously selected frozen input may be recompiled under the lease")
		}
		if r.locked || slices.Contains(r.calls, "transaction") || slices.Contains(r.calls, "view") {
			t.Fatal("compilation followed repository access")
		}
		if err := r.step(ctx, "compile"); err != nil {
			return nil, nil, err
		}
		return realCompiler.Compile(ctx, sources)
	})
	configured := options(r)
	configured.Presenter = presentation
	return contexts.New(reader, compiler, r, guard{r}, confirmation, configured)
}

func existingRepository(t *testing.T) *repository {
	r := newRepository(t)
	r.registry = contexts.Registry{Version: contexts.RegistryVersion, Contexts: []contexts.Record{{Name: "example", EnvironmentDirectory: "/synthetic/input", Revision: "rev-00000000000000000000000000000001", Mode: contexts.Ready}}}
	r.evidence["example"] = []byte(pristineEvidence)
	r.selection = contexts.Selection{Version: contexts.SelectionVersion, Name: "example"}
	r.configurations["example"] = contexts.DefaultConfiguration("example").Canonical()
	r.revisions = 1
	return r
}

func requireRemediation(t *testing.T, err error, fragment string) {
	t.Helper()
	for _, diagnostic := range diagnostics.Of(err) {
		if strings.Contains(diagnostic.Remediation, fragment) {
			return
		}
	}
	t.Fatalf("wanted remediation naming %q, got %#v", fragment, diagnostics.Of(err))
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Code == code {
			return
		}
	}
	t.Fatalf("wanted %s, got %v: %#v", code, err, diagnostics.Of(err))
}

func TestInitCompilesBeforeTransactionAndPublishesOriginalAcquisition(t *testing.T) {
	r := newRepository(t)
	input := sourceFixture("/synthetic/input")
	env := environmentInput + `
  defaults:
    Secret:
      type: opaque
      source:
        contextStore: {}
`
	input.Files[0] = desiredstate.NewSourceFile(input.Files[0].Path(), []byte(env))
	input.Files = append(input.Files,
		desiredstate.NewSourceFile(filepath.Join(input.Roots[0], "declared.yaml"), []byte("apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n  name: material\n\nspec: {}\n")),
		desiredstate.NewSourceFile(filepath.Join(input.Roots[0], "reserved.yaml"), []byte(reservedPlaybook)))
	input.Markers = []desiredstate.SourceFile{desiredstate.NewSourceFile("/synthetic/input/add-ons/_store/example/.bootwright-addon", []byte("example\n"))}
	got, err := service(t, r, input).Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if got.Counts != (compilation.Counts{FilesSeen: 4, ObjectsDecoded: 4}) || got.FilesCopied != 5 || len(got.Diagnostics) != 1 || got.Diagnostics[0].Source.Path != "/synthetic/input/reserved.yaml" {
		t.Fatalf("admission result lost counts or warnings: %#v", got)
	}
	if !got.Context.Current || got.Context.Mode != contexts.Ready || got.Context.Name != "example" || !r.create || !reflect.DeepEqual(r.roots, []string{"/synthetic/input"}) {
		t.Fatal("publication omitted identity, selection or forbidden roots")
	}
	if !reflect.DeepEqual(r.calls, []string{"preflight", "read", "compile", "transaction", "registry", "reserve", "initialize", "publish", "registry", "commit", "select"}) {
		t.Fatal("init order", r.calls)
	}
	published := r.published[r.registry.Contexts[0].Revision]
	if !reflect.DeepEqual(published, input) || strings.Contains(string(published.Files[2].Bytes()), "source:") {
		t.Fatal("publication changed authored bytes or omitted part of the acquisition")
	}
}

func TestAdmissionChecksUseOnlyInspection(t *testing.T) {
	for _, mode := range []contexts.Mode{"", contexts.Ready, contexts.Initializing, contexts.Deleting} {
		t.Run(string(mode), func(t *testing.T) {
			r := newRepository(t)
			if mode == contexts.Ready {
				r = existingRepository(t)
			} else if mode != "" {
				r.registry.Contexts = []contexts.Record{{Name: "example", Mode: mode}}
			}
			before := cloneRegistry(r.registry)
			svc := service(t, r, sourceFixture("/synthetic/input"))
			init, initErr := svc.Init(t.Context(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input", Check: true})
			if mode == "" {
				if initErr != nil || init == nil || !init.Checked || !init.InputChanged || init.FilesCopied != 0 {
					t.Fatalf("unused-name admission = %+v (%v)", init, initErr)
				}
			} else if init != nil || initErr == nil {
				t.Fatalf("existing or reserved name admitted: %+v (%v)", init, initErr)
			}
			update, updateErr := svc.Update(t.Context(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", Check: true})
			if mode == contexts.Ready {
				if updateErr != nil || update == nil || !update.Checked || !update.InputChanged || update.FilesCopied != 0 {
					t.Fatalf("update check = %+v (%v)", update, updateErr)
				}
			} else if update != nil || updateErr == nil {
				t.Fatalf("update admitted an unavailable context: %+v (%v)", update, updateErr)
			}
			if !reflect.DeepEqual(before, r.registry) || !slices.Contains(r.calls, "inspection") ||
				slices.Contains(r.calls, "transaction") || slices.Contains(r.calls, "present") || slices.Contains(r.calls, "select") {
				t.Fatalf("admission affected durable state: %v", r.calls)
			}
		})
	}
}

func TestInvalidAdmissionAndNamesNeverStartTransaction(t *testing.T) {
	for _, operation := range []string{"init", "update"} {
		for _, invalid := range []string{"name", "syntax", "duplicate-environment", "preflight", "read", "compile", "canceled-preflight", "canceled-read", "canceled-compile", "empty-roots"} {
			t.Run(operation+"/"+invalid, func(t *testing.T) {
				r := newRepository(t)
				input := sourceFixture("/synthetic/input")
				name := "example"
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				switch invalid {
				case "name":
					name = "../invalid"
				case "syntax":
					input.Files[0] = desiredstate.NewSourceFile(input.Files[0].Path(), []byte("["))
				case "duplicate-environment":
					input.Files = append(input.Files, desiredstate.NewSourceFile("/synthetic/input/duplicate.yaml", []byte(environmentInput)))
				case "preflight", "read", "compile":
					r.failure = invalid
				case "canceled-preflight", "canceled-read", "canceled-compile":
					r.cancelAt, r.cancel = strings.TrimPrefix(invalid, "canceled-"), cancel
				case "empty-roots":
					input.Roots = nil
				}
				s := service(t, r, input)
				var got *contexts.AdmissionResult
				var err error
				if operation == "init" {
					got, err = s.Init(ctx, contexts.InitRequest{Name: name, InputDirectory: "/synthetic/input"})
				} else {
					got, err = s.Update(ctx, contexts.UpdateRequest{Name: name, InputDirectory: "/synthetic/input"})
				}
				if got != nil || err == nil || slices.Contains(r.calls, "transaction") || slices.Contains(r.calls, "view") {
					t.Fatalf("invalid admission reached storage: %#v %v %v", got, err, r.calls)
				}
				if invalid == "name" && len(r.calls) != 0 || invalid == "read" && slices.Contains(r.calls, "compile") {
					t.Fatal("earlier failure reached a later stage", r.calls)
				}
				if strings.HasPrefix(invalid, "canceled-") && !errors.Is(err, context.Canceled) {
					t.Fatal("cancellation was lost", err)
				}
			})
		}
	}
}

// An update decides and presents its plan from a shared inspection, asks with
// no lock held, then proves the same decision again under the exclusive hold
// and its lease before it publishes.
func TestUpdatePreservesIdentityAndSelectionAndConfirmsBetweenItsHolds(t *testing.T) {
	r := existingRepository(t)
	r.selection = contexts.Selection{Version: contexts.SelectionVersion, Name: "other"}
	r.registry.Contexts = append(r.registry.Contexts, contexts.Record{Name: "other", EnvironmentDirectory: "/synthetic/other", Revision: "rev-00000000000000000000000000000002", Mode: contexts.Ready})
	before := cloneRegistry(r.registry)
	got, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
	if err != nil || got.Context.Name != before.Contexts[0].Name || got.Context.Current || r.selection.Name != "other" || r.registry.Contexts[0].Revision == before.Contexts[0].Revision || !reflect.DeepEqual(r.registry.Contexts[1], before.Contexts[1]) || r.create {
		t.Fatalf("update changed unrelated state: %#v %v", got, err)
	}
	if !reflect.DeepEqual(r.calls, []string{"preflight", "read", "compile", "inspection", "registry", "lease", "guard", "unchanged", "present", "confirm",
		"transaction", "registry", "lease", "guard", "unchanged", "publish", "registry", "commit"}) {
		t.Fatal("update order", r.calls)
	}
}

// retiredIndexRemedy is the exit a store names when it proves a context's
// evidence unreadable itself, as the operation index of the retired Ceph
// qualification fixture is.
const retiredIndexRemedy = "dispose or clean up the fixture and destroy the context with the build that prepared it, then bootwright context delete --name example --purge; only if that build is unavailable, bootwright context delete --name example --purge --allow-orphans, which abandons its Machines, disks and reserved keyring bindings"

func retiredIndex() error {
	return errors.Join(contexts.ErrUnreadableEvidence, diagnostics.NewFailureWithRemediation("lifecycle.state",
		"context example holds the operation index of the retired Ceph qualification fixture, which this build cannot read", "", retiredIndexRemedy))
}

// Evidence the store itself proves unreadable refuses an update and a default
// deletion with the exit it names, under the lease and before anything is
// presented, and only the orphan acknowledgement deletes the context.
func TestEvidenceTheStoreProvesUnreadableRefusesWithItsOwnExit(t *testing.T) {
	for _, evidence := range []string{pristineEvidence, `{"version":1,"operation":"applied","ownership":"retained"}`} {
		for _, command := range []string{"update", "delete"} {
			r := existingRepository(t)
			r.evidence["example"] = []byte(evidence)
			r.unreadable = retiredIndex()
			before := cloneRegistry(r.registry)
			var err error
			code := "context.state"
			if command == "update" {
				_, err = service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true})
			} else {
				code = "context.unsafe-delete"
				_, err = service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != code || reported[0].Remediation != retiredIndexRemedy || !reflect.DeepEqual(r.registry, before) ||
				slices.Contains(r.calls, "guard") || slices.Contains(r.calls, "present") || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
				t.Fatalf("%s over a retired index = %#v: %v", command, reported, r.calls)
			}
		}
		r := existingRepository(t)
		r.evidence["example"] = []byte(evidence)
		r.unreadable = retiredIndex()
		got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true})
		if err != nil || got == nil || got.Outcome != "deleted" || !got.OrphansAbandoned || len(r.registry.Contexts) != 0 || r.confirmed != unreadableAction {
			t.Fatalf("the acknowledged deletion over a retired index = %#v (%v)", got, err)
		}
		if plan := r.deletionPlan; plan == nil || plan.Abandons != contexts.AbandonsUnlisted || plan.Reason != "its mutation evidence cannot be read" {
			t.Fatalf("the acknowledged deletion presented %+v", plan)
		}
	}
}

func TestProtectedStatesRefuseRecreationAndUnsafeUpdateOrDelete(t *testing.T) {
	for _, operation := range []string{"pending", "failed", "unknown", "applied", "none"} {
		for _, ownership := range []string{"none", "retained"} {
			if operation == "none" && ownership == "none" {
				continue
			}
			for _, command := range []string{"init", "update", "delete"} {
				t.Run(operation+"/"+ownership+"/"+command, func(t *testing.T) {
					r := existingRepository(t)
					before := cloneRegistry(r.registry)
					data := []byte(`{"version":1,"operation":"` + operation + `","ownership":"` + ownership + `"}`)
					r.evidence["example"] = data
					s := service(t, r, sourceFixture("/synthetic/input"))
					var succeeded bool
					var err error
					switch command {
					case "init":
						result, failure := s.Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"})
						succeeded, err = result != nil, failure
					case "update":
						result, failure := s.Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true})
						succeeded, err = result != nil, failure
					case "delete":
						result, failure := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
						succeeded, err = result != nil, failure
					}
					allowed := command == "update" && (operation == "none" || operation == "applied")
					if allowed {
						if !succeeded || err != nil || r.registry.Contexts[0].Name != "example" || !reflect.DeepEqual(r.evidence["example"], data) {
							t.Fatal("allowed update changed identity or mutation evidence", err)
						}
					} else if succeeded || err == nil || !reflect.DeepEqual(r.registry, before) || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
						t.Fatal("protected state reached mutation or confirmation", err, r.calls)
					}
				})
			}
		}
	}
}

// Evidence the guard cannot read, and a live lease, never let a command
// through: init refuses the existing name, and an update and a default
// deletion refuse unreadable evidence naming status and the orphan
// acknowledgement as the one exit, while a live lease refuses before the
// guard reads anything.
func TestMissingCorruptAndLiveLeaseEvidenceCannotBeOverridden(t *testing.T) {
	const exit = "bootwright context delete --name example --purge --allow-orphans"
	for _, failure := range []string{"missing", "corrupt", "unsupported", "lease"} {
		for _, command := range []string{"init", "update", "delete"} {
			t.Run(failure+"/"+command, func(t *testing.T) {
				r := existingRepository(t)
				id := r.registry.Contexts[0].Name
				switch failure {
				case "missing":
					delete(r.evidence, id)
				case "corrupt":
					r.evidence[id] = []byte("{")
				case "unsupported":
					r.evidence[id] = []byte(`{"version":1,"operation":"future","ownership":"none"}`)
				case "lease":
					r.failure = "lease"
				}
				s := service(t, r, sourceFixture("/synthetic/input"))
				var succeeded bool
				var err error
				switch command {
				case "init":
					got, failure := s.Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"})
					succeeded, err = got != nil, failure
				case "update":
					got, failure := s.Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true})
					succeeded, err = got != nil, failure
				case "delete":
					got, failure := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
					succeeded, err = got != nil, failure
				}
				if succeeded || err == nil || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
					t.Fatal("override bypassed missing safety proof", err, r.calls)
				}
				if failure == "lease" && slices.Contains(r.calls, "guard") {
					t.Fatal("live lease failure reached the guard")
				}
				if failure == "lease" || command == "init" {
					return
				}
				code := map[string]string{"update": "context.state", "delete": "context.unsafe-delete"}[command]
				requireCode(t, err, code)
				requireRemediation(t, err, "bootwright status --context example")
				requireRemediation(t, err, exit)
				if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != "the mutation evidence of context example is missing, corrupt or unsupported, so nothing proves what it owns" {
					t.Fatalf("the refusal over unreadable evidence = %#v", reported)
				}
			})
		}
	}
}

func invokeCommand(ctx context.Context, s contexts.Service, command string) (bool, error) {
	switch command {
	case "init":
		got, err := s.Init(ctx, contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"})
		return got != nil, err
	case "update":
		got, err := s.Update(ctx, contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
		return got != nil, err
	case "use":
		got, err := s.Use(ctx, contexts.UseRequest{Name: "example"})
		return got != nil, err
	case "list":
		got, err := s.List(ctx, contexts.ListRequest{})
		return got != nil, err
	case "current":
		got, err := s.Current(ctx, contexts.CurrentRequest{})
		return got != nil, err
	case "delete":
		got, err := s.Delete(ctx, contexts.DeleteRequest{Name: "example", Purge: true})
		return got != nil, err
	}
	panic("unknown test command")
}

func TestFailuresAndCancellationNeverClaimPublication(t *testing.T) {
	for _, command := range []string{"init", "update", "use", "list", "current", "delete"} {
		stages := map[string][]string{
			"init":    {"preflight", "read", "compile", "transaction", "reserve", "initialize", "publish", "commit"},
			"update":  {"preflight", "read", "compile", "transaction", "lease", "guard", "unchanged", "present", "confirm", "publish", "commit"},
			"use":     {"transaction", "select"},
			"list":    {"view"},
			"current": {"view"},
			"delete":  {"transaction", "lease", "guard", "reservations", "present", "confirm", "delete"},
		}[command]
		for _, stage := range stages {
			for _, cancelStage := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/canceled=%t", command, stage, cancelStage), func(t *testing.T) {
					r := existingRepository(t)
					if command == "init" {
						r = newRepository(t)
					}
					before := cloneRegistry(r.registry)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					if cancelStage {
						r.cancelAt, r.cancel = stage, cancel
					} else {
						r.failure = stage
					}
					succeeded, err := invokeCommand(ctx, service(t, r, sourceFixture("/synthetic/input")), command)
					if succeeded || err == nil || (command != "init" && !reflect.DeepEqual(r.registry, before)) || r.locked || r.leased {
						t.Fatal("failed command claimed publication or retained locks", err, r.calls)
					}
					if cancelStage && !errors.Is(err, context.Canceled) || !cancelStage && !errors.Is(err, r.failureErr) {
						t.Fatal("failure identity changed", err)
					}
					if stage != "publish" && stage != "delete" && stage != "commit" && (slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit")) {
						t.Fatal("earlier failure reached publication", r.calls)
					}
				})
			}
		}
	}
}

func TestCanceledAndUnresolvedCommandsHaveNoMutation(t *testing.T) {
	for _, command := range []string{"init", "update", "use", "list", "current", "delete"} {
		t.Run(command, func(t *testing.T) {
			r := existingRepository(t)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			got, err := invokeCommand(ctx, service(t, r, sourceFixture("/synthetic/input")), command)
			if got || !errors.Is(err, context.Canceled) || len(r.calls) != 0 {
				t.Fatal("pre-canceled command had effects", err, r.calls)
			}
		})
	}
	for _, command := range []string{"init", "update", "use", "delete"} {
		t.Run("empty-transaction/"+command, func(t *testing.T) {
			r := existingRepository(t)
			r.emptyCallback = true
			got, err := invokeCommand(context.Background(), service(t, r, sourceFixture("/synthetic/input")), command)
			if got || err == nil {
				t.Fatal("empty transaction result succeeded")
			}
			requireCode(t, err, "context.state")
		})
	}
	r := newRepository(t)
	s := service(t, r, sourceFixture("/synthetic/input"))
	listed, err := s.List(context.Background(), contexts.ListRequest{})
	if err != nil || listed.Contexts == nil || len(listed.Contexts) != 0 || !reflect.DeepEqual(r.calls, []string{"view"}) {
		t.Fatal("empty list did not remain read-only", err, r.calls)
	}
	if got, err := s.Current(context.Background(), contexts.CurrentRequest{}); got != nil || err == nil {
		t.Fatal("empty current selection succeeded")
	}
	r.calls = nil
	if got, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "missing"}); got != nil || err == nil || len(r.calls) != 0 {
		t.Fatal("delete without purge accessed repository", err, r.calls)
	}
	for _, command := range []string{"use", "delete"} {
		r.calls = nil
		got, err := invokeCommand(context.Background(), s, command)
		if got || err == nil || slices.Contains(r.calls, "lease") || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "commit") {
			t.Fatal("unknown target reached mutation", command, err, r.calls)
		}
	}
}

func TestIncompleteCompilerResultsNeverStartTransaction(t *testing.T) {
	for _, missing := range []string{"state", "report", "environment"} {
		t.Run(missing, func(t *testing.T) {
			r := newRepository(t)
			reader := directoryReader(func(context.Context, string) (desiredstate.Sources, error) {
				return sourceFixture("/synthetic/input"), nil
			})
			compiler := compilerFunc(func(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
				if missing == "state" {
					return nil, &compilation.Report{}, nil
				}
				if missing == "report" {
					return &compilation.State{}, nil, nil
				}
				return &compilation.State{}, &compilation.Report{}, nil
			})
			s := contexts.New(reader, compiler, r, guard{r}, confirmer{r}, options(r))
			if got, err := s.Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"}); got != nil || err == nil || !reflect.DeepEqual(r.calls, []string{"preflight"}) {
				t.Fatal("incomplete admission reached repository", got, err, r.calls)
			}
		})
	}
}

func TestMissingSafeguardsCannotBeReplacedByConfirmationFlags(t *testing.T) {
	for _, missing := range []string{"guard", "confirmer", "presenter"} {
		for _, command := range []string{"update", "delete"} {
			t.Run(missing+"/"+command, func(t *testing.T) {
				r := existingRepository(t)
				input := sourceFixture("/synthetic/input")
				reader := directoryReader(func(context.Context, string) (desiredstate.Sources, error) { return input, nil })
				compiler := compilation.NewCompiler(yamlstream.Parser{}, nil)
				var mutationGuard contexts.ContextMutationGuard = guard{r}
				var confirmation confirm.Confirmer = confirmer{r}
				configured := options(r)
				switch missing {
				case "guard":
					mutationGuard = nil
				case "confirmer":
					confirmation = nil
				case "presenter":
					configured.Presenter = nil
				}
				s := contexts.New(reader, compiler, r, mutationGuard, confirmation, configured)
				var succeeded bool
				var err error
				if command == "update" {
					got, failure := s.Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: missing == "guard"})
					succeeded, err = got != nil, failure
				} else {
					got, failure := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: missing == "guard"})
					succeeded, err = got != nil, failure
				}
				if succeeded || err == nil || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
					t.Fatal("missing capability reached publication", err, r.calls)
				}
				code := "context.state"
				if missing == "confirmer" {
					code = "runtime.internal"
				}
				requireCode(t, err, code)
				if reported := diagnostics.Of(err); missing == "presenter" && (len(reported) != 1 || reported[0].Message != "context plan presentation is not configured") {
					t.Fatalf("a confirmation without its plan refused with %#v", reported)
				}
			})
		}
	}
}

func TestUpdateMayChangeAcquisitionRootWithoutChangingEnvironmentIdentity(t *testing.T) {
	r := existingRepository(t)
	input := sourceFixture("/synthetic/input")
	input.Roots = []string{"/synthetic"}
	original := r.registry.Contexts[0]
	got, err := service(t, r, input).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic", SkipConfirmation: true})
	if err != nil || got.Context.Name != original.Name || r.registry.Contexts[0].EnvironmentDirectory != original.EnvironmentDirectory || !reflect.DeepEqual(r.roots, []string{"/synthetic"}) {
		t.Fatalf("equivalent Environment location changed identity: %#v %v", got, err)
	}
	if !reflect.DeepEqual(r.published[r.registry.Contexts[0].Revision].Roots, input.Roots) || slices.Contains(r.calls, "confirm") {
		t.Fatal("replacement acquisition was not preserved or --yes prompted")
	}
}

type selectionStore struct{ r *repository }

func (s selectionStore) Read(ctx context.Context) (contexts.Selection, error) {
	return s.r.selection, ctx.Err()
}

func (s selectionStore) Write(ctx context.Context, value contexts.Selection) error {
	if err := s.r.step(ctx, "select"); err != nil {
		return err
	}
	s.r.selection = value
	return nil
}

func (s selectionStore) Clear(ctx context.Context, expected contexts.Selection) error {
	if err := s.r.step(ctx, "clear"); err != nil {
		return err
	}
	if s.r.selection == expected {
		s.r.selection = contexts.Selection{}
	}
	return nil
}

type configurationReader struct{ r *repository }

func (c configurationReader) ReadFile(ctx context.Context, path string, maximum int) ([]byte, error) {
	if err := c.r.step(ctx, "read-config"); err != nil {
		return nil, err
	}
	return slices.Clone(c.r.configInput), nil
}

func options(r *repository) contexts.Options {
	return contexts.Options{Selection: selectionStore{r}, FileReader: configurationReader{r}, ValidateConfiguration: func(ctx context.Context, c contexts.Configuration) error {
		if c.SecretStore.Type != "local-keyring" {
			return contexts.ConfigurationError("unavailable implementation")
		}
		return ctx.Err()
	}, InitializeSecrets: func(ctx context.Context, record contexts.Record, area secretstore.Area) error { return ctx.Err() }, Presenter: presenter{r},
		AddsTo: func(ctx context.Context, name string, candidate desiredstate.Sources) string {
			if r.locked || r.leased || len(candidate.Files) == 0 {
				r.t.Fatalf("the addition was read locked=%v leased=%v for %q over %d files", r.locked, r.leased, name, len(candidate.Files))
			}
			return r.addsTo
		},
		KeptChanges: func(ctx context.Context, name string, candidate desiredstate.Sources) contexts.KeptInputChange {
			if r.locked || r.leased || len(candidate.Files) == 0 {
				r.t.Fatalf("the kept steps were read locked=%v leased=%v for %q over %d files", r.locked, r.leased, name, len(candidate.Files))
			}
			return r.kept
		}}
}

func TestDefaultInitThenFirstInputImport(t *testing.T) {
	r := newRepository(t)
	s := service(t, r, sourceFixture("/synthetic/input"))
	got, err := s.Init(context.Background(), contexts.InitRequest{Name: "example"})
	if err != nil || got == nil || got.Context.Mode != contexts.Ready || got.Context.Configured || !got.Context.Current || got.InputChanged || got.FilesCopied != 0 {
		t.Fatalf("default init: %+v %v", got, err)
	}
	if slices.Contains(r.calls, "preflight") || slices.Contains(r.calls, "read") || slices.Contains(r.calls, "compile") || !slices.Contains(r.calls, "initialize") {
		t.Fatal("default init acquired input or omitted encryption", r.calls)
	}
	if !reflect.DeepEqual(r.configurations[got.Context.Name], contexts.DefaultConfiguration("example").Canonical()) || r.selection.Name != got.Context.Name {
		t.Fatal("default configuration or pointer was not published")
	}
	r.calls = nil
	got, err = s.Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
	if err != nil || !got.Context.Configured || got.Context.Name != "example" || !got.InputChanged || !slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "initialize") {
		t.Fatal("first import failed to preserve configured identity", got, err, r.calls)
	}
}

func TestEquivalentConfigurationUpdateDoesNotPublishOrConfirm(t *testing.T) {
	r := existingRepository(t)
	r.configInput = contexts.DefaultConfiguration("example").Canonical()
	before := cloneRegistry(r.registry)
	got, err := service(t, r, desiredstate.Sources{}).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputFile: "context.yaml"})
	if err != nil || got == nil || got.InputChanged || !reflect.DeepEqual(before, r.registry) {
		t.Fatal("equivalent configuration changed state", got, err)
	}
	for _, forbidden := range []string{"preflight", "read", "compile", "lease", "guard", "confirm", "publish", "commit", "select"} {
		if slices.Contains(r.calls, forbidden) {
			t.Fatal("equivalent update had unnecessary effects", r.calls)
		}
	}
}

func TestSingleFileUpdateSharesTheMutationGuardAndConfirmation(t *testing.T) {
	const path = "/synthetic/input/bundle.yaml"
	for _, pending := range []bool{false, true} {
		r := existingRepository(t)
		input := sourceFixture("/synthetic/input")
		r.configInput = input.Files[0].Bytes()
		r.configInput = append(r.configInput, []byte("\n---\n")...)
		r.configInput = append(r.configInput, input.Files[1].Bytes()...)
		if pending {
			r.evidence["example"] = []byte(`{"version":1,"operation":"pending","ownership":"none"}`)
		}
		got, err := service(t, r, input).Update(t.Context(), contexts.UpdateRequest{Name: "example", InputFile: path})
		if !slices.Contains(r.calls, "guard") || slices.Contains(r.calls, "read") {
			t.Fatalf("file update did not follow the guarded single-file path: %v", r.calls)
		}
		if pending {
			if err == nil || got != nil || slices.Contains(r.calls, "present") || slices.Contains(r.calls, "publish") {
				t.Fatalf("file update bypassed pending-operation evidence: %+v (%v), calls %v", got, err, r.calls)
			}
		} else if err != nil || got == nil || !got.Presented || !slices.Contains(r.calls, "confirm") ||
			r.updatePlan == nil || r.updatePlan.InputFile != path || r.updatePlan.FilesCopied != 1 {
			t.Fatalf("file update lacked a precise confirmed plan: %+v (%v), plan %+v, calls %v", got, err, r.updatePlan, r.calls)
		}
	}
}

func TestConfigurationAdmissionFailurePrecedesStateWrites(t *testing.T) {
	for _, config := range []string{"kind: Environment\n", strings.ReplaceAll(string(contexts.DefaultConfiguration("example").Canonical()), "local-keyring", "unavailable-store")} {
		r := newRepository(t)
		r.configInput = []byte(config)
		got, err := service(t, r, desiredstate.Sources{}).Init(context.Background(), contexts.InitRequest{Name: "example", InputFile: "context.yaml"})
		if err == nil || got != nil || slices.Contains(r.calls, "transaction") || r.selection.Name != "" {
			t.Fatal("invalid or unavailable configuration reached state mutation", got, err, r.calls)
		}
	}
}

func TestIncompleteInitializationCanResumeWithSameIdentity(t *testing.T) {
	r := newRepository(t)
	r.failure = "initialize"
	s := service(t, r, desiredstate.Sources{})
	if result, err := s.Init(context.Background(), contexts.InitRequest{Name: "example"}); result != nil || err == nil {
		t.Fatal("failed initializer claimed success")
	}
	if len(r.registry.Contexts) != 1 || r.registry.Contexts[0].Mode != contexts.Initializing || r.selection.Name != "" {
		t.Fatal("incomplete initialization was lost or selected", r.registry, r.selection)
	}
	r.failure, r.calls = "", nil
	listed, err := s.List(context.Background(), contexts.ListRequest{})
	if err != nil || len(listed.Contexts) != 1 || listed.Contexts[0].Mode != contexts.Initializing {
		t.Fatal("incomplete initialization cannot be inspected", listed, err)
	}
	if result, err := s.Use(context.Background(), contexts.UseRequest{Name: "example"}); result != nil || err == nil {
		t.Fatal("incomplete context was selected")
	}
	r.calls = nil
	result, err := s.Init(context.Background(), contexts.InitRequest{Name: "example"})
	if err != nil || result.Context.Name != "example" || result.Context.Mode != contexts.Ready || len(r.registry.Contexts) != 1 {
		t.Fatal("initialization retry did not resume its reserved name", result, err)
	}
	if repeated, err := s.Init(context.Background(), contexts.InitRequest{Name: "example"}); repeated != nil || err == nil {
		t.Fatal("ready context was recreated")
	}
}

func TestSelectionFailureAfterInitializationPreservesReadyContext(t *testing.T) {
	r := newRepository(t)
	r.selection = contexts.Selection{Version: contexts.SelectionVersion, Name: "prior"}
	r.failure = "select"
	got, err := service(t, r, desiredstate.Sources{}).Init(context.Background(), contexts.InitRequest{Name: "example"})
	if got != nil || err == nil || len(r.registry.Contexts) != 1 || r.registry.Contexts[0].Mode != contexts.Ready || r.selection.Name != "prior" {
		t.Fatal("selection failure destroyed or misreported published context", got, err, r.registry)
	}
	if reported := diagnostics.Of(err); len(reported) != 1 || !strings.HasPrefix(reported[0].Message, "context example was created, but the current selection could not be updated: ") || reported[0].Remediation != "select it with bootwright context use --name example" {
		t.Fatal("partial success lacks recovery guidance", err)
	}
}

// A deleted name becomes free. Recreating it yields a new empty context rather
// than resurrecting the deleted one's input, configuration or selection.
func TestDeletedNameIsReusableAndCarriesNothingForward(t *testing.T) {
	r := existingRepository(t)
	s := service(t, r, desiredstate.Sources{})
	before := cloneRegistry(r.registry)
	if got, err := s.Use(context.Background(), contexts.UseRequest{Name: "example"}); err != nil || !got.Context.Current || !reflect.DeepEqual(r.registry, before) || slices.Contains(r.calls, "commit") {
		t.Fatal("use changed shared registry", got, err, r.calls)
	}
	r.calls = nil
	deleted, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
	if err != nil || !deleted.CurrentCleared || len(r.registry.Contexts) != 0 || len(r.configurations) != 0 || r.selection.Name != "" {
		t.Fatal("delete did not remove the context and its selection", deleted, err)
	}
	r.calls = nil
	created, err := s.Init(context.Background(), contexts.InitRequest{Name: "example"})
	if err != nil || created.Context.Name != "example" || created.Context.Configured {
		t.Fatal("recreated name did not start empty", created, err)
	}
	if record := recordNamed(t, r, "example"); record.Revision != "" || record.EnvironmentDirectory != "" {
		t.Fatal("recreated name inherited the deleted context's input", record)
	}
}

func recordNamed(t *testing.T, r *repository, name string) contexts.Record {
	t.Helper()
	for _, record := range r.registry.Contexts {
		if record.Name == name {
			return record
		}
	}
	t.Fatal("context is missing from the registry", name, r.registry.Contexts)
	return contexts.Record{}
}

func TestSharedSourceDirectoryNeverBindsContexts(t *testing.T) {
	r := existingRepository(t)
	original := recordNamed(t, r, "example")
	got, err := service(t, r, sourceFixture("/synthetic/input")).Init(context.Background(), contexts.InitRequest{Name: "another", InputDirectory: "/synthetic/input"})
	if err != nil || got == nil || got.Context.Name == original.Name || len(r.registry.Contexts) != 2 || !reflect.DeepEqual(recordNamed(t, r, "example"), original) {
		t.Fatalf("second context from one directory: %#v %v %#v", got, err, r.registry)
	}
	if another := recordNamed(t, r, "another"); another.EnvironmentDirectory != original.EnvironmentDirectory || another.Revision == "" || another.Revision == original.Revision {
		t.Fatal("copied input lost its provenance or shared a revision", another)
	}
	r.calls = nil
	moved, err := service(t, r, sourceFixture("/synthetic/moved")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/moved", SkipConfirmation: true})
	if err != nil || moved == nil || moved.Context.Name != original.Name || !slices.Contains(r.calls, "publish") {
		t.Fatalf("update from another directory: %#v %v %v", moved, err, r.calls)
	}
	record := recordNamed(t, r, "example")
	if record.Revision == original.Revision || record.EnvironmentDirectory != "/synthetic/moved" || !reflect.DeepEqual(r.published[record.Revision].Roots, []string{"/synthetic/moved"}) {
		t.Fatal("replacement input did not follow its new source directory", record)
	}
}

func TestIncompleteInitializationResumesWithReplacementInput(t *testing.T) {
	r := newRepository(t)
	r.failure = "initialize"
	if result, err := service(t, r, sourceFixture("/synthetic/input")).Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/input"}); result != nil || err == nil {
		t.Fatal("failed initializer claimed success")
	}
	r.failure, r.calls = "", nil
	result, err := service(t, r, sourceFixture("/synthetic/moved")).Init(context.Background(), contexts.InitRequest{Name: "example", InputDirectory: "/synthetic/moved"})
	if err != nil || result.Context.Name != "example" || result.Context.Mode != contexts.Ready || !result.Context.Configured {
		t.Fatalf("retry with replacement input: %#v %v", result, err)
	}
	if record := recordNamed(t, r, "example"); record.EnvironmentDirectory != "/synthetic/moved" || record.Revision == "" || !reflect.DeepEqual(r.published[record.Revision].Roots, []string{"/synthetic/moved"}) {
		t.Fatal("resumed initialization kept the first attempt's source directory", record)
	}
}

func TestIdentityConflictsPreserveExistingContexts(t *testing.T) {
	for _, tc := range []struct{ command, name, directory string }{
		{"init", "example", ""},
		{"update", "missing", "/synthetic/input"},
	} {
		t.Run(tc.command+"/"+tc.name+"/"+tc.directory, func(t *testing.T) {
			r := existingRepository(t)
			before := cloneRegistry(r.registry)
			s := service(t, r, sourceFixture(tc.directory))
			var got *contexts.AdmissionResult
			var err error
			if tc.command == "init" {
				got, err = s.Init(context.Background(), contexts.InitRequest{Name: tc.name, InputDirectory: tc.directory})
			} else {
				got, err = s.Update(context.Background(), contexts.UpdateRequest{Name: tc.name, InputDirectory: tc.directory, SkipConfirmation: true})
			}
			if got != nil || err == nil || !reflect.DeepEqual(r.registry, before) || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "reserve") {
				t.Fatal("identity conflict reached publication", got, err, r.calls)
			}
		})
	}
}

type inputRepositoryFunc func(context.Context, string) (desiredstate.Sources, error)

func (f inputRepositoryFunc) ReadInputs(ctx context.Context, name string) (desiredstate.Sources, error) {
	return f(ctx, name)
}

func TestCurrentInputAcquisitionCarriesSelectedName(t *testing.T) {
	r := existingRepository(t)
	calls := 0
	inputs := contexts.Inputs{Selection: selectionStore{r}, Repository: inputRepositoryFunc(func(ctx context.Context, name string) (desiredstate.Sources, error) {
		calls++
		if name != "example" {
			t.Fatal("selected name was discarded or an explicit target changed", name)
		}
		return sourceFixture("/synthetic/input"), nil
	})}
	if _, err := inputs.ReadInputs(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := inputs.ReadInputs(context.Background(), "example"); err != nil {
		t.Fatal(err)
	}
	r.selection = contexts.Selection{}
	if _, err := inputs.ReadInputs(context.Background(), ""); err == nil || calls != 2 {
		t.Fatal("missing selection reached repository", err, calls)
	}
}

func TestOrphanAcknowledgementIsRequiredToDeleteAContextThatStillOwnsObjects(t *testing.T) {
	for _, operation := range []string{"pending", "failed", "unknown", "applied"} {
		t.Run(operation, func(t *testing.T) {
			r := existingRepository(t)
			r.evidence["example"] = []byte(`{"version":1,"operation":"` + operation + `","ownership":"retained"}`)
			s := service(t, r, sourceFixture("/synthetic/input"))
			refused, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
			if refused != nil || err == nil || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
				t.Fatal("owned objects were deleted without acknowledgement", err, r.calls)
			}
			requireCode(t, err, "context.unsafe-delete")
			requireRemediation(t, err, "bootwright destroy --context example")
			requireRemediation(t, err, "--allow-orphans")
			got, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true, SkipConfirmation: true})
			if err != nil || got == nil || got.Name != "example" || !got.OrphansAbandoned || len(r.registry.Contexts) != 0 {
				t.Fatalf("acknowledged deletion: %#v %v %#v", got, err, r.registry.Contexts)
			}
		})
	}
}

// A deleted context can hold no host reservation, so an acknowledged deletion
// releases the keys it reserved, after its guard and with the context
// itself, and reports them. A refused deletion releases nothing.
func TestAnAcknowledgedDeletionReleasesAndReportsTheContextsReservations(t *testing.T) {
	keys := []string{"libvirt-domain:lab-rhel-01", "socket:192.0.2.1:8000"}
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"unknown","ownership":"retained"}`)
	r.reservations = map[string][]string{"example": slices.Clone(keys), "other": {"unit:other"}}
	s := service(t, r, sourceFixture("/synthetic/input"))
	if _, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true}); err == nil || len(r.reservations["example"]) != 2 {
		t.Fatalf("a refused deletion released %v (%v)", r.reservations, err)
	}
	r.calls = nil
	got, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true, SkipConfirmation: true})
	if err != nil || got == nil || !got.OrphansAbandoned || !slices.Equal(got.ReleasedReservations, keys) {
		t.Fatalf("acknowledged deletion = %#v (%v), want %v released", got, err, keys)
	}
	if _, held := r.reservations["example"]; held || !slices.Equal(r.reservations["other"], []string{"unit:other"}) {
		t.Fatalf("reservations after the deletion = %v", r.reservations)
	}
	if !slices.Equal(r.calls, []string{"transaction", "registry", "lease", "guard", "reservations", "delete", "clear"}) {
		t.Fatalf("deletion stages = %v", r.calls)
	}
}

// The orphan acknowledgement waives only the disposal verdict: a live lease
// still refuses under it before the guard reads anything, and evidence the
// guard cannot read is never abandoned without it.
func TestOrphanAcknowledgementNeverBypassesUnreadableEvidenceOrALiveLease(t *testing.T) {
	for _, failure := range []string{"missing", "corrupt", "unsupported", "lease"} {
		t.Run(failure, func(t *testing.T) {
			r := existingRepository(t)
			acknowledged := false
			switch failure {
			case "missing":
				delete(r.evidence, "example")
			case "corrupt":
				r.evidence["example"] = []byte("{")
			case "unsupported":
				r.evidence["example"] = []byte(`{"version":1,"operation":"future","ownership":"none"}`)
			case "lease":
				r.failure, acknowledged = "lease", true
			}
			before := cloneRegistry(r.registry)
			got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: acknowledged, SkipConfirmation: true})
			if got != nil || err == nil || !reflect.DeepEqual(r.registry, before) || slices.Contains(r.calls, "confirm") || slices.Contains(r.calls, "delete") || slices.Contains(r.calls, "commit") {
				t.Fatal("a deletion bypassed a missing safety proof", err, r.calls)
			}
			if failure == "lease" {
				requireCode(t, err, "context.state")
				if slices.Contains(r.calls, "guard") {
					t.Fatal("a live lease reached the guard", r.calls)
				}
				return
			}
			requireCode(t, err, "context.unsafe-delete")
		})
	}
}

// Over evidence the guard cannot read, nothing proves what the context owns,
// so the orphan acknowledgement abandons it, presenting and confirming an
// abandonment whose objects cannot be listed, and the result reports it. Its
// keyring is still present, so the confirmation names the custodied cluster
// kubeconfig the deletion removes with it and the command that exports it.
func TestTheOrphanAcknowledgementAbandonsAContextWhoseEvidenceCannotBeRead(t *testing.T) {
	for name, evidence := range map[string][]byte{
		"missing": nil, "corrupt": []byte("{"), "unsupported": []byte(`{"version":2,"operation":"none","ownership":"none"}`), "empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRepository(t)
			r.evidence["example"] = evidence
			if evidence == nil {
				delete(r.evidence, "example")
			}
			got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true})
			if err != nil || got == nil || got.Outcome != "deleted" || !got.OrphansAbandoned || len(r.registry.Contexts) != 0 {
				t.Fatalf("the acknowledged deletion = %#v (%v), registry %#v", got, err, r.registry.Contexts)
			}
			if r.confirmed != unreadableAction || !strings.Contains(r.confirmed, "cannot be listed") || !strings.Contains(r.confirmed, "bootwright cluster kubeconfig --context example") {
				t.Fatalf("the confirmation named %q", r.confirmed)
			}
			if plan := r.deletionPlan; plan == nil || plan.Abandons != contexts.AbandonsUnlisted || plan.Reason != "its mutation evidence cannot be read" || plan.Lost {
				t.Fatalf("the deletion presented %+v", plan)
			}
		})
	}
}

func TestOrphanAcknowledgementClaimsNothingAndReplacesNoOtherSafeguard(t *testing.T) {
	r := existingRepository(t)
	got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true, SkipConfirmation: true})
	if err != nil || got == nil || got.OrphansAbandoned {
		t.Fatalf("a disposable context was reported abandoned: %#v %v", got, err)
	}
	r = existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	if got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", AllowOrphans: true, SkipConfirmation: true}); got != nil || err == nil || len(r.calls) != 0 {
		t.Fatal("acknowledgement replaced --purge", err, r.calls)
	}
}

// The refusal and the confirmation of a deletion that would abandon objects
// name bootwright status --context as their inventory, and the refusal also
// names the destroy that removes them and the acknowledged deletion.
func TestOrdinaryConfirmationNamesTheObjectsADeletionAbandons(t *testing.T) {
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	_, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
	requireCode(t, err, "context.unsafe-delete")
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != "context example still owns realized objects; deleting it would orphan them" ||
		reported[0].Remediation != "review them with bootwright status --context example and bootwright diff --context example, which also lists what the selected input no longer declares, then remove them with bootwright destroy --context example; where that destroy refuses over damaged records, abandon them with bootwright context delete --name example --purge --allow-orphans" {
		t.Fatalf("the refusal = %#v", reported)
	}
	got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true})
	if err != nil || got == nil || !got.OrphansAbandoned || r.confirmed != orphanAction || !strings.Contains(r.confirmed, "bootwright status --context example and bootwright diff --context example list") {
		t.Fatalf("confirmation did not name the abandonment: %#v %v %q", got, err, r.confirmed)
	}
	if plan := r.deletionPlan; plan == nil || plan.Abandons != contexts.AbandonsOwned || plan.Reason != "" {
		t.Fatalf("the deletion presented %+v", plan)
	}
	r = existingRepository(t)
	got, err = service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true})
	if err != nil || got == nil || got.OrphansAbandoned || r.confirmed != "delete" {
		t.Fatalf("a disposable context was confirmed as an abandonment: %#v %v %q", got, err, r.confirmed)
	}
}

func TestTheContextDeletionPlanNamesWhatTheLastDestroyLeft(t *testing.T) {
	two := reconciliation.Remains{
		{Machine: "rhel-01", Lines: []reconciliation.RemainsLine{{Object: "the server", Location: "machine/rhel-01/root", Why: "released, left as it is"}}},
		{Machine: "rhel-02", Lines: []reconciliation.RemainsLine{{Object: "serial:D1", Location: "machine/rhel-02/disk/serial:D1", Why: reconciliation.RemainsCleared}}},
		{Place: "controller", Lines: []reconciliation.RemainsLine{{Object: "the cache", Location: "controller", Why: "outlives this context"}}},
	}
	for _, test := range []struct {
		remains reconciliation.Remains
		err     error
		asked   string
	}{
		{two, nil, "delete, leaving on 2 Machines what its last destroy kept"},
		{two[1:], nil, "delete, leaving on 1 Machine what its last destroy kept"},
		{two[2:], nil, "delete, leaving in place what its last destroy kept"},
		{nil, nil, "delete"},
		{two, errors.New("the operation index cannot be read"), "delete"},
	} {
		r := existingRepository(t)
		r.remains, r.remainsErr = map[string]reconciliation.Remains{"example": test.remains}, test.err
		got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
		if err != nil || got == nil || got.OrphansAbandoned || r.confirmed != test.asked {
			t.Fatalf("the deletion over %+v (%v) asked %q: %#v %v", test.remains, test.err, r.confirmed, got, err)
		}
		want := test.remains
		if test.err != nil {
			want = nil
		}
		if r.deletionPlan == nil || !reflect.DeepEqual(r.deletionPlan.Remains, want) || r.deletionPlan.RemainsUnread != (test.err != nil) {
			t.Fatalf("the deletion plan names the Remains %+v, want %+v", r.deletionPlan, want)
		}
	}
}

// A deletion transacts over exactly the context it deletes, so the store
// verifies every other context and leaves that one to the deletion.
func TestADeletionTransactsOverExactlyTheNamedContext(t *testing.T) {
	r := existingRepository(t)
	got, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
	if err != nil || got == nil || r.deletion != "example" {
		t.Fatalf("deletion = %#v (%v) scoped %q, want example", got, err, r.deletion)
	}
}

// A context whose directory is gone has no evidence a guard can read, so its
// purge refuses naming the orphan acknowledgement, and only that
// acknowledgement abandons it, confirming an abandonment whose objects cannot
// be listed.
func TestALostContextIsAbandonedOnlyWithTheOrphanAcknowledgement(t *testing.T) {
	keys := []string{"unit:example"}
	r := existingRepository(t)
	r.lost = "example"
	r.reservations = map[string][]string{"example": slices.Clone(keys)}
	s := service(t, r, sourceFixture("/synthetic/input"))
	refused, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
	if refused != nil || !errors.Is(err, contexts.ErrLostContext) || slices.Contains(r.calls, "guard") || slices.Contains(r.calls, "delete") || len(r.registry.Contexts) != 1 {
		t.Fatalf("a lost context was deleted without acknowledgement: %#v %v %v", refused, err, r.calls)
	}
	requireCode(t, err, "context.unsafe-delete")
	requireRemediation(t, err, "bootwright context delete --name example --purge --allow-orphans")
	r.calls = nil
	got, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, AllowOrphans: true})
	if err != nil || got == nil || !got.OrphansAbandoned || !got.CurrentCleared || !slices.Equal(got.ReleasedReservations, keys) || len(r.registry.Contexts) != 0 {
		t.Fatalf("acknowledged abandonment = %#v (%v), registry %#v", got, err, r.registry.Contexts)
	}
	if r.confirmed != lostAction || !strings.Contains(r.confirmed, "cannot be listed") || strings.Contains(r.confirmed, "kubeconfig") {
		t.Fatalf("the confirmation named %q, want the abandonment of objects that cannot be listed", r.confirmed)
	}
	if !slices.Equal(r.calls, []string{"inspection", "registry", "lease", "reservations", "present", "confirm", "transaction", "registry", "lease", "reservations", "delete", "clear"}) {
		t.Fatalf("abandonment stages = %v", r.calls)
	}
	if plan := r.deletionPlan; plan == nil || plan.Abandons != contexts.AbandonsUnlisted || plan.Reason != "its directory is gone" || !plan.Lost || !slices.Equal(plan.Reservations, keys) {
		t.Fatalf("the abandonment presented %+v", plan)
	}
}

// An update over a registry that holds a controller descriptor checks the
// controller Machine its input names through the transaction's own port, and
// that port's refusal stops the update before anything is presented,
// confirmed, published or committed. Without a descriptor nothing is checked.
func TestAnUpdateChecksItsControllerInputThroughTheTransaction(t *testing.T) {
	r := existingRepository(t)
	r.registry.Controller = contexts.ControllerDescriptor{Version: 1, Mode: "ready", DirectoryDevice: 1, DirectoryInode: 2, DirectoryBirth: "b1761490000.000000005"}
	if _, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.controller, []string{"example", "controller"}) {
		t.Fatalf("the controller input check received %q", r.controller)
	}
	r = existingRepository(t)
	r.registry.Controller = contexts.ControllerDescriptor{Version: 1, Mode: "ready", DirectoryDevice: 1, DirectoryInode: 2, DirectoryBirth: "b1761490000.000000005"}
	r.failure = "controller"
	got, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
	if got != nil || !errors.Is(err, r.failureErr) {
		t.Fatalf("the refused controller input = %#v (%v)", got, err)
	}
	for _, forbidden := range []string{"present", "confirm", "publish", "commit"} {
		if slices.Contains(r.calls, forbidden) {
			t.Fatalf("a refused controller input reached %s: %v", forbidden, r.calls)
		}
	}
	r = existingRepository(t)
	if _, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true}); err != nil || slices.Contains(r.calls, "controller") {
		t.Fatalf("an update without a controller descriptor checked its controller input (%v): %v", err, r.calls)
	}
}

// Input equal to the selected revision keeps that revision: the update
// publishes nothing, presents and asks nothing, so it needs neither a
// confirmer nor --yes, and reports the context unchanged with admission's
// counts and warnings, whether the context is pristine or holds a completed
// apply, which then still settles.
func TestAnIdenticalUpdateKeepsTheSelectedRevisionAndAsksNothing(t *testing.T) {
	applied := `{"version":1,"operation":"applied","ownership":"retained"}`
	excluding := sourceFixture("/synthetic/input")
	excluding.Files = append(excluding.Files, desiredstate.NewSourceFile("/synthetic/input/reserved.yaml", []byte(reservedPlaybook)))
	for name, row := range map[string]struct {
		evidence string
		input    desiredstate.Sources
		seen     int
		warned   []string
	}{
		"pristine": {evidence: pristineEvidence, input: sourceFixture("/synthetic/input"), seen: 2},
		"applied":  {evidence: applied, input: sourceFixture("/synthetic/input"), seen: 2},
		"warned":   {evidence: applied, input: excluding, seen: 3, warned: []string{"/synthetic/input/reserved.yaml"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRepository(t)
			r.evidence["example"] = []byte(row.evidence)
			selected := r.registry.Contexts[0].Revision
			r.published[selected] = copySources(row.input)
			before := cloneRegistry(r.registry)
			got, err := serviceWith(t, r, row.input, nil, nil).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
			if err != nil || got == nil || got.InputChanged || got.Presented || got.FilesCopied != 0 || got.Counts.FilesSeen != row.seen || !reflect.DeepEqual(r.registry, before) {
				t.Fatalf("the identical update = %#v (%v), registry %#v", got, err, r.registry)
			}
			var warned []string
			for _, diagnostic := range got.Diagnostics {
				if diagnostic.Severity != "warning" || diagnostic.Code != "api.deferred" || diagnostic.Source == nil {
					t.Fatalf("the identical update reported %#v", got.Diagnostics)
				}
				warned = append(warned, diagnostic.Source.Path)
			}
			if !slices.Equal(warned, row.warned) {
				t.Fatalf("the identical update warned of %v, want %v", warned, row.warned)
			}
			for _, forbidden := range []string{"present", "confirm", "publish", "commit"} {
				if slices.Contains(r.calls, forbidden) {
					t.Fatalf("the identical update reached %s: %v", forbidden, r.calls)
				}
			}
		})
	}
}

// Changed input over a completed apply warns, in the presented plan and in the
// result: with diff's Input sentence and its prediction caveat, and no destroy
// remedy, when an additive apply would admit it, and otherwise that apply
// refuses it until a destroy takes back what that apply owns; over a trimmed
// context it names what the restoring apply would refuse, a changed kept step,
// nothing to restore or a step no staged destroy took back, with its remedy,
// or that the comparison could not run (B1859); over pristine evidence it does
// not.
func TestChangedInputOverACompletedApplyWarnsBeforeThePrompt(t *testing.T) {
	const applied = `{"version":1,"operation":"applied","ownership":"retained"}`
	destroy := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.changed-since-apply", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb, Certainty: diagnostics.CertaintyNone,
		Message:     "context example holds a completed apply, and apply refuses changed desired state until what that apply owns is taken back; importing the original files again does not undo this update, because they become a new revision apply refuses the same way",
		Remediation: "take it back with bootwright destroy --context example, then run bootwright apply --context example",
	}
	adds := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.added-since-apply", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryRepeat, Certainty: diagnostics.CertaintyNone,
		Message: "changed since op-1; bootwright apply adds it to that apply without running any of its blocks; this predicts that admission without proving the custody of the material the added instances borrow, " +
			"which bootwright diff --context example --observe and the apply prove",
		Remediation: "run bootwright apply --context example",
	}
	const trimmed = `{"version":1,"operation":"none","ownership":"retained"}`
	keptChange := contexts.KeptInputChange{Removal: "op-2", Steps: []string{"bravo", "host"}, Remedy: "take it back with bootwright destroy --dry-run --context example --from-stage substrates, then apply again"}
	kept := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.changes-kept", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and this input would change the steps it kept: bravo, host; the restoring apply refuses it until they are taken back",
		Remediation: keptChange.Remedy,
	}
	emptyChange := contexts.KeptInputChange{Removal: "op-2", Empty: true, Released: []string{"charlie"}}
	empty := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.settles-trimmed", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryRepeat, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and this input drops what it took back, so the next apply settles: it runs no step, releases charlie and ends the trimmed state for good once confirmed in a terminal",
		Remediation: "review it with bootwright apply --dry-run --context example, then run bootwright apply --context example",
	}
	mixedChange := contexts.KeptInputChange{Removal: "op-2", Released: []string{"charlie"}}
	mixed := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.settles-trimmed", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryRepeat, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and this input drops what it took back, so the next apply restores the steps it declares again and releases charlie for good",
		Remediation: empty.Remediation,
	}
	addedChange := contexts.KeptInputChange{Removal: "op-2", Added: []string{"echo"}, Remedy: "restore without echo"}
	added := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.changes-kept", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and this input declares steps no staged destroy took back: echo; the restoring apply refuses them, since it re-creates only what one took back",
		Remediation: addedChange.Remedy,
	}
	uncarriedChange := contexts.KeptInputChange{Removal: "op-2", Uncarried: "changes OIDCProvider/idp (spec.issuerURL)", Remedy: "revert the edit, or take back the whole context"}
	uncarried := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.changes-kept", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryOtherVerb, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and this input changes OIDCProvider/idp (spec.issuerURL), which no step the restoring apply re-creates carries out, so the restoring apply refuses it",
		Remediation: uncarriedChange.Remedy,
	}
	uncheckedChange := contexts.KeptInputChange{Removal: "op-2", Unchecked: "the host plan broke"}
	unchecked := diagnostics.Diagnostic{
		Severity: "warning", Code: "input.restore-unchecked", Cause: diagnostics.CauseInput, Recovery: diagnostics.RecoveryRepeat, Certainty: diagnostics.CertaintyNone,
		Message:     "context example rests trimmed by the staged destroy op-2, and the restoring apply's comparison of this input could not run: the host plan broke",
		Remediation: "review the restore with bootwright apply --dry-run --context example",
	}
	for name, test := range map[string]struct {
		evidence, addsTo string
		kept             contexts.KeptInputChange
		want             []diagnostics.Diagnostic
	}{
		"trimmed":                           {evidence: trimmed},
		"trimmed with a kept change":        {evidence: trimmed, kept: keptChange, want: []diagnostics.Diagnostic{kept}},
		"trimmed with nothing to restore":   {evidence: trimmed, kept: emptyChange, want: []diagnostics.Diagnostic{empty}},
		"trimmed with a mixed restore":      {evidence: trimmed, kept: mixedChange, want: []diagnostics.Diagnostic{mixed}},
		"trimmed with a new step":           {evidence: trimmed, kept: addedChange, want: []diagnostics.Diagnostic{added}},
		"trimmed with no comparison":        {evidence: trimmed, kept: uncheckedChange, want: []diagnostics.Diagnostic{unchecked}},
		"trimmed with an uncarried edit":    {evidence: trimmed, kept: uncarriedChange, want: []diagnostics.Diagnostic{uncarried}},
		"pristine":                          {evidence: pristineEvidence},
		"pristine with an addition":         {evidence: pristineEvidence, addsTo: "op-1"},
		"applied":                           {evidence: applied, want: []diagnostics.Diagnostic{destroy}},
		"applied with a binding only added": {evidence: applied, addsTo: "op-1", want: []diagnostics.Diagnostic{adds}},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRepository(t)
			r.evidence["example"], r.addsTo, r.kept = []byte(test.evidence), test.addsTo, test.kept
			got, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
			if err != nil || got == nil || !got.InputChanged || !got.Presented || r.updatePlan == nil || !slices.Contains(r.calls, "publish") {
				t.Fatalf("the changed update = %#v (%v): %v", got, err, r.calls)
			}
			lifecycleWarnings := func(reported []diagnostics.Diagnostic) []diagnostics.Diagnostic {
				var found []diagnostics.Diagnostic
				for _, d := range reported {
					if strings.HasPrefix(d.Code, "input.") {
						found = append(found, d)
					}
				}
				return found
			}
			if !reflect.DeepEqual(lifecycleWarnings(r.updatePlan.Diagnostics), test.want) || !reflect.DeepEqual(lifecycleWarnings(got.Diagnostics), test.want) {
				t.Fatalf("the warning over %s: plan %#v, result %#v, want %#v", name, r.updatePlan.Diagnostics, got.Diagnostics, test.want)
			}
			if test.addsTo != "" && !strings.HasPrefix(adds.Message, contexts.AddedInput(test.addsTo)+";") {
				t.Fatalf("the warning does not open with diff's sentence %q", contexts.AddedInput(test.addsTo))
			}
		})
	}
}

// Each confirmation follows the plan of what it changes: an update's input
// directory, files and counts, and a deletion's revision and the host
// reservations it releases. A declined confirmation publishes and deletes
// nothing.
func TestUpdateAndDeletionPresentTheirPlanBeforeTheConfirmation(t *testing.T) {
	r := existingRepository(t)
	r.failure = "confirm"
	got, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
	if got != nil || !errors.Is(err, r.failureErr) || slices.Contains(r.calls, "publish") || slices.Contains(r.calls, "commit") {
		t.Fatalf("a declined update = %#v (%v): %v", got, err, r.calls)
	}
	want := contexts.UpdatePlan{Context: "example", InputDirectory: "/synthetic/input", FilesCopied: 2, Counts: compilation.Counts{FilesSeen: 2, ObjectsDecoded: 2}}
	if r.updatePlan == nil || len(r.updatePlan.Diagnostics) != 0 || !reflect.DeepEqual(*r.updatePlan, want) || slices.Index(r.calls, "present") != slices.Index(r.calls, "confirm")-1 {
		t.Fatalf("the update presented %+v, want %+v, before %v", r.updatePlan, want, r.calls)
	}
	keys := []string{"socket:192.0.2.1:8000", "unit:example"}
	r = existingRepository(t)
	r.failure = "confirm"
	r.reservations = map[string][]string{"example": slices.Clone(keys)}
	deleted, err := service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
	if deleted != nil || !errors.Is(err, r.failureErr) || slices.Contains(r.calls, "delete") || len(r.registry.Contexts) != 1 {
		t.Fatalf("a declined deletion = %#v (%v): %v", deleted, err, r.calls)
	}
	plan := contexts.DeletionPlan{Context: "example", Mode: contexts.Ready, Revision: "rev-00000000000000000000000000000001", Reservations: keys, Exclusive: keys, Abandons: contexts.AbandonsNone}
	if r.deletionPlan == nil || !reflect.DeepEqual(*r.deletionPlan, plan) || slices.Index(r.calls, "present") != slices.Index(r.calls, "confirm")-1 {
		t.Fatalf("the deletion presented %+v, want %+v, before %v", r.deletionPlan, plan, r.calls)
	}
}

// A confirmed update or deletion takes the exclusive hold only after its
// prompt, which held no lock, and proves again everything its plan presented,
// a deletion also the context's evidence and current operation, so one that
// ran meanwhile refuses: a store changed meanwhile refuses with no write,
// naming the repetition of the command, and the same command with the store
// unchanged writes.
func TestAStoreChangedWhileAPromptWasAnsweredRefusesWithNoWrite(t *testing.T) {
	applied := []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	for _, test := range []struct {
		name   string
		change func(*repository)
		run    func(contexts.Service) error
		writes []string
	}{
		{"update", func(r *repository) { r.evidence["example"] = applied }, func(s contexts.Service) error {
			_, err := s.Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input"})
			return err
		}, []string{"publish", "commit"}},
		{"deletion", func(r *repository) { r.reservations = map[string][]string{"example": {"bmc/192.0.2.10"}} }, func(s contexts.Service) error {
			_, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
			return err
		}, []string{"delete", "clear"}},
		{"deletion", func(r *repository) {
			r.operationIndex = map[string][]byte{"example": []byte(`{"version":1,"context":"example","current":"op-` + strings.Repeat("03", 16) + `"}`)}
		}, func(s contexts.Service) error {
			_, err := s.Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true})
			return err
		}, []string{"delete", "clear"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := existingRepository(t)
			r.confirming = func() { test.change(r) }
			before := cloneRegistry(r.registry)
			err := test.run(service(t, r, sourceFixture("/synthetic/input")))
			requireCode(t, err, "context.state")
			requireRemediation(t, err, "repeat the command")
			if refused := diagnostics.Of(err); len(refused) != 1 || refused[0].Message != "context example changed while its "+test.name+" was being confirmed" {
				t.Fatalf("the changed store reported %#v", refused)
			}
			for _, write := range test.writes {
				if slices.Contains(r.calls, write) {
					t.Fatalf("the refused %s wrote: %v", test.name, r.calls)
				}
			}
			if !reflect.DeepEqual(r.registry, before) || len(r.published) != 0 {
				t.Fatalf("the refused %s changed the registry %#v or published %v", test.name, r.registry, r.published)
			}
			r.confirming, r.calls = nil, nil
			if err := test.run(service(t, r, sourceFixture("/synthetic/input"))); err != nil {
				t.Fatalf("the repeated %s over an unchanged store refused: %v", test.name, err)
			}
			if !slices.Contains(r.calls, test.writes[0]) {
				t.Fatalf("the repeated %s wrote nothing: %v", test.name, r.calls)
			}
		})
	}
}

// operationsFunc reports each context's unfinished operation for a listing.
type operationsFunc func(context.Context, string) (*contexts.Unfinished, error)

func (f operationsFunc) Unfinished(ctx context.Context, name string) (*contexts.Unfinished, error) {
	return f(ctx, name)
}

// A listing carries, for each ready context, the operation it has not
// completed with the build that registered it, reads none for a context that
// is not ready, and refuses with the reader's own refusal.
func TestContextListCarriesEachUnfinishedOperation(t *testing.T) {
	r := existingRepository(t)
	r.registry.Contexts = append(r.registry.Contexts, contexts.Record{Name: "pending", Mode: contexts.Initializing})
	configured := options(r)
	read := []string{}
	unfinished := &contexts.Unfinished{Operation: "op-" + strings.Repeat("01", 16), Verb: "apply", State: "failed", Build: "0.4.0 (abcdef1)"}
	configured.Operations = operationsFunc(func(_ context.Context, name string) (*contexts.Unfinished, error) {
		read = append(read, name)
		return unfinished, nil
	})
	s := contexts.New(nil, nil, r, guard{r}, confirmer{r}, configured)
	listed, err := s.List(context.Background(), contexts.ListRequest{})
	if err != nil || len(listed.Contexts) != 2 || !slices.Equal(read, []string{"example"}) {
		t.Fatalf("the listing = %#v (%v), read %v", listed, err, read)
	}
	for _, summary := range listed.Contexts {
		if want := summary.Name == "example"; (summary.Unfinished == unfinished) != want {
			t.Fatalf("context %s listed unfinished %+v", summary.Name, summary.Unfinished)
		}
	}
}

// A context whose current operation cannot be read, because its directory is
// lost, its evidence is unreadable or its lock is busy, never fails the
// listing: its row says the operation is unreadable and names none.
func TestContextListMarksAnUnreadableOperationAndListsTheRest(t *testing.T) {
	for _, failure := range []error{
		contexts.StateError("the context directory is missing"),
		diagnostics.NewFailureWithRemediation("context.busy", "context storage is busy", "", "wait for the other bootwright command to finish"),
	} {
		r := existingRepository(t)
		r.registry.Contexts = append(r.registry.Contexts, contexts.Record{Name: "healthy", Mode: contexts.Ready})
		configured := options(r)
		unfinished := &contexts.Unfinished{Operation: "op-" + strings.Repeat("02", 16), Verb: "destroy", State: "paused"}
		configured.Operations = operationsFunc(func(_ context.Context, name string) (*contexts.Unfinished, error) {
			if name == "example" {
				return unfinished, failure
			}
			return unfinished, nil
		})
		listed, err := contexts.New(nil, nil, r, guard{r}, confirmer{r}, configured).List(context.Background(), contexts.ListRequest{})
		if err != nil || len(listed.Contexts) != 2 {
			t.Fatalf("a listing with an unreadable operation (%v) = %#v (%v)", failure, listed, err)
		}
		for _, summary := range listed.Contexts {
			lost := summary.Name == "example"
			if summary.OperationsUnreadable != lost || (summary.Unfinished == nil) != lost {
				t.Fatalf("context %s listed unreadable %v, unfinished %+v", summary.Name, summary.OperationsUnreadable, summary.Unfinished)
			}
		}
	}
}

func damagedExample() contexts.Damage {
	return contexts.Damage{Scope: contexts.ContextDamage, Subject: "example", Entry: "contexts/example/context.yaml", Code: "context.state",
		Message: "context example cannot be verified: contexts/example/context.yaml: no such file or directory",
		Exit:    "delete it with bootwright context delete --name example --purge"}
}

// A damaged context is listed as a row carrying its damage, and its current
// operation is not read; a healthy context beside it lists as before.
func TestContextListShowsADamagedRow(t *testing.T) {
	r := existingRepository(t)
	r.registry.Contexts = append(r.registry.Contexts, contexts.Record{Name: "healthy", Mode: contexts.Ready})
	r.damage = []contexts.Damage{damagedExample()}
	configured := options(r)
	read := []string{}
	configured.Operations = operationsFunc(func(_ context.Context, name string) (*contexts.Unfinished, error) {
		read = append(read, name)
		return nil, nil
	})
	listed, err := contexts.New(nil, nil, r, guard{r}, confirmer{r}, configured).List(context.Background(), contexts.ListRequest{})
	if err != nil || len(listed.Contexts) != 2 {
		t.Fatalf("a listing beside a damaged context = %#v (%v)", listed, err)
	}
	for _, summary := range listed.Contexts {
		damaged := summary.Name == "example"
		if (summary.Damage != nil) != damaged || damaged && *summary.Damage != damagedExample() {
			t.Fatalf("context %s listed damage %+v", summary.Name, summary.Damage)
		}
	}
	if !slices.Equal(read, []string{"healthy"}) {
		t.Fatalf("the listing read the operations of %v", read)
	}
}

// The current context shows its damage instead of refusing.
func TestContextCurrentShowsItsDamage(t *testing.T) {
	r := existingRepository(t)
	r.damage = []contexts.Damage{damagedExample()}
	current, err := contexts.New(nil, nil, r, guard{r}, confirmer{r}, options(r)).Current(context.Background(), contexts.CurrentRequest{})
	if err != nil || current.Context.Name != "example" || current.Context.Damage == nil || *current.Context.Damage != damagedExample() {
		t.Fatalf("the current damaged context = %#v (%v)", current, err)
	}
}

func TestDeletionTreatsAnUnreadableOwnedInventoryAsUnlisted(t *testing.T) {
	r := existingRepository(t)
	r.evidence["example"] = []byte(`{"version":1,"operation":"applied","ownership":"retained"}`)
	r.owned = map[string][]contexts.OwnedObject{"example": {{Kind: "Machine", Name: "partial-list", Life: "realized"}}}
	r.ownedErr = contexts.ErrUnreadableEvidence
	s := service(t, r, sourceFixture("/synthetic/input"))
	request := contexts.DeleteRequest{Name: "example", Purge: true}
	result, err := s.Delete(t.Context(), request)
	requireCode(t, err, "context.unsafe-delete")
	if result != nil || slices.Contains(r.calls, "delete") {
		t.Fatalf("unacknowledged deletion = %+v, calls = %v", result, r.calls)
	}
	request.AllowOrphans = true
	result, err = s.Delete(t.Context(), request)
	if err != nil || result == nil || !result.OrphansAbandoned || len(result.Abandoned) != 0 ||
		r.deletionPlan == nil || r.deletionPlan.Abandons != contexts.AbandonsUnlisted ||
		!strings.Contains(r.confirmed, "its owned inventory cannot be read") || strings.Contains(r.confirmed, "partial-list") {
		t.Fatalf("acknowledged unlisted deletion = %+v, plan = %+v, confirmation = %q (%v)", result, r.deletionPlan, r.confirmed, err)
	}
}
