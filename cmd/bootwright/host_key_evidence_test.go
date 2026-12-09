//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

type heldHostKeyReader struct{ *readerFake }

func (r heldHostKeyReader) HeldApplyEvidence(ctx context.Context, contextName, kind, object, _ string) ([]lifecycle.BlockEvidence, error) {
	return r.Evidence(ctx, contextName, kind, object)
}

// Persist a synthetic completed removal through the real store, then inspect it
// through the command and production wiring without running any native effect.
func TestClusterInfoAfterDestroyReadsRemovalEvidenceAsUnavailable(t *testing.T) {
	t.Parallel()
	services, repository, input, root := contextFixture(t)
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	state, _ := compileAcceptance(t, exampleDirectory(t, "libvirt-3-nodes-ceph"))
	services.EnvironmentInspection = wireInspection(labSessionState{effective: state.Effective()}, services.Lifecycle.(lifecycle.Service), secretCustody(services).(*custody.Service), nil, nil)
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{{
		ID: "install-rhel-01", Description: "install the guest", Stage: reconciliation.StageInfrastructureServices,
		Kind: installation.Kind, Object: "rhel-01", Implementation: installation.Implementation,
		ContentDigest: installation.ContentDigest(), Request: json.RawMessage(`{}`),
		Groups: []reconciliation.Group{{ID: "install", Description: "install the guest", Machines: []string{"rhel-01"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeRecords(t, repository, func(ctx context.Context, store *operationstore.Store) {
		applied := "op-" + strings.Repeat("01", 16)
		registerDone(ctx, t, store, applied, "", plan, "install-rhel-01")
		removal, err := plan.Inverse()
		if err != nil {
			t.Fatal(err)
		}
		digest, err := removal.Digest()
		if err != nil {
			t.Fatal(err)
		}
		stamp := exitStamp().Format(time.RFC3339)
		operation := operationstore.Operation{Version: operationstore.OperationVersion, ID: "op-" + strings.Repeat("02", 16), Verb: reconciliation.Destroy,
			Contracts: fixtureContracts(t, removal),
			Context:   "alpha", Revision: "rev-" + strings.Repeat("1", 64), PlanDigest: digest, AutomationDigest: strings.Repeat("b", 64),
			Executable: exitBuild().Executable, Closure: exitClosure(), Source: applied, Bindings: []string{}, State: reconciliation.OperationRunning, Created: stamp, Updated: stamp}
		if _, err := store.Register(ctx, operation, removal); err != nil {
			t.Fatal(err)
		}
		number, err := store.StartAttempt(ctx, operation.ID, "install-rhel-01", exitBuild())
		if err != nil {
			t.Fatal(err)
		}
		absence, err := json.Marshal(installation.Evidence{Absent: true, Postcondition: true, Request: installation.Digest(strings.Repeat("c", 64))})
		if err != nil {
			t.Fatal(err)
		}
		if err := installation.ValidateAbsence(absence, strings.Repeat("c", 64)); err != nil {
			t.Fatal(err)
		}
		if err := store.CompleteAttempt(ctx, operation.ID, "install-rhel-01", number, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, absence); err != nil {
			t.Fatal(err)
		}
		if err := settleOperation(ctx, store, operation.ID, reconciliation.OperationDone); err != nil {
			t.Fatal(err)
		}
	})
	before := stateFingerprint(t, root)
	out, stderr := contextRun(t, services, 0, "cluster", "info", "--context", "alpha", "--name", "ceph-lab", "--output", "json")
	result := decodeInspected(t, out)
	if stderr != "" || len(result.Result.Storage) != 1 || string(result.Result.Storage[0]["status"]) != `"unavailable"` {
		t.Fatalf("info = %s, stderr = %s", out, stderr)
	}
	out, stderr = contextRun(t, services, 1, "cluster", "info", "--context", "alpha", "--name", "ceph-lab", "--secrets")
	singleDiagnostic(t, stderr, "access.unavailable")
	if out != "" || !strings.Contains(stderr, "no dashboard administrator password") {
		t.Fatalf("reveal = %q, %q", out, stderr)
	}
	after := stateFingerprint(t, root)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("inspection changed stored state")
	}
}

func TestMachineHostKeysRequiresCompletedApplyEvidence(t *testing.T) {
	t.Parallel()
	setup, original, address, key := installedKeyProof(t)
	for name, tt := range map[string]struct {
		verb           reconciliation.Verb
		state          reconciliation.BlockState
		data           json.RawMessage
		found, failure bool
	}{
		"completed apply":                {reconciliation.Apply, reconciliation.BlockDone, original.Evidence, true, false},
		"pending apply":                  {reconciliation.Apply, reconciliation.BlockPending, original.Evidence, false, false},
		"running apply":                  {reconciliation.Apply, reconciliation.BlockRunning, original.Evidence, false, false},
		"failed apply":                   {reconciliation.Apply, reconciliation.BlockFailed, original.Evidence, false, false},
		"unknown apply":                  {reconciliation.Apply, reconciliation.BlockUnknown, original.Evidence, false, false},
		"destroy with retained host key": {reconciliation.Destroy, reconciliation.BlockDone, original.Evidence, false, false},
		"empty evidence":                 {reconciliation.Apply, reconciliation.BlockDone, nil, false, false},
		"malformed apply":                {reconciliation.Apply, reconciliation.BlockDone, json.RawMessage(`{`), false, true},
		"absent apply":                   {reconciliation.Apply, reconciliation.BlockDone, json.RawMessage(`{"absent":true}`), false, true},
		"invalid key":                    {reconciliation.Apply, reconciliation.BlockDone, json.RawMessage(`{"address":"192.0.2.11","hostKey":"invalid"}`), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			proof := original
			proof.Verb, proof.State, proof.Evidence = tt.verb, tt.state, tt.data
			reader := &readerFake{proofs: map[string][]lifecycle.BlockEvidence{"Machine/" + setup.Object: {proof}}}
			got, found, err := (machineHostKeys{reconciler: heldHostKeyReader{reader}}).HostKey(t.Context(), "alpha", setup.Object)
			if found != tt.found || (err != nil) != tt.failure {
				t.Fatalf("host key = %+v, found %t, error %v", got, found, err)
			}
			if found && (got.Address != address || got.HostKey.Type+" "+got.HostKey.PublicKey != key) {
				t.Fatalf("host key = %+v", got)
			}
		})
	}
	if _, held, err := (machineHostKeys{reconciler: heldHostKeyReader{&readerFake{
		proofs: map[string][]lifecycle.BlockEvidence{"Machine/" + setup.Object: {original, original}},
	}}}).HostKey(t.Context(), "alpha", setup.Object); err == nil || held {
		t.Fatalf("ambiguous installation key returned %t, %v", held, err)
	}
	stale := original
	var receipt installation.Evidence
	if err := json.Unmarshal(original.Evidence, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt.Request = installation.Digest(strings.Repeat("a", 64))
	var err error
	stale.Evidence, err = json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if _, held, err := (machineHostKeys{reconciler: heldHostKeyReader{&readerFake{
		proofs: map[string][]lifecycle.BlockEvidence{"Machine/" + setup.Object: {stale}},
	}}}).HostKey(t.Context(), "alpha", setup.Object); err == nil || held {
		t.Fatalf("an unrelated installation receipt returned %t, %v", held, err)
	}
	if _, found, err := (machineHostKeys{reconciler: heldHostKeyReader{&readerFake{}}}).HostKey(t.Context(), "alpha", "m1"); found || err != nil {
		t.Fatalf("no evidence = %t, %v", found, err)
	}
	failure := errors.New("unreadable lifecycle evidence")
	if _, found, err := (machineHostKeys{reconciler: heldHostKeyReader{&readerFake{failed: failure}}}).HostKey(t.Context(), "alpha", "m1"); found || !errors.Is(err, failure) {
		t.Fatalf("read failure = %t, %v", found, err)
	}
}

func installedKeyProof(t *testing.T) (reconciliation.BlockDefinition, lifecycle.BlockEvidence, string, string) {
	t.Helper()
	requests := plannedInstallations(t, "lab-rhel", "controller", "lab")
	if len(requests) != 1 {
		t.Fatalf("planned %d installations, want one", len(requests))
	}
	request := requests[0]
	setup := lifecycletest.Block(request.Identity.Block, "install the node", installation.Kind, reconciliation.StageMachines, "machine-node")
	setup.Object, setup.Implementation = request.Identity.Object, installation.Implementation
	setup.ContentDigest = installation.ContentDigest()
	var err error
	setup.Request, err = request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := reconciliation.RequestDigest(setup)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := installation.MarkerFor(request, digest)
	if err != nil {
		t.Fatal(err)
	}
	observed := installation.Evidence{
		Address: installation.NewAddressText(request.Address), Request: installation.Digest(digest), Marker: installation.NewGuestText(string(marker)),
		HostKey: installation.NewGuestText("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICG+RadYRVwHqO7OQsOpyh8SDf1tbTQ8PUmgn7UEmou/"),
		Image:   request.Image != nil, Network: true, NetworkReading: installation.NetworkCompared, NetworkReboot: true, NetworkDifferences: []installation.NetworkDifference{},
		Postcondition: true, Power: "On", Reachable: true,
		Tree: request.Tree != nil, Update: installation.UpdateEvidence{State: "none"},
		OS:      installation.OSEvidence{ID: "rhel", VersionID: installation.OSToken(request.ExpectedRelease)},
		SELinux: request.Requires.SELinux,
	}
	if request.TreeMedia != nil {
		observed.TreeIdentity = installation.Digest(request.TreeMedia.SHA256)
	}
	evidence, err := json.Marshal(observed)
	if err != nil {
		t.Fatal(err)
	}
	if err := installation.ValidatePresence(evidence, request, digest, string(marker)); err != nil {
		t.Fatalf("test installation proof: %+v", diagnostics.Of(err))
	}
	return setup, lifecycle.BlockEvidence{
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidence, Operation: "op-test",
		Kind: setup.Kind, Object: setup.Object, Implementation: setup.Implementation,
		Block: reconciliation.Block{BlockDefinition: setup, RequestDigest: digest},
	}, observed.Address.Render(), observed.HostKey.Render()
}

func TestMachineHostKeysReadOnlyTheInstallationTheCurrentDestroyStillHolds(t *testing.T) {
	setup, proof, address, key := installedKeyProof(t)
	target := lifecycletest.Block("machine-node", "realize the node", "Machine", reconciliation.StageMachines)
	target.Object = setup.Object
	sibling := lifecycletest.Block("prepare-guest", "prepare the guest", "Machine", reconciliation.StageMachines, setup.ID)
	sibling.Object = setup.Object
	for _, test := range []struct {
		name, failed string
		held         bool
		mixed        bool
		replace      bool
	}{
		{name: "failed installation removal", failed: setup.ID, held: true},
		{name: "completed installation removal with a live Machine", failed: target.ID},
		{name: "completed destroy"},
		{name: "failed installation removal with a completed sibling", failed: setup.ID, mixed: true},
		{name: "replacement destroy carries back the installation", failed: target.ID, replace: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, name := t.Context(), lifecycletest.ContextName
			blocks := []reconciliation.BlockDefinition{target, setup}
			if test.mixed {
				blocks = append(blocks, sibling)
			}
			f := lifecycletest.New(blocks,
				lifecycletest.Linking(target.ID, lifecycle.HostLink{Machine: target.Object, Relation: lifecycle.Realizes}))
			f.Script(setup.ID, lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: proof.Evidence})
			if _, err := f.Service.Apply(ctx, lifecycle.ApplyRequest{ContextName: name, SkipConfirmation: true}); err != nil {
				t.Fatalf("fixture apply: %+v", diagnostics.Of(err))
			}
			f.Reset()
			if test.failed != "" {
				f.Fail(test.failed, errors.New("fixture removal refused"))
			}
			destroy := lifecycle.DestroyRequest{ContextName: name, SkipConfirmation: true}
			removal, err := f.Service.Destroy(ctx, destroy)
			if (err != nil) != (test.failed != "") {
				t.Fatalf("destroy returned %v", err)
			}
			if test.replace {
				replacement, err := f.Service.Destroy(ctx, destroy)
				if err == nil || replacement == nil || removal == nil || replacement.Receipt.Operation == removal.Receipt.Operation {
					t.Fatalf("replacement = %+v, %v after %+v", replacement, err, removal)
				}
			}
			if published, err := f.Service.AppliedEvidence(ctx, name, "Machine", setup.Object); err != nil || len(published) != len(blocks) {
				t.Fatalf("historical apply evidence = %+v, %v", published, err)
			}
			got, held, err := (machineHostKeys{reconciler: f.Service}).HostKey(ctx, name, setup.Object)
			if err != nil || held != test.held || held && (got.Address != address || got.HostKey.Type+" "+got.HostKey.PublicKey != key) {
				t.Fatalf("held installation key = %+v, %t, %v", got, held, err)
			}
		})
	}
}

func TestMachineHostKeysRequiresTheWholeMachineInTheReceiptSnapshot(t *testing.T) {
	setup, proof, _, _ := installedKeyProof(t)
	target := lifecycletest.Block("machine-node", "realize the node", "Machine", reconciliation.StageMachines)
	target.Object = setup.Object
	sibling := lifecycletest.Block("prepare-guest", "prepare the guest", "Machine", reconciliation.StageMachines, setup.ID)
	sibling.Object = setup.Object
	f := lifecycletest.New([]reconciliation.BlockDefinition{target, setup, sibling},
		lifecycletest.Linking(target.ID, lifecycle.HostLink{Machine: target.Object, Relation: lifecycle.Realizes}))
	f.Script(setup.ID, lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: proof.Evidence})
	f.Fail(sibling.ID, errors.New("fixture preparation refused"))
	ctx, name := t.Context(), lifecycletest.ContextName
	if _, err := f.Service.Apply(ctx, lifecycle.ApplyRequest{ContextName: name, SkipConfirmation: true}); err == nil {
		t.Fatal("apply completed despite the failing preparation")
	}
	published, err := f.Service.AppliedEvidence(ctx, name, "Machine", setup.Object)
	if err != nil || !slices.ContainsFunc(published, func(proof lifecycle.BlockEvidence) bool {
		return proof.Implementation == installation.Implementation && proof.State == reconciliation.BlockDone
	}) {
		t.Fatalf("the installation did not prove its key: %+v, %+v", published, diagnostics.Of(err))
	}
	if _, held, err := (machineHostKeys{reconciler: f.Service}).HostKey(ctx, name, setup.Object); err != nil || held {
		t.Fatalf("the unfinished Machine's key returned %t, %+v", held, diagnostics.Of(err))
	}
}
