//go:build linux && amd64

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
)

const corpusDirectory = "testdata/stores"

type corpusRecorder struct {
	t        *testing.T
	ctx      context.Context
	admitted map[string]context.Context
	store    *operationstore.Store
	revision string
}

func (r corpusRecorder) register(id, source string, plan reconciliation.Plan, edit func(*operationstore.Operation)) operationstore.Operation {
	r.t.Helper()
	digest, err := plan.Digest()
	if err != nil {
		r.t.Fatal(err)
	}
	stamp := exitStamp().Format("2006-01-02T15:04:05Z")
	operation := operationstore.Operation{
		Contracts: fixtureContracts(r.t, plan), Version: operationstore.OperationVersion, ID: id, Verb: plan.Verb,
		Context: "alpha", Revision: r.revision, PlanDigest: digest, AutomationDigest: strings.Repeat("b", 64),
		Executable: exitBuild().Executable, Closure: exitClosure(), Source: source, Bindings: []string{}, State: reconciliation.OperationRunning, Created: stamp, Updated: stamp,
	}
	if edit != nil {
		edit(&operation)
	}
	ctx := r.ctx
	if plan.Verb == reconciliation.Apply {
		ctx = admitFixtureApply(ctx, r.t, r.store, operation, plan)
	}
	r.admitted[id] = ctx
	if _, err := r.store.Register(ctx, operation, plan); err != nil {
		r.t.Fatalf("register %s: %v %+v", id, err, diagnostics.Of(err))
	}
	return operation
}

func (r corpusRecorder) attempt(id, block string, finish func(number int)) {
	r.t.Helper()
	number, err := r.store.StartAttempt(r.admitted[id], id, block, exitBuild())
	if err != nil {
		r.t.Fatal(err)
	}
	if finish != nil {
		finish(number)
	}
}

func (r corpusRecorder) complete(id, block string, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState) func(int) {
	return func(number int) {
		r.t.Helper()
		if err := r.store.CompleteAttempt(r.admitted[id], id, block, number, outcome, effect, state, json.RawMessage(`{}`)); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r corpusRecorder) finish(operation operationstore.Operation, state reconciliation.OperationState) {
	r.t.Helper()
	if err := settleOperation(r.ctx, r.store, operation.ID, state); err != nil {
		r.t.Fatal(err)
	}
}

// corpusHost is the artifact server's synthetic host: it keeps each target as
// a marker file, fails or cancels the invocation at the target named by
// failOn or cancelOn, and otherwise proves the effect it made.
type corpusHost struct {
	root, failOn, cancelOn string
	cancel                 context.CancelFunc
}

func (h *corpusHost) Run(_ context.Context, run lifecycle.RunRequest) (lifecycle.RunResult, error) {
	request, err := artifactserver.DecodeRequest(run.Canonical)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	name := request.Identity.Service
	key := run.Operation + " " + name
	switch key {
	case h.failOn:
		return lifecycle.RunResult{}, diagnostics.NewFailure("runner.exited-before-load", "synthetic failure before mutation", "")
	case h.cancelOn:
		h.cancel()
		return lifecycle.RunResult{}, context.Canceled
	}
	path := filepath.Join(h.root, name)
	present := run.Operation == "apply"
	switch run.Operation {
	case "apply":
		err = os.WriteFile(path, []byte(run.Digest), 0600)
	case "destroy":
		err = os.Remove(path)
	case lifecycle.ObserveOperation:
		_, statErr := os.Stat(path)
		present = statErr == nil
	}
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	outcome := reconciliation.OutcomeChanged
	if run.Operation == lifecycle.ObserveOperation {
		outcome = reconciliation.OutcomeUnchanged
	}
	evidence := artifactserver.Evidence{Request: adapterprotocol.Digest(run.Digest), Absent: !present, Postcondition: true, Listeners: []artifactserver.ListenerEvidence{}}
	if present {
		evidence.Unit, evidence.Container, evidence.ContentRoot, evidence.StartedAfterFiles = "active", adapterprotocol.NewImageText(request.Image), true, true
		for _, target := range request.ProbeTargets() {
			evidence.Listeners = append(evidence.Listeners, artifactserver.ListenerEvidence{
				Name: adapterprotocol.NewNameText(target.Name), Address: adapterprotocol.NewAddressText(target.Address), Port: target.Port, Protocol: artifactserver.ListenerProtocol(target.Protocol), Status: adapterprotocol.NewValueText("HTTP/1.1 200 OK"),
			})
		}
	}
	data, err := json.Marshal(evidence)
	return lifecycle.RunResult{Outcome: outcome, Evidence: data}, err
}

// corpusEngine is the real CLI, compiler, context store and artifact server
// capability over a synthetic host, as the fix-pack worker wires them.
type corpusEngine struct {
	t          *testing.T
	root       string
	repository *contextfs.Store
	services   cli.Services
	host       *corpusHost
}

func newCorpusEngine(t *testing.T, base string, host *corpusHost) *corpusEngine {
	t.Helper()
	root := filepath.Join(base, "state")
	executable := lifecycle.Executable{Version: "corpus", SHA256: strings.Repeat("c", 64)}
	repository := contextfs.New(contextfs.Options{
		Root: root, Logs: filepath.Join(base, "logs"), Owner: &contextfs.Ownership{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())},
		Operations: operationStores(systemClock{}, executable, nil),
	})
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	deps.Controller.Lock = runtimeLock(lock)
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository, Setup: repository, Selection: deps.Selection,
		Host: testLifecycleHost{}, Guard: testLifecycleGuard{}, Presenter: testLifecyclePresenter{},
		Executable: executable, Logs: repository,
		JournalActor: func(context.Context) (operationstore.JournalActor, error) {
			return operationstore.JournalActor{UID: 1000, Login: "corpus"}, nil
		},
		Capabilities: capabilityResolver{{kind: artifactserver.Kind, implementation: artifactserver.Implementation, family: managedservice.Family, capability: artifactserver.New(host, systemClock{})}},
	}
	return &corpusEngine{t: t, root: root, repository: repository, services: assembleServices(deps), host: host}
}

func (e *corpusEngine) run(ctx context.Context, args ...string) int {
	e.t.Helper()
	var out, errOut strings.Builder
	return runServices(ctx, args, &out, &errOut, e.services)
}

func (e *corpusEngine) require(want int, args ...string) {
	e.t.Helper()
	var out, errOut strings.Builder
	if code := runServices(e.t.Context(), args, &out, &errOut, e.services); code != want {
		e.t.Fatalf("%v exited %d, want %d:\n%s%s", args, code, want, out.String(), errOut.String())
	}
}

func corpusInput(t *testing.T, directory string, names ...string) string {
	t.Helper()
	content := syntheticEnvironment + "\n---\n" + serviceHost
	for index, name := range names {
		content += fmt.Sprintf("\n---\napiVersion: bootwright.io/v1alpha1\nkind: ArtifactServer\nmetadata: {name: %s}\nspec:\n  management: managed\n  machineRef: service-host\n  bindAddress: 192.0.2.10\n  listeners: [{name: http, protocol: http, port: %d}]\n  image: {public: 'example.test/http@sha256:%s'}\n", name, 8080+index, strings.Repeat("a", 64))
	}
	path := filepath.Join(directory, "input.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// corpusShape builds one stored shape into base, a state root and its log root,
// and lists the previews it is read through besides the inspections. A written
// shape ends in an operation the record store's writers wrote, which keeps no
// log, so its logs are not read.
type corpusShape struct {
	build    func(t *testing.T, base string)
	previews [][]string
	written  bool
}

var (
	previewApply   = []string{"apply", "--context", "alpha", "--dry-run"}
	previewDestroy = []string{"destroy", "--context", "alpha", "--dry-run"}
	previewBoth    = [][]string{previewApply, previewDestroy}
)

// corpusWork makes the directory a shape imports its input from. A record's
// input digest covers the path it was imported under, so the corpus holds this
// path; it lies under /tmp, whose names carry nothing of the host that
// generated the corpus, which a path under a home directory would.
func corpusWork(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "bootwright-corpus-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	return directory
}

type corpusJourney func(e *corpusEngine, input func(names ...string) string)

func engineShape(journey corpusJourney) func(*testing.T, string) {
	return func(t *testing.T, base string) {
		t.Helper()
		work := corpusWork(t)
		e := newCorpusEngine(t, base, &corpusHost{root: t.TempDir()})
		journey(e, func(names ...string) string { return corpusInput(t, work, names...) })
	}
}

func (e *corpusEngine) begin(input string) {
	e.t.Helper()
	e.require(0, "context", "init", "--name", "alpha", "-f", input)
	publishCompletedSetup(e.t, e.repository)
}

func (e *corpusEngine) applyAll() {
	e.t.Helper()
	e.require(0, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
}

func (e *corpusEngine) interrupt(operation, verb string) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(e.t.Context())
	e.host.cancelOn, e.host.cancel = operation, cancel
	e.run(ctx, verb, "--context", "alpha", "--yes", "--parallelism", "1")
}

// plan is the frozen plan of the context's current operation.
func (e *corpusEngine) records(read func(store *operationstore.Store, current operationstore.Operation, plan reconciliation.Plan)) {
	e.t.Helper()
	ctx := context.Background()
	err := e.repository.MutateLifecycle(ctx, "alpha", func(tx lifecycle.Transaction) error {
		store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
		index, err := store.Index(ctx)
		if err != nil {
			return err
		}
		current, err := store.ReadOperation(ctx, index.Current)
		if err != nil {
			return err
		}
		plan, err := store.ReadPlan(ctx, current.ID)
		if err != nil {
			return err
		}
		read(store, current, plan)
		return nil
	})
	if err != nil {
		e.t.Fatalf("reading the records: %+v", diagnostics.Of(err))
	}
}

// scratchPlan is the plan of a real apply of every named ArtifactServer, from
// a context of its own, so a hand-written record carries requests the capability
// decodes and block identities the engine assigns.
func scratchPlan(t *testing.T, names ...string) reconciliation.Plan {
	t.Helper()
	e := newCorpusEngine(t, t.TempDir(), &corpusHost{root: t.TempDir()})
	e.begin(corpusInput(t, corpusWork(t), names...))
	e.applyAll()
	var plan reconciliation.Plan
	e.records(func(_ *operationstore.Store, _ operationstore.Operation, frozen reconciliation.Plan) { plan = frozen })
	return plan
}

// retained keeps the blocks of plan that realize the named ArtifactServers.
func retained(t *testing.T, plan reconciliation.Plan, names ...string) reconciliation.Plan {
	t.Helper()
	ids := make([]string, 0, len(names))
	for _, name := range names {
		ids = append(ids, artifactserver.BlockID(name))
	}
	kept, err := plan.Retain(ids)
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

var corpusShapes = map[string]corpusShape{
	"apply-done": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.begin(input("alpha", "bravo"))
		e.applyAll()
	}), previewBoth, false},
	"apply-failed": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.begin(input("alpha", "bravo"))
		e.host.failOn = "apply bravo"
		e.require(1, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
	}), previewBoth, false},
	"apply-interrupted": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.begin(input("alpha", "bravo"))
		e.interrupt("apply bravo", "apply")
	}), previewBoth, false},
	"destroy-running": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.begin(input("alpha", "bravo"))
		e.applyAll()
		e.interrupt("destroy bravo", "destroy")
	}), [][]string{previewDestroy}, false},
	"additive-lineage": {engineShape(func(e *corpusEngine, input func(...string) string) {
		both := scratchPlan(e.t, "alpha", "bravo")
		e.begin(input("alpha"))
		e.applyAll()
		e.require(0, "context", "update", "--name", "alpha", "-f", input("alpha", "bravo"), "--yes")
		var first operationstore.Operation
		e.records(func(_ *operationstore.Store, current operationstore.Operation, _ reconciliation.Plan) {
			first = current
		})
		e.write(func(r corpusRecorder) {
			added := r.register("op-"+strings.Repeat("03", 16), "", retained(r.t, both, "bravo"), func(o *operationstore.Operation) {
				o.Predecessor, o.PreviousPublished = first.ID, first.ID
			})
			r.attempt(added.ID, artifactserver.BlockID("bravo"), r.complete(added.ID, artifactserver.BlockID("bravo"), reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
			r.finish(added, reconciliation.OperationDone)
		})
	}), previewBoth, true},
	"destroy-staged": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.begin(input("alpha", "bravo"))
		e.applyAll()
		var applied operationstore.Operation
		var plan reconciliation.Plan
		e.records(func(_ *operationstore.Store, current operationstore.Operation, frozen reconciliation.Plan) {
			applied, plan = current, frozen
		})
		e.write(func(r corpusRecorder) {
			block := artifactserver.BlockID("bravo")
			inverse, err := retained(r.t, plan, "bravo").Inverse()
			if err != nil {
				r.t.Fatal(err)
			}
			removal := r.register("op-"+strings.Repeat("02", 16), applied.ID, inverse, func(o *operationstore.Operation) {
				o.PreviousPublished = applied.ID
				o.Stage = &operationstore.Stage{Floor: reconciliation.StageMachines, TakenBack: []string{block}}
			})
			r.attempt(removal.ID, block, r.complete(removal.ID, block, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
			r.finish(removal, reconciliation.OperationDone)
		})
		trimmed := mutationRecord(e.t, "op-"+strings.Repeat("02", 16), reconciliation.Evidence{Operation: reconciliation.MutationNone, Ownership: reconciliation.OwnershipRetained})
		if err := os.WriteFile(filepath.Join(e.root, "contexts", "alpha", "state", "mutation.json"), trimmed, 0600); err != nil {
			e.t.Fatal(err)
		}
	}), previewBoth, true},
}

// write appends records to the current context with the record store's own
// writers, over the revision and input digest it now selects.
func (e *corpusEngine) write(write func(r corpusRecorder)) {
	e.t.Helper()
	ctx := context.Background()
	err := e.repository.MutateLifecycle(ctx, "alpha", func(tx lifecycle.Transaction) error {
		write(corpusRecorder{t: e.t, ctx: ctx, admitted: map[string]context.Context{}, store: operationstore.New(tx.Operations(), tx.Logs(), exitStamp),
			revision: tx.Identity().Revision})
		return nil
	})
	if err != nil {
		e.t.Fatalf("writing the records: %+v", diagnostics.Of(err))
	}
}

// copyTree copies the state root and the log root of a corpus store into dest
// as the owner-only trees the store requires, since a checkout keeps no such
// modes, and leaves out the links, which a checkout cannot hold as files.
// Reading a store back restores the empty parts directory git cannot keep and
// the link its log root keeps to the newest log, and binds the store to the
// directories it now lives in.
func copyTree(t *testing.T, source, dest string, reading bool) {
	t.Helper()
	for _, tree := range []string{"state", "logs"} {
		err := filepath.WalkDir(filepath.Join(source, tree), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.Type()&fs.ModeSymlink != 0 {
				return err
			}
			relative, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			target := filepath.Join(dest, relative)
			if entry.IsDir() {
				return os.MkdirAll(target, 0700)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0600)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if reading {
		stores, _ := filepath.Glob(filepath.Join(dest, "state", "contexts", "*", "secrets"))
		for _, store := range stores {
			if err := os.MkdirAll(filepath.Join(store, "parts"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		restoreLogLink(t, dest)
		bindStore(t, filepath.Join(dest, "state"))
	}
}

// restoreLogLink points the context's current log link at the operation its
// index names, as the log root keeps it.
func restoreLogLink(t *testing.T, base string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "state", "contexts", "alpha", "state", "operations", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index struct{ Current string }
	if err := json.Unmarshal(data, &index); err != nil || index.Current == "" {
		t.Fatalf("the corpus index names no current operation (%v)", err)
	}
	if err := os.Symlink(filepath.Join("operations", index.Current), filepath.Join(base, "logs", "contexts", "alpha", "current")); err != nil {
		t.Fatal(err)
	}
}

var (
	contextBinding    = regexp.MustCompile(`("name":"alpha"[^{}]*?"directoryDevice":)\d+(,"directoryInode":)\d+(,"directoryBirth":)"[^"]*"`)
	controllerBinding = regexp.MustCompile(`("controller":\{[^{}]*?"directoryDevice":)\d+(,"directoryInode":)\d+(,"directoryBirth":)"[^"]*"`)
	selectionDigest   = regexp.MustCompile(`"selectionDigest":"[0-9a-f]{64}"`)
	receiptBinding    = regexp.MustCompile(`"incarnation":"[^"]*"`)
	receiptPrevious   = regexp.MustCompile(`"previousDigest":"[0-9a-f]{64}"`)
	anotherBuildField = regexp.MustCompile(`"anotherBuild":(true|false)`)
)

// anotherBuildOfRecord is what a reader built as the corpus engine is must
// report for the store's current operation: whether the record's automation
// digest or executable differs from this build's. A shape the engine ran stores
// the digest of the automation it was generated with, so it reads as another
// build once ansible/ changes; a shape the record writers wrote stores a
// constant that never equals it.
func anotherBuildOfRecord(t *testing.T, base string) bool {
	t.Helper()
	operations := filepath.Join(base, "state", "contexts", "alpha", "state", "operations")
	var index struct{ Current string }
	var record struct {
		AutomationDigest string
		Executable       struct{ Version, Commit string }
	}
	data, err := os.ReadFile(filepath.Join(operations, "index.json"))
	if err != nil || json.Unmarshal(data, &index) != nil || index.Current == "" {
		t.Fatalf("the corpus index names no current operation (%v)", err)
	}
	data, err = os.ReadFile(filepath.Join(operations, index.Current, "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	return record.AutomationDigest != ansible.Digest() || record.Executable.Version != "corpus" || record.Executable.Commit != ""
}

// pinAnotherBuild holds the status's anotherBuild to what its stored record
// implies and returns the text with that field as its golden pins it, since the
// golden was generated under an automation identity that any edit under ansible/
// changes.
func pinAnotherBuild(t *testing.T, name, base string, text []byte) []byte {
	t.Helper()
	var status struct {
		Result struct{ Lifecycle struct{ AnotherBuild *bool } }
	}
	if err := json.Unmarshal(text, &status); err != nil || status.Result.Lifecycle.AnotherBuild == nil {
		t.Fatalf("%s: the status reports no anotherBuild (%v)", name, err)
	}
	if want := anotherBuildOfRecord(t, base); *status.Result.Lifecycle.AnotherBuild != want {
		t.Errorf("%s: the status reports anotherBuild %t, its stored record implies %t", name, *status.Result.Lifecycle.AnotherBuild, want)
	}
	if *update {
		return text
	}
	golden, err := os.ReadFile(filepath.Join("testdata", name+".golden"))
	if err != nil {
		return text
	}
	pinned := anotherBuildField.Find(golden)
	if pinned == nil {
		return text
	}
	return anotherBuildField.ReplaceAllLiteral(text, pinned)
}

func directoryIdentity(t *testing.T, path string) (syscall.Stat_t, unix.Statx_t) {
	t.Helper()
	var info syscall.Stat_t
	if err := syscall.Stat(path, &info); err != nil {
		t.Fatal(err)
	}
	var statx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &statx); err != nil || statx.Mask&unix.STATX_BTIME == 0 {
		message := "the filesystem reports no directory birth time, which a context's incarnation needs"
		if *update {
			t.Fatal(message + "; regenerate the corpus on a filesystem that does")
		}
		t.Skip(message)
	}
	return info, statx
}

func bindEntry(t *testing.T, registry []byte, pattern *regexp.Regexp, directory string) []byte {
	t.Helper()
	if len(pattern.FindAllIndex(registry, -1)) != 1 {
		t.Fatalf("the registry does not bind %s exactly once", directory)
	}
	info, statx := directoryIdentity(t, directory)
	return pattern.ReplaceAll(registry, []byte(fmt.Sprintf(`${1}%d${2}%d${3}"b%d.%09d"`, info.Dev, info.Ino, statx.Btime.Sec, statx.Btime.Nsec)))
}

// bindStore binds a copied store to the directories it now lives in. The
// registry records the device, inode and birth of both directories. Each
// receipt is rewritten with the copied context's identity along its digest
// chain and the registry takes the head's digest.
func bindStore(t *testing.T, root string) {
	t.Helper()
	directory := filepath.Join(root, "contexts", "alpha")
	info, statx := directoryIdentity(t, directory)
	incarnation := fmt.Sprintf("%d:%d:b%d.%09d", info.Dev, info.Ino, statx.Btime.Sec, statx.Btime.Nsec)
	receipts, err := filepath.Glob(filepath.Join(directory, "desired-state", "selection-history", "selection-*.json"))
	if err != nil || len(receipts) == 0 {
		t.Fatalf("the corpus holds no selection receipt (%v)", err)
	}
	slices.Sort(receipts)
	var head [sha256.Size]byte
	for index, name := range receipts {
		receipt, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		receipt = receiptBinding.ReplaceAll(receipt, []byte(`"incarnation":"`+incarnation+`"`))
		if index > 0 {
			receipt = receiptPrevious.ReplaceAll(receipt, []byte(`"previousDigest":"`+hex.EncodeToString(head[:])+`"`))
		}
		if err := os.WriteFile(name, receipt, 0600); err != nil {
			t.Fatal(err)
		}
		head = sha256.Sum256(receipt)
	}
	path := filepath.Join(root, "registry.json")
	registry, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	registry = bindEntry(t, registry, contextBinding, directory)
	registry = bindEntry(t, registry, controllerBinding, filepath.Join(root, "controller", "record"))
	if !selectionDigest.Match(registry) {
		t.Fatal("the registry holds no selection digest")
	}
	registry = selectionDigest.ReplaceAll(registry, []byte(`"selectionDigest":"`+hex.EncodeToString(head[:])+`"`))
	if err := os.WriteFile(path, registry, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestStoreCorpusIsRegenerated rewrites the corpus and, with the reader below,
// its output goldens:
//
//	./scripts/go test ./cmd/bootwright -run 'TestStoreCorpusIsRegenerated|TestEveryStoreShapeInTheCorpusReads' -update
//
// Every shape is built in full under a staging directory first and replaces the
// corpus by a rename, so a failed run leaves the corpus as it was. Regeneration
// rewrites every file, since identities and times are generated.
func TestStoreCorpusIsRegenerated(t *testing.T) {
	if !*update {
		t.Skip("run with -update to rewrite " + corpusDirectory)
	}
	directoryIdentity(t, t.TempDir())
	staging, previous := corpusDirectory+".new", corpusDirectory+".old"
	if err := os.RemoveAll(staging); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(staging) })
	for name, shape := range corpusShapes {
		built := t.TempDir()
		shape.build(t, built)
		copyTree(t, built, filepath.Join(staging, name), false)
	}
	if err := os.RemoveAll(previous); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(corpusDirectory, previous); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Rename(staging, corpusDirectory); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(previous); err != nil {
		t.Fatal(err)
	}
}

// TestEveryStoreShapeInTheCorpusReads reads each stored shape through the real
// wiring: every inspection exits 0 with no record-decode or store stop, each
// shape's previews run, and the status and history JSON of each shape is held
// to its golden, so a change to what a stored record means to a reader shows.
func TestEveryStoreShapeInTheCorpusReads(t *testing.T) {
	shapes, err := os.ReadDir(corpusDirectory)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(shapes))
	for _, shape := range shapes {
		names = append(names, shape.Name())
	}
	want := make([]string, 0, len(corpusShapes))
	for name := range corpusShapes {
		want = append(want, name)
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("the corpus holds %q, the generator writes %q", names, want)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			copyTree(t, filepath.Join(corpusDirectory, name), base, true)
			engine := newCorpusEngine(t, base, &corpusHost{root: t.TempDir()})
			read := func(args ...string) string {
				t.Helper()
				var out, errOut strings.Builder
				code := runServices(t.Context(), args, &out, &errOut, engine.services)
				if text := out.String() + errOut.String(); code != 0 || strings.Contains(text, "operations.record") || strings.Contains(text, "context.state") {
					t.Errorf("%s: %v exited %d:\n%s", name, args, code, text)
				}
				return out.String()
			}
			status := []byte(read("status", "--context", "alpha", "--output", "json"))
			matchesTextGolden(t, "store-corpus-"+name+"-status", pinAnotherBuild(t, "store-corpus-"+name+"-status", base, status))
			matchesTextGolden(t, "store-corpus-"+name+"-history", []byte(read("status", "--context", "alpha", "--history", "--output", "json")))
			inspections := [][]string{{"status", "--context", "alpha"}, {"diff", "--context", "alpha"}}
			if !corpusShapes[name].written {
				inspections = append(inspections, []string{"logs", "--context", "alpha", "--output", "json"})
			}
			for _, args := range inspections {
				read(args...)
			}
			for _, args := range corpusShapes[name].previews {
				read(args...)
			}
		})
	}
}
