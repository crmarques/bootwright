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

const (
	corpusApplied  = "op-" + "01010101010101010101010101010101"
	corpusAdded    = "op-" + "03030303030303030303030303030303"
	corpusRemoval  = "op-" + "02020202020202020202020202020202"
	corpusRetained = `{"version":1,"operation":"applied","ownership":"retained"}` + "\n"
)

func corpusPlan(t *testing.T, verb reconciliation.Verb, ids ...string) reconciliation.Plan {
	t.Helper()
	definitions := make([]reconciliation.BlockDefinition, 0, len(ids))
	for _, id := range ids {
		stage := reconciliation.StageInfrastructureServices
		if id == "bravo" {
			stage = reconciliation.StageMachines
		}
		definitions = append(definitions, reconciliation.BlockDefinition{
			ID: id, Description: "serve " + id, Stage: stage,
			Kind: "ArtifactServer", Object: id, Implementation: "artifact-server-nginx-v1",
			ContentDigest: artifactserver.ContentDigest(), Request: json.RawMessage(`{"name":"` + id + `"}`),
			Groups: []reconciliation.Group{{ID: "pull-image", Description: "acquire the pinned server image", Machines: []string{"service-host"}}},
		})
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(err)
	}
	if verb == reconciliation.Destroy {
		if plan, err = plan.Inverse(); err != nil {
			t.Fatal(err)
		}
	}
	return plan
}

type corpusRecorder struct {
	t        *testing.T
	ctx      context.Context
	admitted map[string]context.Context
	store    *operationstore.Store
	revision string
	input    string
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
		Context: "alpha", Revision: r.revision, InputDigest: r.input, PlanDigest: digest, AutomationDigest: strings.Repeat("b", 64),
		Closure: exitClosure(), Source: source, Bindings: []string{}, State: reconciliation.OperationRunning, Created: stamp, Updated: stamp,
	}
	if edit != nil {
		edit(&operation)
	}
	ctx := r.ctx
	if plan.Verb == reconciliation.Apply {
		ctx = admitFixtureApply(ctx, r.t, r.store, operation, plan)
	}
	r.admitted[id] = ctx
	if err := r.store.Register(ctx, operation, plan); err != nil {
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
	operation.State = state
	if err := r.store.UpdateOperation(r.ctx, operation); err != nil {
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
	evidence := artifactserver.Evidence{Request: run.Digest, Absent: !present, Postcondition: true, Listeners: []artifactserver.ListenerEvidence{}}
	if present {
		evidence.Unit, evidence.Container, evidence.ContentRoot, evidence.StartedAfterFiles = "active", request.Image, true, true
		for _, target := range request.ProbeTargets() {
			evidence.Listeners = append(evidence.Listeners, artifactserver.ListenerEvidence{
				Name: target.Name, Address: target.Address, Port: target.Port, Protocol: target.Protocol, Status: "HTTP/1.1 200 OK",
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
	input      string
	repository *contextfs.Store
	services   cli.Services
	host       *corpusHost
}

func newCorpusEngine(t *testing.T, root string, host *corpusHost) *corpusEngine {
	t.Helper()
	repository := testRepository(root)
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

// corpusShape builds one stored shape. A shape built from hand-written records
// holds requests no capability decodes, so it is read by the inspections only.
type corpusShape struct {
	build    func(t *testing.T, root string)
	previews [][]string
}

var (
	previewApply   = []string{"apply", "--context", "alpha", "--dry-run"}
	previewDestroy = []string{"destroy", "--context", "alpha", "--dry-run"}
	previewBoth    = [][]string{previewApply, previewDestroy}
)

func engineShape(build func(e *corpusEngine, input func(names ...string) string)) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		t.Helper()
		work := corpusWorkDirectory(t)
		host := &corpusHost{root: t.TempDir()}
		e := newCorpusEngine(t, root, host)
		input := func(names ...string) string { return corpusInput(t, work, names...) }
		build(e, input)
	}
}

var corpusShapes = map[string]corpusShape{
	"apply-done": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.require(0, "context", "init", "--name", "alpha", "-f", input("alpha", "bravo"))
		publishCompletedSetup(e.t, e.repository)
		e.require(0, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
	}), previewBoth},
	"apply-failed": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.require(0, "context", "init", "--name", "alpha", "-f", input("alpha", "bravo"))
		publishCompletedSetup(e.t, e.repository)
		e.host.failOn = "apply bravo"
		e.require(1, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
	}), previewBoth},
	"apply-interrupted": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.require(0, "context", "init", "--name", "alpha", "-f", input("alpha", "bravo"))
		publishCompletedSetup(e.t, e.repository)
		ctx, cancel := context.WithCancel(e.t.Context())
		e.host.cancelOn, e.host.cancel = "apply bravo", cancel
		e.run(ctx, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
	}), previewBoth},
	"destroy-running": {engineShape(func(e *corpusEngine, input func(...string) string) {
		e.require(0, "context", "init", "--name", "alpha", "-f", input("alpha", "bravo"))
		publishCompletedSetup(e.t, e.repository)
		e.require(0, "apply", "--context", "alpha", "--yes", "--parallelism", "1")
		ctx, cancel := context.WithCancel(e.t.Context())
		e.host.cancelOn, e.host.cancel = "destroy bravo", cancel
		e.run(ctx, "destroy", "--context", "alpha", "--yes", "--parallelism", "1")
	}), [][]string{previewDestroy}},
	"additive-lineage": {writtenShape((corpusRecorder).additiveLineage), nil},
	"destroy-staged":   {writtenShape((corpusRecorder).stagedDestroy), nil},
}

func writtenShape(write func(corpusRecorder)) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		t.Helper()
		work := corpusWorkDirectory(t)
		e := newCorpusEngine(t, root, &corpusHost{root: t.TempDir()})
		e.require(0, "context", "init", "--name", "alpha", "-f", corpusInput(t, work, "alpha", "bravo"))
		ctx := context.Background()
		if err := e.repository.MutateLifecycle(ctx, "alpha", func(tx lifecycle.Transaction) error {
			write(corpusRecorder{t: t, ctx: ctx, admitted: map[string]context.Context{}, store: operationstore.New(tx.Operations(), tx.Logs(), exitStamp),
				revision: tx.Identity().Revision, input: inputDigestOf(tx.Inputs())})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "contexts", "alpha", "state", "mutation.json"), []byte(corpusRetained), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (r corpusRecorder) additiveLineage() {
	operation := r.register(corpusApplied, "", corpusPlan(r.t, reconciliation.Apply, "alpha"), nil)
	r.attempt(corpusApplied, "alpha", r.complete(corpusApplied, "alpha", reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
	r.finish(operation, reconciliation.OperationDone)
	added := r.register(corpusAdded, "", corpusPlan(r.t, reconciliation.Apply, "bravo"), func(o *operationstore.Operation) {
		o.Predecessor, o.PreviousPublished = corpusApplied, corpusApplied
	})
	r.attempt(corpusAdded, "bravo", r.complete(corpusAdded, "bravo", reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
	r.finish(added, reconciliation.OperationDone)
}

func (r corpusRecorder) stagedDestroy() {
	operation := r.register(corpusApplied, "", corpusPlan(r.t, reconciliation.Apply, "alpha", "bravo"), nil)
	for _, block := range []string{"alpha", "bravo"} {
		r.attempt(corpusApplied, block, r.complete(corpusApplied, block, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
	}
	r.finish(operation, reconciliation.OperationDone)
	staged := r.register(corpusRemoval, corpusApplied, corpusPlan(r.t, reconciliation.Destroy, "bravo"), func(o *operationstore.Operation) {
		o.Stage = &operationstore.Stage{Floor: reconciliation.StageMachines, TakenBack: []string{"bravo"}}
	})
	r.attempt(corpusRemoval, "bravo", r.complete(corpusRemoval, "bravo", reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone))
	r.finish(staged, reconciliation.OperationDone)
}

// copyTree copies a corpus store into dest as the owner-only tree the store
// requires, since a checkout keeps no such modes, and binds each registry
// record to the copied context directory, whose device and inode the copy
// changed.
func copyTree(t *testing.T, source, dest string) {
	t.Helper()
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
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
	bindRegistry(t, dest)
}

var (
	registryBinding = regexp.MustCompile(`"directoryDevice":\d+,"directoryInode":\d+`)
	registryDigest  = regexp.MustCompile(`"selectionDigest":"[0-9a-f]{64}"`)
	receiptBinding  = regexp.MustCompile(`"incarnation":"[^"]*"`)
	receiptPrevious = regexp.MustCompile(`"previousDigest":"[0-9a-f]{64}"`)
)

// bindRegistry binds the copied context to the directory it now lives in. The
// registry records that directory's device and inode, and each selection
// receipt names its incarnation, which adds the directory's birth time, so a
// copy shares none of them: the receipt is rewritten and the registry takes
// its new digest.
func bindRegistry(t *testing.T, root string) {
	t.Helper()
	directory := filepath.Join(root, "contexts", "alpha")
	var info syscall.Stat_t
	if err := syscall.Stat(directory, &info); err != nil {
		t.Fatal(err)
	}
	var statx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, directory, 0, unix.STATX_BTIME, &statx); err != nil || statx.Mask&unix.STATX_BTIME == 0 {
		t.Skip("the filesystem reports no directory birth time, which a context's incarnation needs")
	}
	incarnation := fmt.Sprintf("%d:%d:b%d.%09d", info.Dev, info.Ino, statx.Btime.Sec, statx.Btime.Nsec)
	receipts, err := filepath.Glob(filepath.Join(directory, "desired-state", "selection-history", "selection-*.json"))
	if err != nil || len(receipts) == 0 {
		t.Fatalf("the corpus holds no selection receipt (%v)", err)
	}
	slices.Sort(receipts)
	var sum [sha256.Size]byte
	for index, name := range receipts {
		receipt, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		receipt = receiptBinding.ReplaceAll(receipt, []byte(`"incarnation":"`+incarnation+`"`))
		if index > 0 {
			receipt = receiptPrevious.ReplaceAll(receipt, []byte(`"previousDigest":"`+hex.EncodeToString(sum[:])+`"`))
		}
		if err := os.WriteFile(name, receipt, 0600); err != nil {
			t.Fatal(err)
		}
		sum = sha256.Sum256(receipt)
	}
	path := filepath.Join(root, "registry.json")
	registry, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !registryBinding.Match(registry) || !registryDigest.Match(registry) {
		t.Fatal("the registry binds no context directory or selection")
	}
	bound := 0
	registry = registryBinding.ReplaceAllFunc(registry, func([]byte) []byte {
		bound++
		held := info
		if bound > 1 {
			if err := syscall.Stat(filepath.Join(root, "controller", "record"), &held); err != nil {
				t.Fatal(err)
			}
		}
		return []byte(fmt.Sprintf(`"directoryDevice":%d,"directoryInode":%d`, held.Dev, held.Ino))
	})
	registry = registryDigest.ReplaceAll(registry, []byte(`"selectionDigest":"`+hex.EncodeToString(sum[:])+`"`))
	if err := os.WriteFile(path, registry, 0600); err != nil {
		t.Fatal(err)
	}
}

// corpusWork is the fixed directory every shape imports its input from. A
// record's input digest covers the paths it was imported under, so the corpus
// holds no path of the host that generated it only if they are all this one.
const corpusWork = "/tmp/bootwright-store-corpus"

func corpusWorkDirectory(t *testing.T) string {
	t.Helper()
	if err := os.RemoveAll(corpusWork); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(corpusWork, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(corpusWork) })
	return corpusWork
}

// TestStoreCorpusIsRegenerated rewrites the corpus: ./scripts/go test
// ./cmd/bootwright -run TestStoreCorpusIsRegenerated -update
func TestStoreCorpusIsRegenerated(t *testing.T) {
	if !*update {
		t.Skip("run with -update to rewrite " + corpusDirectory)
	}
	if err := os.RemoveAll(corpusDirectory); err != nil {
		t.Fatal(err)
	}
	for name, shape := range corpusShapes {
		built := filepath.Join(t.TempDir(), "state")
		shape.build(t, built)
		copyTree(t, built, filepath.Join(corpusDirectory, name))
	}
}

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
			root := filepath.Join(t.TempDir(), "state")
			copyTree(t, filepath.Join(corpusDirectory, name), root)
			engine := newCorpusEngine(t, root, &corpusHost{root: t.TempDir()})
			commands := [][]string{{"status", "--context", "alpha"}, {"status", "--context", "alpha", "--history"}, {"diff", "--context", "alpha"}}
			commands = append(commands, corpusShapes[name].previews...)
			for _, args := range commands {
				var out, errOut strings.Builder
				code := runServices(t.Context(), args, &out, &errOut, engine.services)
				if text := out.String() + errOut.String(); code != 0 || strings.Contains(text, "operations.record") || strings.Contains(text, "context.state") {
					t.Errorf("%s: %v exited %d:\n%s", name, args, code, text)
				}
			}
		})
	}
}
