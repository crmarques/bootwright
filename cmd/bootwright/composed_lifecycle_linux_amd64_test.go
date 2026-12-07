//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/stagelocal"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/ansiblerunner"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

const (
	composedExample       = "lab-rhel-3-nodes"
	composedPrerequisites = "controller-prerequisites"
)

// bounded is a context every Service call of the test runs under: it ends
// when the test does, so a failed check cancels a held apply, and after five
// minutes at most.
func bounded(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// composedLab is one context of the three-node example applied and destroyed
// through a lifecycle Service composed as production composes it, over the
// real runner whose adapters are ledgered shell processes. Each block's
// adapter answers with the contract suite's presence or absence evidence for
// its frozen request, as the effect it last completed left it.
type composedLab struct {
	t        *testing.T
	service  lifecycle.Service
	adapters *ledgeredAdapters
	plan     reconciliation.Plan
	blocks   map[string]reconciliation.Block
	rows     map[string]contractRow
	mutex    sync.Mutex
	requests map[string]lifecycle.RunRequest
	lent     map[string]map[string]secrets.Material
	present  map[string]bool
	acts     map[string]ledgeredAct
	// stopped stands in for the operator's machine stop a destroy requires:
	// every present Machine then reports its domain shut off.
	stopped bool
	// foreign names the domains outside this context the provider host's
	// quiescence probe finds plugged into its network.
	foreign []string
}

// composedRunner records each run's request for its adapter before the real
// runner starts it. An observation lends no material files, so it reads the
// copy of the material its block's last mutation was lent, as a readiness
// re-proof observes a done server whose attempt cleared its own.
type composedRunner struct {
	runner ansiblerunner.Runner
	lab    *composedLab
}

func (r composedRunner) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.lab.mutex.Lock()
	if result, probed := hostGuests(request, r.lab.foreign...); probed {
		r.lab.mutex.Unlock()
		return result, nil
	}
	recorded := request
	if request.Operation == "observe" {
		recorded.Material = r.lab.lent[request.Block]
	} else {
		r.lab.lent[request.Block] = copiedMaterial(request.Material)
	}
	r.lab.requests[request.Block] = recorded
	r.lab.mutex.Unlock()
	return r.runner.Run(ctx, request)
}

// composedClients is the controller prerequisites binding, which runs no
// adapter: it plans as production does and marks the ledger itself, holding
// its apply open as an adapter lingers, so the test installs nothing on this
// host and a block started before it ends still shows.
type composedClients struct {
	clients.Capability
	lab *composedLab
}

func (c composedClients) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	c.lab.mark("start", execution.Block.ID, "apply")
	select {
	case <-ctx.Done():
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	c.lab.setPresent(execution.Block.ID, true)
	c.lab.mark("end", execution.Block.ID, "apply")
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: c.lab.evidence(execution.Block, true)}, nil
}

func (c composedClients) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	if c.lab.isPresent(execution.Block.ID) {
		return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: c.lab.evidence(execution.Block, true)}, nil
	}
	return lifecycle.Observation{Effect: reconciliation.EffectNoEffect, Evidence: c.lab.evidence(execution.Block, true)}, nil
}

// sharedAutomation stages the embedded automation once for the whole test and
// hands it to every invocation and every admission run, as one invocation
// shares it among its runs, and releases it when the test ends: the staging
// is not what the test proves, and staging it per invocation and per
// admission job would cost most of its time.
type sharedAutomation struct {
	staged prerequisites.StagedAutomation
}

func newSharedAutomation(t *testing.T) sharedAutomation {
	t.Helper()
	staged, err := stagelocal.NewAutomationStager(filepath.Join(t.TempDir(), "staging")).Stage(context.Background())
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	t.Cleanup(staged.Release)
	return sharedAutomation{staged: staged}
}

func (s sharedAutomation) Stage(context.Context) (prerequisites.StagedAutomation, error) {
	staged := s.staged
	staged.Release = func() {}
	return staged, nil
}

func (s sharedAutomation) StageForAdmission(ctx context.Context, _ string) (prerequisites.StagedAutomation, error) {
	return s.Stage(ctx)
}

func copiedMaterial(material map[string]secrets.Material) map[string]secrets.Material {
	copied := make(map[string]secrets.Material, len(material))
	for name, held := range material {
		parts := map[secrets.Part][]byte{}
		for _, part := range held.Parts() {
			parts[part], _ = held.Part(part)
		}
		copied[name] = secrets.NewMaterial(parts)
	}
	return copied
}

func newComposedLab(t *testing.T, automation sharedAutomation) *composedLab {
	t.Helper()
	lab := &composedLab{t: t, rows: map[string]contractRow{}, requests: map[string]lifecycle.RunRequest{}, lent: map[string]map[string]secrets.Material{}, present: map[string]bool{}, acts: map[string]ledgeredAct{}}
	for _, row := range contractRows() {
		if _, seen := lab.rows[row.implementation]; !seen {
			lab.rows[row.implementation] = row
		}
	}
	lab.adapters = newLedgeredAdapters(t, lab.act)
	services, repository, deps := productionSourcesWiring(t, composedExample, composedExample, exampleDirectory(t, composedExample))
	if err := repository.MutateSetup(context.Background(), func(tx prerequisites.SetupTransaction) error {
		return tx.Record(context.Background(), prerequisites.SetupState{Format: prerequisites.SetupStateFormat, Receipt: &prerequisites.HostReceipt{
			Platform: prerequisites.ReceiptPlatform{ID: "fedora", VersionID: "44", Like: []string{}, Architecture: "amd64", Glibc: "2.43", Tested: true},
			Lock:     testRuntimeLock.Digest, Closure: strings.Repeat("b", 64), Packages: []prerequisites.ReceiptPackage{},
			Runtime: prerequisites.ReceiptRuntime{Digest: strings.Repeat("c", 64), Interpreter: "/usr/bin/python3.14", Python: "3.14.8", ABI: "3.14", AnsibleCore: testRuntimeLock.AnsibleCore},
		}})
	}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	deps.Lifecycle.Setup = repository
	contextRun(t, services, 0, "secret", "generate", "--context", composedExample)
	compiler := wireCompiler()
	secrets := wireSecrets(deps, compiler)
	scratch := t.TempDir()
	if err := os.Chmod(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	runner := ansiblerunner.Isolated(operationPlaybook(), t.TempDir(), scratch, automation, lab.adapters.command).AdmitReadOnly(readOnlyOperations()...)
	bindings := buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), composedRunner{runner: runner, lab: lab}, exampleMediaRecords{})
	for index, binding := range bindings {
		if binding.implementation == clients.Implementation {
			bindings[index].capability = composedClients{Capability: binding.capability.(clients.Capability), lab: lab}
		}
	}
	options := lifecycleOptions(deps.Lifecycle, systemClock{}, runner, bindings)
	options.Lock = lifecycle.RuntimeLock{Digest: testRuntimeLock.Digest, AnsibleCore: testRuntimeLock.AnsibleCore}
	lab.service = lifecycle.New(deps.Lifecycle.Workspace, compiler, secrets.binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, bindings, options)
	previewed, err := lab.service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: composedExample, Verb: reconciliation.Apply})
	if err != nil {
		t.Fatalf("the preview refuses: %v (%+v)", err, diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, exampleDirectory(t, composedExample))
	offline, err := lifecycle.PlanOffline(context.Background(), bindings, offlineOptions(), previewed.Context, state, nil)
	if err != nil {
		t.Fatalf("PlanOffline refuses: %+v", diagnostics.Of(err))
	}
	lab.plan = offline.Plan
	lab.blocks = map[string]reconciliation.Block{}
	for _, block := range lab.plan.Blocks {
		lab.blocks[block.ID] = block
	}
	return lab
}

func (l *composedLab) mark(kind, block, operation string) {
	file, err := os.OpenFile(l.adapters.ledger, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		l.t.Error(err)
		return
	}
	defer file.Close()
	if _, err := file.WriteString(kind + " " + block + " " + operation + "\n"); err != nil {
		l.t.Error(err)
	}
}

func (l *composedLab) setPresent(block string, present bool) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.present[block] = present
}

func (l *composedLab) isPresent(block string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.present[block]
}

// evidence is the contract suite's presence or absence evidence for block,
// with the material its last run was lent.
func (l *composedLab) evidence(block reconciliation.Block, present bool) json.RawMessage {
	row, ok := l.rows[block.Implementation]
	if !ok {
		l.t.Errorf("no contract row offers evidence for %s", block.Implementation)
		return json.RawMessage(`{}`)
	}
	l.mutex.Lock()
	request, stopped := l.requests[block.ID], l.stopped
	l.mutex.Unlock()
	execution := lifecycle.Execution{Block: block, Context: request.Context, Material: request.Material}
	if present && stopped && block.Implementation == libvirt.MachineImplementation {
		return contractPresenceOver(l.t, row, execution, block.RequestDigest, map[string]any{"state": "shut off", "power": "Off"})
	}
	if present {
		return contractPresence(l.t, row, execution, block.RequestDigest)
	}
	return contractAbsence(l.t, row, execution, block.RequestDigest)
}

// act is what the adapter for one run of block does: the act the scenario
// set for its operation, with the evidence of the effect it leaves.
func (l *composedLab) act(id, operation string) ledgeredAct {
	l.mutex.Lock()
	act := l.acts[id+" "+operation]
	l.mutex.Unlock()
	block, ok := l.blocks[id]
	if !ok {
		l.t.Errorf("a run names block %q, which the plan does not freeze", id)
		return ledgeredAct{Fail: true}
	}
	switch operation {
	case "apply":
		if !act.Fail && !act.Hold {
			l.setPresent(id, true)
		}
		act.Outcome = reconciliation.OutcomeChanged
	case "destroy":
		if !act.Fail && !act.Hold {
			l.setPresent(id, false)
		}
		act.Outcome = reconciliation.OutcomeChanged
		if row := l.rows[block.Implementation]; row.destroyOutcome != "" {
			act.Outcome = row.destroyOutcome
		}
	default:
		act.Outcome = reconciliation.OutcomeUnchanged
	}
	if operation == "apply" && block.Implementation == installation.Implementation {
		request, err := installation.DecodeRequest(block.Request)
		if err != nil {
			l.t.Errorf("read the frozen installer request for %s: %v", id, err)
			return ledgeredAct{Fail: true}
		}
		marker, err := installation.MarkerFor(request, block.RequestDigest)
		if err != nil {
			l.t.Errorf("derive the installer marker for %s: %v", id, err)
			return ledgeredAct{Fail: true}
		}
		encoded, err := json.Marshal(map[string]string{"marker": string(marker)})
		if err != nil {
			l.t.Errorf("encode the installer marker for %s: %v", id, err)
			return ledgeredAct{Fail: true}
		}
		act.Preparation = string(encoded)
	}
	act.Evidence = string(l.evidence(block, l.isPresent(id)))
	return act
}

// groups are the plan's blocks that may run side by side: the infrastructure
// services with the substrate host, the Machines, and the installations; and
// the one tree publication every installation requires.
func (l *composedLab) groups() (services, machines, installs []string, tree string) {
	for _, block := range l.plan.Blocks {
		switch {
		case block.Stage == reconciliation.StageInfrastructureServices || block.Implementation == libvirt.HostImplementation:
			services = append(services, block.ID)
		case block.Implementation == libvirt.MachineImplementation:
			machines = append(machines, block.ID)
		case block.Implementation == installation.Implementation:
			installs = append(installs, block.ID)
		case block.Implementation == installation.TreeImplementation:
			tree = block.ID
		}
	}
	return services, machines, installs, tree
}

// script sets the acts of the next runs: each block of a group waits for its
// siblings to start and lingers, so a sibling the engine holds back or a
// dependent it starts early shows in the ledger.
func (l *composedLab) script(operation string, linger time.Duration, groups [][]string, acts map[string]ledgeredAct) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.acts = map[string]ledgeredAct{}
	for _, block := range l.plan.Blocks {
		l.acts[block.ID+" "+operation] = ledgeredAct{Linger: linger}
	}
	for _, group := range groups {
		for _, id := range group {
			l.acts[id+" "+operation] = ledgeredAct{Linger: linger, Peers: slices.DeleteFunc(slices.Clone(group), func(peer string) bool { return peer == id })}
		}
	}
	for key, act := range acts {
		l.acts[key+" "+operation] = act
	}
}

// waitForMark returns once the ledger holds mark after its first skip marks.
func (l *composedLab) waitForMark(skip int, mark ledgerMark) {
	l.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !slices.Contains(l.adapters.marks(l.t)[skip:], mark) {
		if time.Now().After(deadline) {
			l.t.Fatalf("the ledger never held %v", mark)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lastPosition is the index of the last mark of kind for block and
// operation, or -1 when the ledger holds none.
func lastPosition(marks []ledgerMark, kind, block, operation string) int {
	for index := len(marks) - 1; index >= 0; index-- {
		if marks[index] == (ledgerMark{Kind: kind, Block: block, Operation: operation}) {
			return index
		}
	}
	return -1
}

// frozenEdges are the dependencies the example's reviewed plan golden freezes
// for each block of one section, "apply" or "removal": the ordering the
// ledger is held to, read apart from the plan this build makes, so an edge
// the build drops still binds. A stop step runs no adapter, so its edges are
// left out.
func frozenEdges(t *testing.T, section string) map[string][]string {
	t.Helper()
	golden, err := os.ReadFile(filepath.Join("testdata", "plans", composedExample+".golden"))
	if err != nil {
		t.Fatal(err)
	}
	edges, inside, block := map[string][]string{}, false, ""
	for _, line := range strings.Split(string(golden), "\n") {
		switch {
		case strings.HasPrefix(line, "# "):
			inside = line == "# "+section
		case !inside:
		case strings.HasPrefix(line, "block "+reconciliation.StopGatePrefix):
			block = ""
		case strings.HasPrefix(line, "block "):
			block = strings.TrimPrefix(line, "block ")
			edges[block] = []string{}
		case block != "" && strings.HasPrefix(line, "  depends "):
			edges[block] = slices.DeleteFunc(strings.Fields(strings.TrimPrefix(line, "  depends ")), func(id string) bool { return strings.HasPrefix(id, reconciliation.StopGatePrefix) })
		}
	}
	if len(edges) != 13 {
		t.Fatalf("the %s section of the %s plan golden freezes %d blocks", section, composedExample, len(edges))
	}
	return edges
}

// requireDependencyOrder holds the ledger to the frozen edges: every block
// that started this operation started after each of its dependencies ended
// it. Only a dependency named settled, one an earlier invocation finished,
// may mark nothing.
func requireDependencyOrder(t *testing.T, edges map[string][]string, marks []ledgerMark, operation string, settled ...string) {
	t.Helper()
	for block, dependencies := range edges {
		start := position(marks, "start", block, operation)
		if start < 0 {
			continue
		}
		for _, dependency := range dependencies {
			if position(marks, "start", dependency, operation) < 0 {
				if !slices.Contains(settled, dependency) {
					t.Errorf("%s %s started, and its dependency %s never did:\n%v", operation, block, dependency, marks)
				}
				continue
			}
			if end := lastPosition(marks, "end", dependency, operation); end < 0 || end > start {
				t.Errorf("%s %s started before its dependency %s ended:\n%v", operation, block, dependency, marks)
			}
		}
	}
}

// requireOverlap holds a group to running side by side: each member started
// before any member ended.
func requireOverlap(t *testing.T, marks []ledgerMark, operation string, group []string) {
	t.Helper()
	for _, id := range group {
		for _, peer := range group {
			if start, end := position(marks, "start", id, operation), position(marks, "end", peer, operation); start < 0 || end < 0 || start > end {
				t.Errorf("%s %s did not run beside %s:\n%v", operation, id, peer, marks)
			}
		}
	}
}

// requireEnded holds each block to one start and one end of the operation.
func requireEnded(t *testing.T, marks []ledgerMark, operation string, blocks ...string) {
	t.Helper()
	for _, id := range blocks {
		starts := slices.ContainsFunc(marks, func(mark ledgerMark) bool { return mark == ledgerMark{Kind: "start", Block: id, Operation: operation} })
		if !starts || position(marks, "end", id, operation) < 0 || lastPosition(marks, "start", id, operation) != position(marks, "start", id, operation) {
			t.Errorf("%s %s did not run exactly once to its end:\n%v", operation, id, marks)
		}
	}
}

// requireNoTimeout holds every barrier to have met its peers: an adapter
// that waited past its bound marks timeout.
func requireNoTimeout(t *testing.T, marks []ledgerMark) {
	t.Helper()
	if slices.ContainsFunc(marks, func(mark ledgerMark) bool { return mark.Kind == "timeout" }) {
		t.Errorf("an adapter's barrier gave up waiting:\n%v", marks)
	}
}

func requireDone(t *testing.T, result *lifecycle.OperationResult, plan reconciliation.Plan) {
	t.Helper()
	if result == nil || len(slices.DeleteFunc(slices.Clone(result.Blocks), func(block lifecycle.BlockResult) bool {
		return strings.HasPrefix(block.ID, reconciliation.StopGatePrefix)
	})) != len(plan.Blocks) {
		t.Fatalf("the operation reports %+v", result)
	}
	for _, block := range result.Blocks {
		if block.State != string(reconciliation.BlockDone) {
			t.Errorf("%s ended %s", block.ID, block.State)
		}
	}
}

// The three-node example runs through the composed Service and the real
// runner (specs/state-reconciliation.md, Plan and execution, and Retry and
// admission): every edge its reviewed plan golden freezes is checked, and
// the adapters' timing lets the controller prerequisites, the Machines' host,
// the publication's artifact server, the publication and the last Machine
// each be the dependency that ends last, so dropping any of those edges
// shows; the services, the Machines and the installations each run side by
// side; a failed publication starts none of its dependents while its running
// siblings finish with their scratch and effects; a cancelled apply repeated
// continues to the same end without applying a done block again; and the
// destroy honours the frozen removal edges.
func TestComposedLifecycleHonoursFrozenDependenciesOverTheRealRunner(t *testing.T) {
	t.Parallel()
	began := time.Now()
	automation := newSharedAutomation(t)
	t.Run("apply then destroy", func(t *testing.T) {
		t.Parallel()
		lab := newComposedLab(t, automation)
		services, machines, installs, tree := lab.groups()
		if len(services) != 5 || len(machines) != 3 || len(installs) != 3 || tree == "" {
			t.Fatalf("the example plans services %v, machines %v, installations %v and tree %q", services, machines, installs, tree)
		}
		last := machines[len(machines)-1]
		lab.script("apply", 300*time.Millisecond, [][]string{services, machines, installs}, map[string]ledgeredAct{
			tree: {Linger: time.Second},
			last: {Peers: slices.DeleteFunc(slices.Clone(machines), func(id string) bool { return id == last }), Linger: 2 * time.Second},
		})
		result, err := lab.service.Apply(bounded(t), lifecycle.ApplyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}})
		if err != nil {
			t.Fatalf("the apply failed: %+v", diagnostics.Of(err))
		}
		requireDone(t, result, lab.plan)
		marks := lab.adapters.marks(t)
		requireEnded(t, marks, "apply", slices.Concat(services, machines, installs, []string{tree})...)
		requireDependencyOrder(t, frozenEdges(t, "apply"), marks, "apply")
		requireNoTimeout(t, marks)
		for _, group := range [][]string{services, machines, installs} {
			requireOverlap(t, marks, "apply", group)
		}
		if publication := position(marks, "end", tree, "apply"); slices.ContainsFunc(installs, func(id string) bool { return position(marks, "start", id, "apply") < publication }) {
			t.Errorf("an installation started before the one tree publication ended:\n%v", marks)
		}
		applied := len(marks)
		inverse, err := lab.plan.Inverse()
		if err != nil {
			t.Fatal(err)
		}
		lab.script("destroy", 200*time.Millisecond, nil, nil)
		lab.mutex.Lock()
		lab.stopped = true
		lab.mutex.Unlock()
		reviewed, err := lab.service.Plan(bounded(t), lifecycle.PlanRequest{ContextName: composedExample, Verb: reconciliation.Destroy, Command: lifecycle.Command{Parallelism: 16}})
		if err != nil {
			t.Fatalf("the destroy preview failed: %+v", diagnostics.Of(err))
		}
		result, err = lab.service.Destroy(bounded(t), lifecycle.DestroyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}, Authorizations: reviewed.Authorizations})
		if err != nil {
			t.Fatalf("the destroy failed: %+v", diagnostics.Of(err))
		}
		requireDone(t, result, inverse)
		marks = lab.adapters.marks(t)[applied:]
		requireEnded(t, marks, "destroy", slices.Concat(services, machines, installs, []string{tree})...)
		if position(marks, "start", composedPrerequisites, "destroy") >= 0 {
			t.Errorf("the retained %s ran an adapter on destroy:\n%v", composedPrerequisites, marks)
		}
		requireDependencyOrder(t, frozenEdges(t, "removal"), marks, "destroy")
		requireNoTimeout(t, marks)
	})
	t.Run("failure and cancellation", func(t *testing.T) {
		t.Parallel()
		lab := newComposedLab(t, automation)
		services, machines, installs, tree := lab.groups()
		apply := func(ctx context.Context) (*lifecycle.OperationResult, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			return lab.service.Apply(ctx, lifecycle.ApplyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}})
		}
		lab.script("apply", time.Second, [][]string{machines}, map[string]ledgeredAct{tree: {Fail: true, Peers: machines}})
		if _, err := apply(bounded(t)); err == nil {
			t.Fatal("an apply whose tree publication failed succeeded")
		}
		marks := lab.adapters.marks(t)
		requireEnded(t, marks, "apply", slices.Concat(services, machines)...)
		requireDependencyOrder(t, frozenEdges(t, "apply"), marks, "apply")
		if position(marks, "fail", tree, "apply") < 0 || slices.ContainsFunc(installs, func(id string) bool { return position(marks, "start", id, "apply") >= 0 }) {
			t.Fatalf("a dependent of the failed publication started, or it marked no failure:\n%v", marks)
		}
		if slices.ContainsFunc(marks, func(mark ledgerMark) bool { return mark.Kind == "lost" }) {
			t.Fatalf("a sibling of the failed publication lost its scratch:\n%v", marks)
		}
		for _, id := range slices.Concat(services, machines) {
			if !lab.isPresent(id) {
				t.Errorf("the failed publication took back %s's effect", id)
			}
		}
		failed := len(marks)
		lab.script("apply", 0, nil, map[string]ledgeredAct{tree: {Hold: true}})
		ctx, cancel := context.WithCancel(bounded(t))
		t.Cleanup(cancel)
		ended := make(chan error, 1)
		go func() {
			_, err := apply(ctx)
			ended <- err
		}()
		lab.waitForMark(failed, ledgerMark{Kind: "start", Block: tree, Operation: "apply"})
		cancel()
		if err := <-ended; err == nil {
			t.Fatal("a cancelled apply succeeded")
		}
		canceled := len(lab.adapters.marks(t))
		lab.script("apply", 0, nil, nil)
		result, err := apply(bounded(t))
		if err != nil {
			t.Fatalf("the repeated apply failed: %+v", diagnostics.Of(err))
		}
		requireDone(t, result, lab.plan)
		marks = lab.adapters.marks(t)
		requireDependencyOrder(t, frozenEdges(t, "apply"), marks[canceled:], "apply", slices.Concat(services, machines, []string{composedPrerequisites})...)
		requireNoTimeout(t, marks)
		requireEnded(t, marks[canceled:], "apply", append([]string{tree}, installs...)...)
		for _, id := range slices.Concat(services, machines) {
			if position(marks[failed:], "start", id, "apply") >= 0 {
				t.Errorf("the continuation applied %s again:\n%v", id, marks[failed:])
			}
		}
	})
	t.Run("a stopped artifact server refuses the tree that borrows it", func(t *testing.T) {
		t.Parallel()
		lab := newComposedLab(t, automation)
		_, _, _, tree := lab.groups()
		lab.script("apply", 0, nil, map[string]ledgeredAct{tree: {Fail: true}})
		if _, err := lab.service.Apply(bounded(t), lifecycle.ApplyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}}); err == nil {
			t.Fatal("an apply whose tree publication failed succeeded")
		}
		var server reconciliation.Block
		for _, id := range lab.blocks[tree].Dependencies {
			if lab.blocks[id].Implementation == "artifact-server-nginx-v1" {
				server = lab.blocks[id]
			}
		}
		if server.ID == "" || !lab.isPresent(server.ID) {
			t.Fatalf("the tree publication %s borrows no present artifact server: %v", tree, lab.blocks[tree].Dependencies)
		}
		failed := len(lab.adapters.marks(t))
		lab.setPresent(server.ID, false)
		lab.script("apply", 0, nil, nil)
		_, err := lab.service.Apply(bounded(t), lifecycle.ApplyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}})
		refused := false
		for _, reported := range diagnostics.Of(err) {
			refused = refused || reported.Code == "apply.serving-unready" && strings.Contains(reported.Message, "ArtifactServer/"+server.Object) && strings.Contains(reported.Message, tree)
		}
		if !refused {
			t.Fatalf("a continuation over a stopped artifact server = %+v", diagnostics.Of(err))
		}
		if marks := lab.adapters.marks(t)[failed:]; position(marks, "start", tree, "apply") >= 0 {
			t.Fatalf("the tree publication started over a stopped artifact server:\n%v", marks)
		}
	})
	t.Cleanup(func() { t.Logf("wall time %s", time.Since(began)) })
}

// A domain this context does not own, plugged into a network its provider
// host owns, refuses a fresh destroy before it registers: the host's probe
// names the network, the domain and the remedy, no adapter runs a removal
// and no guest is deleted. Once the domain is gone the same destroy
// completes.
func TestAForeignDomainOnAnOwnedNetworkRefusesBeforeRegistration(t *testing.T) {
	t.Parallel()
	lab := newComposedLab(t, newSharedAutomation(t))
	services, machines, installs, tree := lab.groups()
	lab.script("apply", 0, nil, nil)
	result, err := lab.service.Apply(bounded(t), lifecycle.ApplyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}})
	if err != nil {
		t.Fatalf("the apply failed: %+v", diagnostics.Of(err))
	}
	requireDone(t, result, lab.plan)
	applied := len(lab.adapters.marks(t))
	operations := func() int {
		status, err := lab.service.Status(bounded(t), lifecycle.StatusRequest{ContextName: composedExample, History: true})
		if err != nil || status.History == nil {
			t.Fatalf("status failed: %+v", diagnostics.Of(err))
		}
		return len(status.History.Operations)
	}
	registered := operations()
	lab.script("destroy", 0, nil, nil)
	lab.mutex.Lock()
	lab.stopped, lab.foreign = true, []string{"hand-made"}
	lab.mutex.Unlock()
	reviewed, err := lab.service.Plan(bounded(t), lifecycle.PlanRequest{ContextName: composedExample, Verb: reconciliation.Destroy, Command: lifecycle.Command{Parallelism: 16}})
	if err != nil {
		t.Fatalf("the destroy preview failed: %+v", diagnostics.Of(err))
	}
	destroy := lifecycle.DestroyRequest{ContextName: composedExample, SkipConfirmation: true, Command: lifecycle.Command{Parallelism: 16}, Authorizations: reviewed.Authorizations}
	_, err = lab.service.Destroy(bounded(t), destroy)
	refused := false
	for _, reported := range diagnostics.Of(err) {
		refused = refused || reported.Code == "destroy.in-use" && strings.Contains(reported.Message, "network lab carries domain hand-made") &&
			strings.Contains(reported.Remediation, "stop domain hand-made or detach it from network lab on the provider host")
	}
	if !refused {
		t.Fatalf("a destroy over a foreign domain = %+v", diagnostics.Of(err))
	}
	if marks := lab.adapters.marks(t)[applied:]; slices.ContainsFunc(marks, func(mark ledgerMark) bool { return mark.Operation == "destroy" }) {
		t.Fatalf("a refused destroy ran a removal:\n%v", marks)
	}
	for _, id := range machines {
		if !lab.isPresent(id) {
			t.Errorf("a refused destroy deleted %s", id)
		}
	}
	if after := operations(); after != registered {
		t.Fatalf("a refused destroy registered an operation: %d operations, then %d", registered, after)
	}
	lab.mutex.Lock()
	lab.foreign = nil
	lab.mutex.Unlock()
	inverse, err := lab.plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	result, err = lab.service.Destroy(bounded(t), destroy)
	if err != nil {
		t.Fatalf("the destroy once the domain left failed: %+v", diagnostics.Of(err))
	}
	requireDone(t, result, inverse)
	requireEnded(t, lab.adapters.marks(t)[applied:], "destroy", slices.Concat(services, machines, installs, []string{tree})...)
}
