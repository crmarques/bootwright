package ceph

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type detailRefusal interface{ WithDetail(string) error }

// leaseRunner answers as the lifecycle runner does when a Ceph worker
// publishes a lease refusal: the named refusal rendered with its detail.
type leaseRunner struct {
	reason string
	calls  int
}

func (r *leaseRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.calls++
	named, ok := request.Refusals[r.reason].(detailRefusal)
	if !ok {
		return lifecycle.RunResult{}, failure("lifecycle.unknown", "the block names no "+r.reason+" refusal", "")
	}
	return lifecycle.RunResult{}, named.WithDetail("native-refusal:" + r.reason + "@node-2")
}

type leaseObserver func(runner Runner) (lifecycle.Observation, reconciliation.Block, error)

func leaseObservers(t *testing.T) map[string]leaseObserver {
	t.Helper()
	ctx := context.Background()
	core := coreRequest()
	coreExecution := withMaterial(executionFor(t, core), core)
	coreExecution.Attempt, coreExecution.Resolution = 1, 1
	owned := coreRequest()
	owned.Owner, owned.FSID = "apply-original", FSIDFor("apply-original", owned.Cluster)
	kept := keptExecution(t, owned)
	host, _, proofs := hostExecution(t, "node-2")
	keptHost := host
	keptHost.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-2"}}
	_, consumer := consumerFixture(t)
	_, smb := smbShareRun(t)
	_, signOn := signOnRun(t, "apply-original")
	_, replication := replicationExecution(t)
	_, scopes, err := NewReplication(nil).prepare(ctx, replication)
	if err != nil {
		t.Fatal(err)
	}
	replication.Material = map[string]secrets.Material{}
	for _, scope := range scopes {
		for _, peer := range scope.Hosts {
			replication.Material[peer.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("fleet-private")})
			replication.Material[peer.HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey()})
		}
	}
	return map[string]leaseObserver{
		"core cluster observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := New(api.CephCluster, runner).Observe(ctx, coreExecution)
			return observation, coreExecution.Block, err
		},
		"core kept teardown": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).ObserveRemoval(ctx, kept)
			return observation, kept.Block, err
		},
		"host observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := NewHost(runner).WithProofs(proofs).Observe(ctx, host)
			return observation, host.Block, err
		},
		"kept host release": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := NewHost(runner).WithProofs(proofs).ObserveRemoval(ctx, keptHost)
			return observation, keptHost.Block, err
		},
		"export observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := NewConsumer(runner).WithProofs(hostProofs{}).Observe(ctx, consumer)
			return observation, consumer.Block, err
		},
		"SMB observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := NewSMB(runner).Observe(ctx, smb)
			return observation, smb.Block, err
		},
		"replication observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := NewReplication(runner).WithProofs(provedHostKeys{}).Observe(ctx, replication)
			return observation, replication.Block, err
		},
		"sign-on observation": func(runner Runner) (lifecycle.Observation, reconciliation.Block, error) {
			observation, err := newTestSignOn(runner).Observe(ctx, signOn)
			return observation, signOn.Block, err
		},
	}
}

// A worker that finds its block's lease held on a host is a run still in
// flight there: every Ceph observation reads it as an unknown effect with the
// in-flight cause naming that host, never as a failed read or a residue.
func TestAHeldLeaseObservationIsUnknownInFlight(t *testing.T) {
	for name, observe := range leaseObservers(t) {
		t.Run(name, func(t *testing.T) {
			runner := &leaseRunner{reason: "remote-run-active"}
			observation, block, err := observe(runner)
			want := "a remote Ceph worker of " + block.Kind + "/" + block.Object
			if err != nil || runner.calls == 0 || observation.Effect != reconciliation.EffectUnknown || len(observation.Evidence) != 0 || len(observation.Produced) != 0 ||
				observation.Unknown == nil || observation.Unknown.Kind != lifecycle.UnknownInFlight || observation.Unknown.Subject != want || observation.Unknown.Host != "node-2" {
				t.Fatalf("a held lease read %+v %+v (%+v) after %d runs", observation, observation.Unknown, diagnostics.Of(err), runner.calls)
			}
			unsafe := &leaseRunner{reason: "lease-unsafe"}
			observation, _, err = observe(unsafe)
			if d := diagnostics.Of(err); len(d) != 1 || d[0].Code != cephBoundaryUnproved.Code || !strings.Contains(d[0].Message, "the Ceph host node-2") || observation.Unknown != nil {
				t.Fatalf("an unsafe lease path read %+v (%+v)", observation, d)
			}
		})
	}
}

// If a held lease refuses a host phase, other phases may already have
// changed state. The attempt stays unknown and names the active host.
func TestAHeldLeaseApplyRefusesRemoteRunActiveAsUnknown(t *testing.T) {
	e, _, proofs := hostExecution(t, "node-2")
	runner := &leaseRunner{reason: "remote-run-active"}
	result, err := NewHost(runner).WithProofs(proofs).Apply(context.Background(), e)
	d := diagnostics.Of(err)
	if runner.calls != 1 || result.Outcome == reconciliation.OutcomeChanged || lifecycle.AttemptOutcome(err) != reconciliation.OutcomeUnknown || len(d) != 1 ||
		d[0].Code != lifecycle.RemoteRunActive.Code || d[0].Certainty != diagnostics.CertaintyUnproved ||
		!strings.Contains(d[0].Message, "the Ceph host node-2") || !strings.Contains(d[0].Remediation, "the Ceph host node-2") {
		t.Fatalf("a held lease ended the apply %+v (%+v)", result, d)
	}
	for name, refusals := range map[string]map[string]error{"core": adapterRefusals(), "host": hostRefusals(), "export": consumerRefusals(), "SMB": smbRefusals(), "replication": replicationRefusals()} {
		for reason, stop := range map[string]string{"remote-run-active": lifecycle.RemoteRunActive.Code, "lease-unsafe": cephBoundaryUnproved.Code} {
			named, ok := refusals[reason].(detailRefusal)
			if !ok {
				t.Fatalf("the %s block names no %s refusal", name, reason)
			}
			if d := diagnostics.Of(named.WithDetail("unexpected detail")); len(d) != 1 || d[0].Code != stop || d[0].Certainty != diagnostics.CertaintyUnproved || !strings.Contains(d[0].Message, "on a Ceph host") {
				t.Fatalf("the %s block's %s refusal with an unreadable detail reached the operator as %+v", name, reason, d)
			}
		}
	}
}

// The host block's removal, and a kept cluster's teardown on each of its
// hosts, take back the remote run leases a worker of this context left there.
func TestTheHostRemovalDeclaresTheLeaseFootprint(t *testing.T) {
	e, r, _ := hostExecution(t, "node-2")
	removal, err := NewHost(nil).KeptHostsRemoval(context.Background(), e.Block)
	host, _ := r.target()
	want := leaseFootprint(r.Cluster.Cluster, hostLocation(host))
	if err != nil || !declares(removal.Effects, want) || want.Disposition.Kind != reconciliation.DispositionRemoved ||
		!strings.Contains(want.Object, "/run/bootwright/lease") {
		t.Fatalf("the host removal declares %+v (%v), want %+v", removal.Effects, err, want)
	}
	kept, err := NewHost(nil).KeptHostsRemoval(context.Background(), e.Block)
	if err != nil || !declares(kept.Effects, want) {
		t.Fatalf("the kept host release declares %+v (%v)", kept.Effects, err)
	}
	core := coreRequest()
	_, effects := keptClusterTeardown(core)
	for _, node := range core.Hosts {
		if !declares(effects, leaseFootprint(core.Cluster, hostLocation(node))) {
			t.Fatalf("the kept teardown declares %+v, want the leases on %s", effects, node.Name)
		}
	}
}

func declares(effects []reconciliation.LocatedEffect, want reconciliation.LocatedEffect) bool {
	return slices.ContainsFunc(effects, func(effect reconciliation.LocatedEffect) bool { return reflect.DeepEqual(effect, want) })
}
