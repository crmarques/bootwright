//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func lifecycleFixture(t *testing.T) (*Store, contexts.Record) {
	t.Helper()
	store, sources := fixture(t)
	return store, publish(t, store, "example", sources)
}

func useOperationStore(store *Store) {
	store.options.Operations = func(records, logs operationstore.Area) lifecycle.OperationStore {
		return operationstore.New(records, logs, nil)
	}
}

func TestWorkspaceCurrentOperationReadsTheBoundStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	useOperationStore(store)
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{{
		ID: "alpha", Description: "serve alpha", Stage: reconciliation.StageInfrastructureServices, Kind: "ArtifactServer", Object: "alpha",
		Implementation: "artifact-server-nginx-v1", ContentDigest: strings.Repeat("a", 64), Request: []byte(`{"name":"alpha"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	digest, err := plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	id := "op-" + strings.Repeat("a", 32)
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		operations := operationstore.New(tx.Operations(), tx.Logs(), clock)
		operation := operationstore.Operation{
			Version: operationstore.OperationVersion, ID: id, Verb: reconciliation.Apply, Context: record.Name, OwnershipID: record.OwnershipID,
			Revision: record.Revision, PlanDigest: digest, AutomationDigest: strings.Repeat("c", 64),
			Contracts: fixtureOperationContracts(plan), Executable: operationstore.Executable{SHA256: strings.Repeat("d", 64)},
			Closure:  &operationstore.Closure{Digest: strings.Repeat("e", 64), Python: "3.14", Ansible: "2.21.4"},
			Bindings: []string{}, State: reconciliation.OperationRunning, Created: "2026-01-01T00:00:00Z", Updated: "2026-01-01T00:00:00Z",
		}
		if _, err := operations.Register(operationstore.WithInvocation(ctx, 1), operation, plan); err != nil {
			return err
		}
		operation, err := operations.ReadOperation(ctx, id)
		if err != nil {
			return err
		}
		operation.State = reconciliation.OperationPaused
		return operations.UpdateOperation(ctx, operation)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		current, err := tx.CurrentOperation(ctx, record.Name)
		if err != nil || current == nil || current.Operation != id || current.State != string(reconciliation.OperationPaused) {
			t.Fatalf("current operation = %+v (%v)", current, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleViewExposesTheContextSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	seen := false
	err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
		seen = true
		identity := view.Identity()
		if identity.Name != record.Name || identity.Revision != record.Revision || identity.Mode != "ready" {
			t.Fatalf("identity = %+v, want %+v in mode ready", identity, record)
		}
		if want := strconv.FormatUint(record.DirectoryDevice, 10) + ":" + strconv.FormatUint(record.DirectoryInode, 10) + ":"; record.DirectoryInode == 0 || !strings.HasPrefix(identity.Incarnation, want) || len(identity.Incarnation) <= len(want)+1 {
			t.Fatalf("incarnation = %q, want the registry's directory identity %q and its birth", identity.Incarnation, want)
		}
		if len(view.Inputs().Files) != 1 {
			t.Fatalf("inputs = %+v", view.Inputs())
		}
		if string(view.Evidence()) != pristineMutation {
			t.Fatalf("evidence = %q", view.Evidence())
		}
		if _, found, err := view.Operations().Read(ctx, "index.json", 4096); err != nil || found {
			t.Fatalf("a fresh context already has operation records (%v)", err)
		}
		return nil
	})
	if err != nil || !seen {
		t.Fatalf("read = %v seen=%t", err, seen)
	}
}

func TestLifecycleReadRefusesUnusableContexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := fixture(t)
	if err := store.ReadLifecycle(ctx, "example", func(lifecycle.View) error { return nil }); err == nil {
		t.Fatal("an absent store produced a lifecycle view")
	}
	store, sources := fixture(t)
	publish(t, store, "example", sources)
	for name, target := range map[string]string{"unknown": "missing", "invalid": "Example"} {
		t.Run(name, func(t *testing.T) {
			if err := store.ReadLifecycle(ctx, target, func(lifecycle.View) error { return nil }); err == nil {
				t.Fatal("an unusable context produced a lifecycle view")
			}
		})
	}
	if err := store.ReadLifecycle(ctx, "example", nil); err == nil {
		t.Fatal("a missing callback was accepted")
	}
}

func TestLifecycleReadRefusesAContextWithoutInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, sources := fixture(t)
	var record contexts.Record
	err := store.Transact(ctx, true, sources.Roots, func(tx contexts.Transaction) error {
		var err error
		record, err = tx.Reserve(ctx, "empty", sources.Roots[0], contexts.DefaultConfiguration("empty").Canonical())
		if err != nil {
			return err
		}
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		registry := tx.Registry()
		record.Mode = contexts.Ready
		for i := range registry.Contexts {
			if registry.Contexts[i].Name == record.Name {
				registry.Contexts[i] = record
			}
		}
		return tx.Commit(ctx, registry)
	})
	if err != nil {
		t.Fatal(err)
	}
	readErr := store.ReadLifecycle(ctx, "empty", func(lifecycle.View) error { return nil })
	reported := diagnostics.Of(readErr)
	if readErr == nil || len(reported) != 1 || reported[0].Code != "context.input" || reported[0].Message != "context empty has no desired state" || !strings.Contains(reported[0].Remediation, "bootwright context update --name empty") {
		t.Fatalf("a context without input produced a lifecycle view: %+v", reported)
	}
}

func TestOperationAreaPublishesAndReplacesRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		area := tx.Operations()
		if err := area.WriteExclusive(ctx, "index.json", []byte("{\"version\":1}\n")); err != nil {
			return err
		}
		if err := area.WriteExclusive(ctx, "index.json", []byte("x")); err == nil {
			t.Fatal("an exclusive write overwrote an existing record")
		}
		if err := area.Replace(ctx, "index.json", []byte("next\n"), []byte("wrong")); err == nil {
			t.Fatal("a replacement ignored its expectation")
		}
		if err := area.Replace(ctx, "index.json", []byte("next\n"), []byte("{\"version\":1}\n")); err != nil {
			return err
		}
		data, found, err := area.Read(ctx, "index.json", 4096)
		if err != nil || !found || string(data) != "next\n" {
			t.Fatalf("read back = %q %t (%v)", data, found, err)
		}
		if err := area.Replace(ctx, "fresh.json", []byte("a\n"), nil); err != nil {
			return err
		}
		if err := area.Replace(ctx, "fresh.json", []byte("b\n"), nil); err == nil {
			t.Fatal("a nil expectation overwrote an existing record")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOperationAreaConfinesEveryPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		area := tx.Operations()
		for _, target := range []string{
			"../escape.json", "/absolute.json", "a/../../b.json", "..", ".hidden",
			"UPPER.json", "a b.json", "a\x00b", strings.Repeat("a/", 8) + "deep.json",
			strings.Repeat("x", 129), "-leading", "trailing.", "two.dots.json",
		} {
			if err := area.WriteExclusive(ctx, target, []byte("x\n")); err == nil {
				t.Fatalf("an unsafe path was accepted: %q", target)
			}
			if _, _, err := area.Read(ctx, target, 16); err == nil {
				t.Fatalf("an unsafe path was read: %q", target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOperationAreaIsReadOnlyForInspection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
		area := view.Operations()
		if err := area.WriteExclusive(ctx, "index.json", []byte("x\n")); err == nil {
			t.Fatal("inspection wrote an operation record")
		}
		if err := area.EnsureDirectory(ctx, "op-1"); err == nil {
			t.Fatal("inspection created an operation directory")
		}
		if err := area.Append(ctx, "log.jsonl", []byte("x\n")); err == nil {
			t.Fatal("inspection appended to a log")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOperationCapabilityExpiresWithItsCallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	var escaped operationstore.Area
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		escaped = tx.Operations()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := escaped.WriteExclusive(ctx, "index.json", []byte("x\n")); err == nil {
		t.Fatal("an expired operation capability still wrote")
	}
	if _, _, err := escaped.Read(ctx, "index.json", 16); err == nil {
		t.Fatal("an expired operation capability still read")
	}
}

func TestLifecycleEvidenceIsPublishedUnderItsExpectation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	pending := mutationBytes(t, reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained})
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		if string(tx.Evidence()) != pristineMutation {
			t.Fatalf("initial evidence = %q", tx.Evidence())
		}
		if err := tx.PublishEvidence(ctx, pending); err != nil {
			return err
		}
		if string(tx.Evidence()) != string(pending) {
			t.Fatal("the transaction did not observe its own publication")
		}
		if err := tx.PublishEvidence(ctx, pending); err == nil {
			t.Fatal("the record this transaction already published was published again")
		}
		return tx.PublishEvidence(ctx, nextMutationBytes(t, pending, reconciliation.Evidence{Operation: reconciliation.MutationApplied, Ownership: reconciliation.OwnershipRetained}))
	}); err != nil {
		t.Fatal(err)
	}
	applied := nextMutationBytes(t, pending, reconciliation.Evidence{Operation: reconciliation.MutationApplied, Ownership: reconciliation.OwnershipRetained})
	stored, err := os.ReadFile(filepath.Join(store.options.Root, "contexts", record.Name, "state", "mutation.json"))
	if err != nil || string(stored) != string(applied) {
		t.Fatalf("stored evidence = %q (%v)", stored, err)
	}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.PublishEvidence(ctx, []byte(""))
	}); err == nil {
		t.Fatal("empty evidence was published")
	}
}

func TestSecondLifecycleMutatorRefusesWhileOneHoldsTheStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	other := New(Options{Root: store.options.Root, Owner: &Ownership{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())}})
	err := store.MutateLifecycle(ctx, "example", func(lifecycle.Transaction) error {
		return other.MutateLifecycle(ctx, "example", func(lifecycle.Transaction) error {
			t.Fatal("a second mutator entered the store")
			return nil
		})
	})
	if err == nil {
		t.Fatal("a concurrent lifecycle mutation succeeded")
	}
}

// reserveFixture prepares the host and publishes its controller record, so
// reservations have a record to live in, mirroring a host whose setup
// completed and that a context already bound.
func reserveFixture(t *testing.T, store *Store, _ contexts.Record) {
	t.Helper()
	publishControllerState(t, store, syntheticControllerState(t))
}

// sealedToolArea is the tool area sealedBundleFixture seals, which no other
// test publishes.
var sealedToolArea = strings.Repeat("a", 64)

// sealedBundleFixture binds the context to a prepared host and seals a tool
// area it published, which is the state a controller stage leaves.
func sealedBundleFixture(t *testing.T, store *Store, record contexts.Record) string {
	t.Helper()
	ctx := context.Background()
	reserveFixture(t, store, record)
	err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		if err := tx.Bind(ctx, "controller", syntheticHost(t)); err != nil {
			return err
		}
		area, err := tx.ClientArea(ctx, sealedToolArea)
		if err != nil {
			return err
		}
		if err := area.Write(ctx, "manifest.json", []byte("{}\n"), false); err != nil {
			return err
		}
		return tx.SealClientArea(ctx, sealedToolArea)
	})
	if err != nil {
		t.Fatalf("sealed tool area publication failed: %#v", diagnostics.Of(err))
	}
	return sealedToolArea
}

// A reservation publishes the shared controller record, which must carry the
// bundle attribution forward; dropping it leaves an unreserved directory that
// refuses every later read of the store.
func TestReservationsRetainBundleAttribution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	digest := sealedBundleFixture(t, store, record)
	claim := []infrastructureservices.HostReservation{{
		Context: record.Name, Kind: "proxy", Service: "lab-proxy",
		Keys: []string{"socket:192.0.2.1:3128", "unit:bootwright-proxy"},
	}}
	for _, reserve := range []func(tx lifecycle.Transaction) error{
		func(tx lifecycle.Transaction) error { return tx.Reserve(ctx, claim) },
		func(tx lifecycle.Transaction) error { return tx.ReleaseReservations(ctx) },
	} {
		if err := store.MutateLifecycle(ctx, "example", reserve); err != nil {
			t.Fatalf("reservation publication failed: %#v", diagnostics.Of(err))
		}
		err := store.ReadController(ctx, "", func(view prerequisites.StorageView) error {
			area, err := view.OpenBundle(ctx, digest)
			if err != nil || area == nil {
				t.Fatalf("the sealed bundle is no longer attributed (%v)", err)
			}
			location, err := area.Location(ctx)
			if err != nil || !location.Sealed {
				t.Fatalf("bundle location = %+v (%v)", location, err)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("controller read after a reservation failed: %#v", diagnostics.Of(err))
		}
	}
}

func TestReservationsRefuseAnotherContextsKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	reserveFixture(t, store, record)
	claim := []infrastructureservices.HostReservation{{
		Context: record.Name, Kind: "artifact-server", Service: "lab-artifacts",
		Keys: []string{"socket:192.0.2.1:8443", "unit:bootwright-artifacts"},
	}}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, claim)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, claim)
	}); err != nil {
		t.Fatal("a context could not replace its own reservation:", err)
	}
	foreign := slices.Clone(claim)
	foreign[0].Context = "foreign"
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, foreign)
	}); err == nil {
		t.Fatal("a context reserved on behalf of another context")
	}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.ReleaseReservations(ctx)
	}); err != nil {
		t.Fatal(err)
	}
	err := store.ReadController(ctx, "", func(view prerequisites.StorageView) error {
		if len(view.State.Reservations) != 0 {
			t.Fatalf("reservations survived release: %+v", view.State.Reservations)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A wildcard bind holds its port on every address, so it and a socket at any
// other address on that port refuse each other across contexts.
func TestAWildcardSocketReservationRefusesEveryAddressAtItsPort(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	_, sources := fixture(t)
	publish(t, store, "second", sources)
	reserveFixture(t, store, record)
	reserve := func(name, key string) error {
		return store.MutateLifecycle(ctx, name, func(tx lifecycle.Transaction) error {
			return tx.Reserve(ctx, []infrastructureservices.HostReservation{{
				Context: name, Kind: "proxy", Service: "lab-proxy", Keys: []string{key},
			}})
		})
	}
	for _, test := range []struct{ held, wanted, heldText, wantedText string }{
		{"socket:0.0.0.0:3128", "socket:192.0.2.9:3128", "0.0.0.0:3128", "192.0.2.9:3128"},
		{"socket:192.0.2.9:3128", "socket:0.0.0.0:3128", "192.0.2.9:3128", "0.0.0.0:3128"},
		{"socket::::3128", "socket:192.0.2.9:3128", "[::]:3128", "192.0.2.9:3128"},
	} {
		if err := reserve(record.Name, test.held); err != nil {
			t.Fatalf("reserving %s failed: %#v", test.held, diagnostics.Of(err))
		}
		err := reserve("second", test.wanted)
		want := diagnostics.Diagnostic{
			Severity: "error", Code: "controller.conflict",
			Message: "context " + record.Name + " holds socket " + test.heldText + " for Proxy/lab-proxy, which conflicts with socket " +
				test.wantedText + " that Proxy/lab-proxy of this context claims",
			Object:      &diagnostics.ObjectIdentity{APIVersion: "bootwright.io/v1alpha1", Kind: "Proxy", Name: "lab-proxy"},
			Remediation: "run bootwright destroy --context " + record.Name + " first, or change spec.bindAddress or spec.port on Proxy/lab-proxy",
		}
		if reported := diagnostics.Of(err); len(reported) != 1 || !reflect.DeepEqual(reported[0], want) {
			t.Fatalf("%s beside %s = %#v, want %#v", test.wanted, test.held, reported, want)
		}
	}
	if err := reserve("second", "socket:192.0.2.9:3129"); err != nil {
		t.Fatalf("a socket at another port was refused: %#v", diagnostics.Of(err))
	}
}

// One host has one SSH source filter: a second context whose firewall filters
// SSH sources on a host where another context's filter holds the ssh-ingress
// key refuses controller.conflict when it reserves, before it registers,
// naming the holding context and Machine and the field that drops its own
// claim; it holds nothing afterwards, and a filter on another SSH host is
// admitted.
func TestASecondContextsSSHPolicyRefusesBeforeRegistrationNamingTheHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	_, sources := fixture(t)
	publish(t, store, "second", sources)
	reserveFixture(t, store, record)
	key := infrastructureservices.SSHIngressReservationKey().String()
	reserve := func(name, machine, host string) error {
		return store.MutateLifecycle(ctx, name, func(tx lifecycle.Transaction) error {
			return tx.Reserve(ctx, []infrastructureservices.HostReservation{{
				Context: name, Kind: "os-host-firewall", Service: machine, ObjectKind: "Machine", Keys: []string{host + key},
			}})
		})
	}
	if err := reserve(record.Name, "edge-01", "ssh/192.0.2.9:22/"); err != nil {
		t.Fatalf("the first SSH filter was refused: %#v", diagnostics.Of(err))
	}
	want := diagnostics.Diagnostic{
		Severity: "error", Code: "controller.conflict",
		Message: "context " + record.Name + " holds a ssh-ingress reservation on the SSH host 192.0.2.9:22 for Machine/edge-01, which conflicts with " +
			"the same ssh-ingress reservation that Machine/edge-02 of this context claims",
		Object:      &diagnostics.ObjectIdentity{APIVersion: "bootwright.io/v1alpha1", Kind: "Machine", Name: "edge-02"},
		Remediation: "run bootwright destroy --context " + record.Name + " first, or remove spec.firewall.ssh from Machine/edge-02",
	}
	if reported := diagnostics.Of(reserve("second", "edge-02", "ssh/192.0.2.9:22/")); len(reported) != 1 || !reflect.DeepEqual(reported[0], want) {
		t.Fatalf("a second SSH filter on the host = %#v, want %#v", reported, want)
	}
	err := store.ReadController(ctx, "", func(view prerequisites.StorageView) error {
		for _, held := range view.State.Reservations {
			if held.Context == "second" {
				t.Fatalf("the refused context holds %+v", held)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reserve("second", "edge-02", "ssh/192.0.2.10:22/"); err != nil {
		t.Fatalf("an SSH filter on another host was refused: %#v", diagnostics.Of(err))
	}
}

// A claim placed over SSH is stored with every key qualified by its SSH host
// (Q96), so two contexts of one store refuse each other's conflicting claims
// on one SSH host, an IPv6 host included, and never those on another host or
// on the controller.
func TestSSHQualifiedReservationsConflictOnTheirHostAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	_, sources := fixture(t)
	publish(t, store, "second", sources)
	reserveFixture(t, store, record)
	reserve := func(name, service string, keys ...string) error {
		return store.MutateLifecycle(ctx, name, func(tx lifecycle.Transaction) error {
			return tx.Reserve(ctx, []infrastructureservices.HostReservation{{Context: name, Kind: "proxy", Service: service, Keys: keys}})
		})
	}
	if err := reserve(record.Name, "remote-proxy", "ssh/fd00::10:22/socket:0.0.0.0:3128", "ssh/fd00::10:22/unit:bootwright-remote-proxy"); err != nil {
		t.Fatalf("a qualified claim was refused: %#v", diagnostics.Of(err))
	}
	for _, other := range []string{"ssh/fd00::10:2222/socket:192.0.2.9:3128", "ssh/192.0.2.10:22/socket:192.0.2.9:3128", "socket:192.0.2.9:3128"} {
		if err := reserve("second", "other-proxy", other); err != nil {
			t.Fatalf("%s was refused beside another host's claim: %#v", other, diagnostics.Of(err))
		}
	}
	err := reserve("second", "other-proxy", "ssh/fd00::10:22/socket:192.0.2.9:3128")
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "controller.conflict" ||
		!strings.Contains(reported[0].Message, "holds socket 0.0.0.0:3128 on the SSH host [fd00::10]:22 for Proxy/remote-proxy") {
		t.Fatalf("a conflicting claim on one SSH host = %#v", reported)
	}
}

// Every claim another context holds that this context's claims conflict with
// is its own diagnostic. A continuation of the holder that completes publishes
// the same claims again, so only the holder's release, which a completed
// destroy makes, lets this context reserve.
func TestEveryConflictingClaimIsNamedAndAContinuationKeepsRefusing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	_, sources := fixture(t)
	publish(t, store, "second", sources)
	reserveFixture(t, store, record)
	claims := func(name string) []infrastructureservices.HostReservation {
		return []infrastructureservices.HostReservation{
			{Context: name, Kind: "substrate-host", Service: "lab-libvirt", Keys: []string{"bridge:virbr-lab", "prefix:198.51.100.0/24"}},
			{Context: name, Kind: "substrate-machine", Service: "rhel-01", Keys: []string{"socket:192.0.2.1:8000"}},
		}
	}
	reserve := func(name string) error {
		return store.MutateLifecycle(ctx, name, func(tx lifecycle.Transaction) error { return tx.Reserve(ctx, claims(name)) })
	}
	if err := reserve(record.Name); err != nil {
		t.Fatalf("the holder could not reserve: %#v", diagnostics.Of(err))
	}
	refusesThree := func(stage string) {
		t.Helper()
		reported := diagnostics.Of(reserve("second"))
		if len(reported) != 3 {
			t.Fatalf("%s: diagnostics = %#v, want one per conflicting claim", stage, reported)
		}
		for index, prefix := range []string{
			"context " + record.Name + " holds bridge virbr-lab for InfraProvider/lab-libvirt",
			"context " + record.Name + " holds managed network prefix 198.51.100.0/24 for InfraProvider/lab-libvirt",
			"context " + record.Name + " holds socket 192.0.2.1:8000 for Machine/rhel-01",
		} {
			if reported[index].Code != "controller.conflict" || !strings.HasPrefix(reported[index].Message, prefix) {
				t.Fatalf("%s: diagnostic %d = %#v, want %q", stage, index, reported[index], prefix)
			}
		}
	}
	refusesThree("while the holder holds")
	if err := reserve(record.Name); err != nil {
		t.Fatalf("the holder's continuation could not reserve again: %#v", diagnostics.Of(err))
	}
	refusesThree("after the holder's continuation")
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error { return tx.ReleaseReservations(ctx) }); err != nil {
		t.Fatal(err)
	}
	if err := reserve("second"); err != nil {
		t.Fatalf("a released claim still refused: %#v", diagnostics.Of(err))
	}
}

func TestReservationRequiresACompletedSetup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.Reserve(ctx, []infrastructureservices.HostReservation{{
			Context: record.Name, Kind: "artifact-server", Service: "lab-artifacts", Keys: []string{"unit:x"},
		}})
	})
	if err == nil {
		t.Fatal("a reservation was published without controller evidence")
	}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.ReleaseReservations(ctx)
	}); err != nil {
		t.Fatal("releasing nothing without controller evidence failed:", err)
	}
}

// Every publication checkpoint must be reachable, or the fault injection below
// proves nothing about interruption.
func TestLifecyclePublicationCheckpointsFireAndFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, checkpoint := range []string{"before-evidence", "before-reservation", "before-operation-rename", "after-operation-rename", "append-operation-log", "measure-operation-entry"} {
		t.Run(checkpoint, func(t *testing.T) {
			store, record := lifecycleFixture(t)
			reserveFixture(t, store, record)
			// A transaction measures its subtree once, at its first write, so
			// an earlier operation's record is what that measure reaches.
			if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
				return tx.Operations().WriteExclusive(ctx, "earlier.json", []byte("{}\n"))
			}); err != nil {
				t.Fatal(err)
			}
			fired := false
			store.fail = func(name string) error {
				if name != checkpoint {
					return nil
				}
				fired = true
				return errors.New("interrupted at " + name)
			}
			err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
				area := tx.Operations()
				if err := area.WriteExclusive(ctx, "index.json", []byte("{\"version\":1}\n")); err != nil {
					return err
				}
				if err := area.Replace(ctx, "index.json", []byte("next\n"), []byte("{\"version\":1}\n")); err != nil {
					return err
				}
				if err := area.Append(ctx, "log.jsonl", []byte("{}\n")); err != nil {
					return err
				}
				pending := mutationBytes(t, reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained})
				if err := tx.PublishEvidence(ctx, pending); err != nil {
					return err
				}
				return tx.Reserve(ctx, []infrastructureservices.HostReservation{{
					Context: record.Name, Kind: "artifact-server", Service: "lab-artifacts", Keys: []string{"unit:x"},
				}})
			})
			if !fired {
				t.Fatalf("checkpoint %s was never reached", checkpoint)
			}
			if err == nil {
				t.Fatalf("checkpoint %s did not fail the operation", checkpoint)
			}
		})
	}
}

// A publication interrupted at any of its checkpoints, whether refused there or
// cancelled, must leave nothing behind that a later mutation refuses: the state
// directory admits no staging entry, so one left there refuses every later
// mutation of the context, and a record name may appear only with its complete
// bytes.
func TestPublicationLeavesNoStageOnFailure(t *testing.T) {
	t.Parallel()
	evidence := func(operation reconciliation.MutationOperation) []byte {
		return mutationBytes(t, reconciliation.Evidence{Operation: operation, Ownership: reconciliation.OwnershipRetained})
	}
	// Larger than one write, so an interruption can fall between two of them.
	record := []byte(strings.Repeat("x", 40000) + "\n")
	previous := []byte("{\"version\":1}\n")
	for _, publication := range []struct {
		name string
		// target is the operation record the publication creates or replaces,
		// and accepted what it may hold after an interruption.
		target   string
		accepted [][]byte
		prepare  func(context.Context, lifecycle.Transaction) error
		publish  func(context.Context, lifecycle.Transaction) error
	}{
		{
			name: "evidence",
			publish: func(ctx context.Context, tx lifecycle.Transaction) error {
				return tx.PublishEvidence(ctx, evidence(reconciliation.MutationPending))
			},
		},
		{
			name: "exclusive-record", target: "index.json", accepted: [][]byte{nil, record},
			publish: func(ctx context.Context, tx lifecycle.Transaction) error {
				return tx.Operations().WriteExclusive(ctx, "index.json", record)
			},
		},
		{
			name: "absent-record", target: "index.json", accepted: [][]byte{nil, record},
			publish: func(ctx context.Context, tx lifecycle.Transaction) error {
				return tx.Operations().Replace(ctx, "index.json", record, nil)
			},
		},
		{
			name: "replaced-record", target: "index.json", accepted: [][]byte{previous, record},
			prepare: func(ctx context.Context, tx lifecycle.Transaction) error {
				return tx.Operations().WriteExclusive(ctx, "index.json", previous)
			},
			publish: func(ctx context.Context, tx lifecycle.Transaction) error {
				return tx.Operations().Replace(ctx, "index.json", record, previous)
			},
		},
	} {
		t.Run(publication.name, func(t *testing.T) {
			// interrupt stops the publication at its failAt-th checkpoint, or
			// lets it complete when failAt is zero, and reports every checkpoint
			// it reached. A cancelled interruption also cancels the context the
			// publication runs under, so its cleanup cannot rely on it.
			interrupt := func(store *Store, failAt int, cancelled bool) ([]string, error) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var reached []string
				armed := false
				store.fail = func(point string) error {
					if !armed {
						return nil
					}
					reached = append(reached, point)
					if len(reached) != failAt {
						return nil
					}
					if cancelled {
						cancel()
						return ctx.Err()
					}
					return errors.New("interrupted at " + point)
				}
				defer func() { store.fail = nil }()
				err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
					if publication.prepare != nil {
						if err := publication.prepare(ctx, tx); err != nil {
							return err
						}
					}
					armed = true
					defer func() { armed = false }()
					return publication.publish(ctx, tx)
				})
				return reached, err
			}
			store, _ := lifecycleFixture(t)
			checkpoints, err := interrupt(store, 0, false)
			if err != nil {
				t.Fatalf("the uninterrupted publication failed: %#v", diagnostics.Of(err))
			}
			if len(checkpoints) == 0 {
				t.Fatal("the publication reached no checkpoint")
			}
			for index, checkpoint := range checkpoints {
				for _, cancelled := range []bool{false, true} {
					mode := "refused"
					if cancelled {
						mode = "cancelled"
					}
					t.Run(checkpoint+"/"+mode, func(t *testing.T) {
						ctx := context.Background()
						store, record := lifecycleFixture(t)
						if _, err := interrupt(store, index+1, cancelled); err == nil {
							t.Fatalf("checkpoint %s did not stop the publication", checkpoint)
						}
						runtime := filepath.Join(store.options.Root, "contexts", record.Name, "state")
						if err := filepath.WalkDir(runtime, func(path string, entry os.DirEntry, err error) error {
							if err == nil && strings.HasPrefix(entry.Name(), "pending-") {
								t.Errorf("an interrupted publication left its stage: %s", path)
							}
							return err
						}); err != nil {
							t.Fatal(err)
						}
						if publication.target != "" {
							stored, err := os.ReadFile(filepath.Join(runtime, "operations", publication.target))
							if errors.Is(err, os.ErrNotExist) {
								stored, err = nil, nil
							}
							if err != nil || !slices.ContainsFunc(publication.accepted, func(want []byte) bool { return string(want) == string(stored) }) {
								t.Fatalf("an interrupted publication left %d partial record bytes (%v)", len(stored), err)
							}
						}
						if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
							next := nextMutationBytes(t, tx.Evidence(), reconciliation.Evidence{Operation: reconciliation.MutationApplied, Ownership: reconciliation.OwnershipRetained})
							if err := tx.PublishEvidence(ctx, next); err != nil {
								return err
							}
							return tx.Operations().WriteExclusive(ctx, "retry.json", previous)
						}); err != nil {
							t.Fatalf("the context refused a mutation after the interruption: %#v", diagnostics.Of(err))
						}
					})
				}
			}
		})
	}
}

// The evidence destination is proved right before its one rename, and a
// destination that no longer holds what the transaction observed refuses the
// publication and removes its complete stage.
func TestAnEvidenceDestinationChangedBeforeTheRenameLeavesNoStage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	runtime := filepath.Join(store.options.Root, "contexts", record.Name, "state")
	mutation := filepath.Join(runtime, "mutation.json")
	data := mutationBytes(t, reconciliation.Evidence{Operation: reconciliation.MutationPending, Ownership: reconciliation.OwnershipRetained})
	replaced := false
	store.fail = func(point string) error {
		if point != "before-evidence-rename" || replaced {
			return nil
		}
		replaced = true
		if err := os.Remove(mutation); err != nil {
			return err
		}
		return os.Mkdir(mutation, 0700)
	}
	defer func() { store.fail = nil }()
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.PublishEvidence(ctx, data)
	})
	if !replaced {
		t.Fatal("the evidence publication never reached its rename")
	}
	failures := diagnostics.Of(err)
	if len(failures) != 1 || failures[0].Code != "context.state" || failures[0].Message != "context mutation evidence changed before publication" {
		t.Fatalf("the changed destination was not refused: %#v", failures)
	}
	entries, err := os.ReadDir(runtime)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "pending-") {
			t.Errorf("a refused evidence publication left its stage: %s", entry.Name())
		}
	}
}

// Acquiring confidential material inside a lifecycle transaction must refuse
// rather than block: both take the same exclusive root lock, so a lifecycle
// operation binds its Secrets before it opens the transaction.
func TestSecretAcquisitionInsideALifecycleTransactionRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	selected := secretToken(record)
	entered := false
	err := store.MutateLifecycle(ctx, "example", func(lifecycle.Transaction) error {
		return store.MutateSecrets(ctx, selected, func(secretstore.Area) error {
			entered = true
			return nil
		})
	})
	if err == nil || entered {
		t.Fatalf("a nested secret mutation entered the store: entered=%t err=%v", entered, err)
	}
	if err := store.MutateSecrets(ctx, selected, func(secretstore.Area) error { return nil }); err != nil {
		t.Fatal("secret mutation failed outside the lifecycle transaction:", err)
	}
}

// A block runs inside the controller's approved bundle, so the lifecycle
// transaction must offer the same opener controller reads do. Without it every
// effect refuses before it starts.
func TestLifecycleTransactionOpensTheApprovedBundle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	digest := sealedBundleFixture(t, store, record)
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		if identity := tx.Identity(); identity.Name != record.Name || identity.Mode != "ready" {
			t.Fatalf("transaction identity = %+v, want %s in mode ready", identity, record.Name)
		}
		view := tx.Controller()
		if view.OpenBundle == nil {
			t.Fatal("the lifecycle transaction offers no tool area")
		}
		area, err := view.OpenBundle(ctx, digest)
		if err != nil || area == nil {
			t.Fatalf("the approved bundle did not open (%v)", err)
		}
		location, err := area.Location(ctx)
		if err != nil || !location.Sealed || location.Path == "" {
			t.Fatalf("bundle location = %+v (%v)", location, err)
		}
		missing, err := view.OpenBundle(ctx, strings.Repeat("c", 64))
		if err != nil || missing != nil {
			t.Fatalf("an unreserved bundle identity opened an area: %v (%v)", missing, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("lifecycle mutation failed: %#v", diagnostics.Of(err))
	}
}

// A bounded run registers no operation, so it reads the context instead of
// mutating it. It still executes inside the approved bundle and still retains
// what its adapter printed, and both capabilities expire with the callback.
func TestABoundedRunOpensTheApprovedBundleAndRetainsItsOutput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	digest := sealedBundleFixture(t, store, record)
	var opener func(context.Context, string) (prerequisites.BundleArea, error)
	var runs operationstore.Area
	if err := store.RunLifecycle(ctx, "example", func(view lifecycle.RunView) error {
		opener = view.Controller().OpenBundle
		runs = view.Runs()
		if opener == nil {
			t.Fatal("the bounded run offers no tool area")
		}
		if err := runs.EnsureDirectory(ctx, "run-"+strings.Repeat("a", 32)); err != nil {
			t.Fatalf("a bounded run could not open its own area: %v", err)
		}
		target := "run-" + strings.Repeat("a", 32) + "/run.output"
		if err := runs.Append(ctx, target, []byte("what the adapter printed\n")); err != nil {
			t.Fatalf("a bounded run could not retain its output: %v", err)
		}
		data, found, err := runs.Read(ctx, target, 4096)
		if err != nil || !found || string(data) != "what the adapter printed\n" {
			t.Fatalf("retained output = %q %t (%v)", data, found, err)
		}
		if location := runs.Location(); location != filepath.Join(store.options.Root+logsSuffix, logContexts, "example", runsSubtree) {
			t.Fatalf("a bounded run names %q rather than its own area", location)
		}
		area, err := opener(ctx, digest)
		if err != nil || area == nil {
			t.Fatalf("the approved bundle did not open (%v)", err)
		}
		location, err := area.Location(ctx)
		if err != nil || !location.Sealed || location.Path == "" {
			t.Fatalf("bundle location = %+v (%v)", location, err)
		}
		missing, err := opener(ctx, strings.Repeat("c", 64))
		if err != nil || missing != nil {
			t.Fatalf("an unreserved bundle identity opened an area: %v (%v)", missing, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("bounded run failed: %#v", diagnostics.Of(err))
	}
	if area, err := opener(ctx, digest); err == nil || area != nil {
		t.Fatalf("the tool area opened after the run closed: %v (%v)", area, err)
	}
	if err := runs.Append(ctx, "run-"+strings.Repeat("a", 32)+"/run.output", []byte("late\n")); err == nil {
		t.Fatal("an expired bounded run still retained output")
	}
}

// A run file whose bytes landed before its publication's read-back failed
// holds its directory, which then refuses removal, so the run area removes the
// file itself while it still holds what the run wrote, and nothing stays.
func TestARunFileWhosePublicationFailedIsRemoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	identity := "run-" + strings.Repeat("b", 32)
	target := identity + "/run.output"
	if err := store.RunLifecycle(ctx, "example", func(view lifecycle.RunView) error {
		runs := view.Runs()
		if err := runs.EnsureDirectory(ctx, identity); err != nil {
			t.Fatalf("the run directory could not be created: %v", err)
		}
		fired := false
		store.fail = func(point string) error {
			if point == string(checkpointAfterSecretImmutableRename) && !fired {
				fired = true
				return errors.New("the published run file could not be read back")
			}
			return nil
		}
		err := runs.WriteExclusive(ctx, target, nil)
		store.fail = nil
		if err == nil || !fired {
			t.Fatalf("the run file's publication = %v, fired %t", err, fired)
		}
		if _, found, err := runs.Read(ctx, target, 16); err != nil || !found {
			t.Fatalf("the run file did not land: %t (%v)", found, err)
		}
		if err := runs.RemoveDirectory(ctx, identity); err == nil {
			t.Fatal("the directory of a landed run file was removed")
		}
		if err := runs.RemoveRecord(ctx, target, nil); err != nil {
			t.Fatalf("the landed run file was not removed: %#v", diagnostics.Of(err))
		}
		if err := runs.RemoveDirectory(ctx, identity); err != nil {
			t.Fatalf("the emptied run directory was not removed: %#v", diagnostics.Of(err))
		}
		if entries, err := runs.Entries(ctx, ""); err != nil || len(entries) != 0 {
			t.Fatalf("the run area holds %+v (%v)", entries, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("bounded run failed: %#v", diagnostics.Of(err))
	}
}

// Inspection can locate retained clients but receives no writable or run area.
func TestALifecycleInspectionRunsNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	digest := sealedBundleFixture(t, store, record)
	var escaped prerequisites.BundleArea
	if err := store.ReadLifecycle(ctx, "example", func(view lifecycle.View) error {
		area, err := view.Controller().OpenBundle(ctx, digest)
		if err != nil || area == nil {
			t.Fatalf("retained client area unavailable: %v", err)
		}
		escaped = area
		if data, err := area.Read(ctx, "manifest.json", 128); err != nil || string(data) != "{}\n" {
			t.Fatalf("read-only metadata %q, error %v", data, err)
		}
		if err := area.Write(ctx, "manifest.json", []byte("changed"), false); err == nil {
			t.Fatal("inspection could write client metadata")
		}
		if err := area.EnsureDirectory(ctx, "new"); err == nil {
			t.Fatal("inspection could create a client directory")
		}
		if _, ok := view.(lifecycle.RunView); ok {
			t.Fatal("an inspection was offered a bounded run's own area")
		}
		return nil
	}); err != nil {
		t.Fatalf("lifecycle read failed: %#v", diagnostics.Of(err))
	}
	if _, err := escaped.Read(ctx, "manifest.json", 128); err == nil {
		t.Fatal("client inspection escaped its callback lifetime")
	}
}

// A destroyed context carries all three state entries: releasing a reservation
// writes an empty record rather than removing the file. Deleting it must not
// refuse the very layout the store admits.
func TestDestroyedContextIsDeletable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	sealedBundleFixture(t, store, record)
	claim := []infrastructureservices.HostReservation{{
		Context: record.Name, Kind: "proxy", Service: "lab-proxy",
		Keys: []string{"socket:192.0.2.1:3128", "unit:bootwright-proxy"},
	}}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		if err := tx.Reserve(ctx, claim); err != nil {
			return err
		}
		if err := tx.PublishEvidence(ctx, mutationBytes(t, reconciliation.PristineEvidence())); err != nil {
			return err
		}
		return tx.Operations().WriteExclusive(ctx, "index.json", []byte("{\"version\":1}\n"))
	}); err != nil {
		t.Fatalf("apply publication failed: %#v", diagnostics.Of(err))
	}
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.ReleaseReservations(ctx)
	}); err != nil {
		t.Fatalf("release failed: %#v", diagnostics.Of(err))
	}
	if err := store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
		// Production takes the lease through the disposition read first.
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		return tx.Delete(ctx, record)
	}); err != nil {
		t.Fatalf("deleting a destroyed context failed: %#v", diagnostics.Of(err))
	}
}

// The runs area is a fourth entry under a context's state, and every guard
// that enumerates that layout has to admit it: otherwise one bounded run
// leaves a context that can never be deleted and refuses every later secret
// mutation.
func TestAContextThatRanABoundedRunStaysUsableAndDeletable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	// All four entries at once: a context that ran an operation and a bounded
	// run is the layout every guard has to walk.
	if err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		return tx.Operations().WriteExclusive(ctx, "index.json", []byte("{\"version\":1}\n"))
	}); err != nil {
		t.Fatalf("operation publication failed: %#v", diagnostics.Of(err))
	}
	if err := store.RunLifecycle(ctx, "example", func(view lifecycle.RunView) error {
		identity := "run-" + strings.Repeat("a", 32)
		if err := view.Runs().EnsureDirectory(ctx, identity); err != nil {
			return err
		}
		return view.Runs().Append(ctx, identity+"/run.output", []byte("what the adapter printed\n"))
	}); err != nil {
		t.Fatalf("bounded run failed: %#v", diagnostics.Of(err))
	}
	selected := secretToken(record)
	if err := store.MutateSecrets(ctx, selected, func(secretstore.Area) error { return nil }); err != nil {
		t.Fatalf("a retained run refused a later secret mutation: %#v", diagnostics.Of(err))
	}
	if err := store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
		if _, err := tx.MutationState(ctx, record.Name); err != nil {
			return err
		}
		return tx.Delete(ctx, record)
	}); err != nil {
		t.Fatalf("deleting a context that ran one bounded run failed: %#v", diagnostics.Of(err))
	}
}

// A structured result names a log relative to the root its area lies under,
// so each area names its own place under that root, and joined to the root it
// is the directory the area writes into: the records under the state root,
// the operation logs and runs under the log root.
func TestEachAreaIsNamedRelativeToItsRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	root, err := store.rootPath()
	if err != nil {
		t.Fatal(err)
	}
	logs, err := store.logsPath()
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]operationstore.Area{}
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		named["records"], named["logs"] = tx.Operations(), tx.Logs()
		if err := tx.Operations().WriteExclusive(ctx, "op-one/operation.json", []byte("{}\n")); err != nil {
			return err
		}
		return tx.Logs().Append(ctx, "op-one/operation.jsonl", []byte("{}\n"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RunLifecycle(ctx, record.Name, func(view lifecycle.RunView) error {
		named["runs"] = view.Runs()
		return view.Runs().Append(ctx, "run-one.output", []byte("printed\n"))
	}); err != nil {
		t.Fatal(err)
	}
	for _, area := range []struct{ name, root, reference, written string }{
		{"records", root, "contexts/" + record.Name + "/state/operations", "op-one/operation.json"},
		{"logs", logs, "contexts/" + record.Name + "/operations", "op-one/operation.jsonl"},
		{"runs", logs, "contexts/" + record.Name + "/runs", "run-one.output"},
	} {
		held := named[area.name]
		if held.Reference() != area.reference {
			t.Fatalf("the %s area is named %q, not %q", area.name, held.Reference(), area.reference)
		}
		if held.Location() != filepath.Join(area.root, held.Reference()) {
			t.Fatalf("the %s area is named %q under %s but writes into %s", area.name, held.Reference(), area.root, held.Location())
		}
		if _, err := os.Stat(filepath.Join(area.root, held.Reference(), area.written)); err != nil {
			t.Fatalf("the %s area's reference does not hold what it wrote: %v", area.name, err)
		}
	}
}

// The location a result prints has to be the directory the area actually
// writes into, or an operator follows a path that never fills.
func TestOperationAreaLocationIsWhereItWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	var location string
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		area := tx.Operations()
		location = area.Location()
		return area.Append(ctx, "op-one/logs/operation.jsonl", []byte("{}\n"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if location == "" || !filepath.IsAbs(location) {
		t.Fatalf("location = %q, want an absolute path", location)
	}
	written := filepath.Join(location, "op-one", "logs", "operation.jsonl")
	if data, err := os.ReadFile(written); err != nil || string(data) != "{}\n" {
		t.Fatalf("the reported location does not hold what the area wrote: %q (%v)", written, err)
	}
}

func TestARecreatedDirectoryOnTheSameInodeIsAnotherIncarnation(t *testing.T) {
	t.Parallel()
	first := formatDirectoryIdentity(64768, 1234, directoryBirth{born: true, seconds: 1761490000, nanos: 5}.identity())
	if first != "64768:1234:b1761490000.000000005" {
		t.Fatalf("incarnation = %q", first)
	}
	for name, birth := range map[string]directoryBirth{
		"a later birth time":        {born: true, seconds: 1761490000, nanos: 6},
		"an inode generation alone": {generation: 1761490000},
		"another inode generation":  {generation: 7},
	} {
		if got := formatDirectoryIdentity(64768, 1234, birth.identity()); got == first || got == formatDirectoryIdentity(64768, 1234, directoryBirth{generation: 8}.identity()) {
			t.Fatalf("%s: incarnation %q is not told apart", name, got)
		}
	}
	held, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	birth, err := birthOf(int(held.Fd()))
	if err != nil {
		t.Fatalf("a held directory reports birth %+v (%v)", birth, err)
	}
}

func TestADamagedOperationIndexStillLetsTheAcknowledgedDeletionRemoveTheContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for form, damage := range map[string]func(*testing.T, string){
		"oversized": func(t *testing.T, path string) {
			if err := os.WriteFile(path, make([]byte, operationstore.MaxIndexBytes+1), 0600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		store, record := lifecycleFixture(t)
		if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
			return tx.Operations().WriteExclusive(ctx, "index.json", []byte(`{"version":1}`+"\n"))
		}); err != nil {
			t.Fatal(err)
		}
		directory := filepath.Join(store.options.Root, "contexts", record.Name)
		var index string
		if err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && entry.Name() == "index.json" && filepath.Base(filepath.Dir(path)) == "operations" {
				index = path
			}
			return err
		}); err != nil || index == "" {
			t.Fatalf("%s: the written index was not found (%v)", form, err)
		}
		damage(t, index)
		var state error
		if err := store.TransactDeletion(ctx, record.Name, func(tx contexts.Transaction) error {
			_, state = tx.MutationState(ctx, record.Name)
			if !errors.Is(state, contexts.ErrUnreadableEvidence) {
				return state
			}
			return tx.Delete(ctx, record)
		}); err != nil {
			t.Fatalf("%s: the acknowledged deletion refused: %#v", form, diagnostics.Of(err))
		}
		if !errors.Is(state, contexts.ErrUnreadableEvidence) {
			t.Fatalf("%s: the damaged index state = %v, want unreadable evidence", form, state)
		}
		if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: the deleted context remains (%v)", form, err)
		}
	}
}
