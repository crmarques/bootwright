package ceph

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// uncoveredRetirement is a physical cluster applied before WP1.4: its first host's selected disks have no declared erase, only its
// root does; that host's FSID cleanup proof stands in for the cleanup its waived host step runs.
func uncoveredRetirement(t *testing.T) (PhysicalRetirementCapability, lifecycle.Execution, Request, Host) {
	t.Helper()
	capability, e, cluster, _ := physicalRetirementFixture(t)
	policy, err := DecodePhysicalRetirementRequest(e.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	waived := cluster.Hosts[0]
	at := slices.IndexFunc(policy.Hosts, func(host PhysicalRetirementHost) bool { return host.Machine == waived.Machine })
	policy.Hosts[at].EraseTargets = []PhysicalEraseTarget{{Serial: "ROOT-" + waived.Machine, SizeBytes: 1 << 30}}
	data, _ := policy.Canonical()
	e.Block = retirementBlock(t, e.Block.ID, e.Block.Kind, e.Block.Object, e.Block.Implementation, data)
	var kept []lifecycle.RemovalEvidence
	for _, pair := range e.RemovalProved {
		if pair.Applied.Object == waived.Machine && pair.Applied.Implementation == "fixture-erase" {
			continue
		}
		if request, err := DecodeHostRequest(pair.Applied.Block.Request); err == nil && pair.Applied.Implementation == HostImplementation {
			if target, _ := request.target(); target.Machine == waived.Machine {
				proof, _ := json.Marshal(HostEvidence{Version: HostEvidenceVersion, Request: pair.Applied.Block.RequestDigest, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, cluster.Cluster),
					Host: request.Host, Image: PinnedRepository + "@" + resolvedDigest, Removed: true, NativeRemoved: true, Devices: []HostDevice{}})
				pair.Removed = retirementRecord(pair.Applied.Block, reconciliation.Destroy, proof)
			}
		}
		kept = append(kept, pair)
	}
	e.RemovalProved = kept
	return capability, e, cluster, waived
}

// OD37: only a host with a selected disk no declared erase covers offers the waiver, which names each of its disks that keeps Ceph
// data; the service answer refuses that host without it, naming the waiver, and accepts it under the frozen waiver, recording the
// host by its FSID cleanup, never as erased.
func TestAWaivedCephDiskPassesThePhysicalRetirementOnlyUnderItsWaiver(t *testing.T) {
	capability, e, cluster, waived := uncoveredRetirement(t)
	loci := capability.Loci(e.Block)
	if len(loci) != 1 || loci[0].Machine != waived.Machine || !slices.Equal(loci[0].Methods, []string{lifecycle.EraseRetain}) || loci[0].GuardsOthers {
		t.Fatalf("the retirement offers %+v, want retain on %s alone", loci, waived.Machine)
	}
	relaxed, err := capability.Relax(context.Background(), e.Block, lifecycle.EraseRetain, waived.Machine)
	if err != nil || len(waived.Devices) == 0 {
		t.Fatal(err)
	}
	for _, device := range waived.Devices {
		if !slices.Contains(relaxed.Impacts, lifecycle.KeepsCephDataImpact+" "+waived.Machine+" "+device.Path) {
			t.Fatalf("the waiver's impacts %v do not name %s", relaxed.Impacts, device.Path)
		}
	}
	if _, err := capability.Relax(context.Background(), e.Block, lifecycle.EraseRetain, cluster.Hosts[1].Machine); err == nil {
		t.Fatal("a host whose disks the erase covers offered the waiver")
	}
	_, err = capability.Destroy(context.Background(), e)
	token := "--authorize erase=" + waived.Machine + ":retain"
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != cephRetirementRefused.Code || !strings.Contains(reported[0].Remediation, token) {
		t.Fatalf("an unwaived uncovered disk = %+v, want %s naming %s", reported, cephRetirementRefused.Code, token)
	}
	e.Relaxations = map[string][]string{waived.Machine: {lifecycle.EraseRetain}}
	if _, err := capability.Destroy(context.Background(), e); firstCode(err) != cephRetirementRefused.Code {
		t.Fatalf("a plan-wide waiver this step never froze passed the uncovered disk: %+v", diagnostics.Of(err))
	}
	freezeRelaxed(&e, waived.Machine, lifecycle.EraseRetain)
	result, err := capability.Destroy(context.Background(), e)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var proof PhysicalRetirementEvidence
	if err := json.Unmarshal(result.Evidence, &proof); err != nil || !proof.Retired || len(proof.Receipts) != len(cluster.Hosts) {
		t.Fatalf("retirement %s (%v)", result.Evidence, err)
	}
	for _, receipt := range proof.Receipts {
		if receipt.Machine == waived.Machine && (!hex64(receipt.Cleanup) || receipt.Digest != "") {
			t.Fatalf("the waived host retired as %+v", receipt)
		}
	}
}

// The cluster step reads the service answer before any effect: an uncovered disk refuses ceph.retirement-refused, whose remedy
// names the waiver and its dry run for a host that answers and the context deletion for one that cannot; the frozen waiver passes.
func TestTheRetirementRefusedStopNamesTheWaiver(t *testing.T) {
	capability, e, cluster, waived := uncoveredRetirement(t)
	prepared, err := capability.Apply(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	e.ApplyProved = append(e.ApplyProved, retirementRecord(e.Block, reconciliation.Apply, prepared.Evidence))
	canonical, _ := cluster.Canonical()
	probe := lifecycle.Probe{Block: retirementBlock(t, ClusterBlockID(cluster.Cluster), string(api.CephCluster), cluster.Cluster, Implementation, canonical),
		RetiredWithHosts: true, ApplyOperation: e.ApplyOperation, ApplyProved: e.ApplyProved}
	q, err := New(api.CephCluster, nil).Quiescent(context.Background(), probe)
	if err != nil || !q.Refused || q.Refusal.Code != cephRetirementRefused.Code || q.Refusal.Recovery != diagnostics.RecoveryAuthorize ||
		!strings.Contains(q.Remedy, "--dry-run with --authorize erase="+waived.Machine+":retain") || !strings.Contains(q.Remedy, "context delete") || !strings.Contains(q.Reason, waived.Machine) {
		t.Fatalf("an uncovered disk's quiescence = %+v (%v)", q, err)
	}
	probe.Relaxations = map[string][]string{waived.Machine: {lifecycle.EraseRetain}}
	if q, err := New(api.CephCluster, nil).Quiescent(context.Background(), probe); err != nil || q.State != lifecycle.Quiescent {
		t.Fatalf("the waived cluster's quiescence = %+v (%v)", q, err)
	}
}

type unreachableRunner struct{ calls int }

func (r *unreachableRunner) Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.calls++
	return lifecycle.RunResult{}, managersUnreachable()
}

// The waiver skips no host contact: a waived host that does not answer refuses its FSID cleanup with transport and records no
// receipt, so the physical retirement still lacks that host's cleanup proof.
func TestTheCephDiskWaiverNeedsAReachableHost(t *testing.T) {
	e, r, _, capability := waivedHostExecution(t)
	runner := &unreachableRunner{}
	capability.runner = runner
	host, _ := r.target()
	e.Relaxations = map[string][]string{host.Machine: {lifecycle.EraseRetain}}
	e.PowerMachine = func(context.Context, string, bool) error { return nil }
	e.PrepareRemoval = func(_ context.Context, data json.RawMessage) error {
		e.RemovalPreparations = append(e.RemovalPreparations, data)
		return nil
	}
	result, err := capability.Destroy(context.Background(), e)
	if err == nil || result.Outcome != reconciliation.OutcomeUnknown || runner.calls != 1 || len(e.RemovalPreparations) != 0 {
		t.Fatalf("an unreachable waived host = %+v (%v), %d calls, %d receipts", result, err, runner.calls, len(e.RemovalPreparations))
	}
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != diagnostics.Of(managersUnreachable())[0].Code {
		t.Fatalf("the refusal %+v is not the host's transport refusal", reported)
	}
}

// A waiver names one host: another host's waiver, frozen on the step and held
// plan-wide, never covers this host's uncovered disk, in the cluster's
// quiescence or the retirement's own removal.
func TestOneHostsWaiverNeverCoversAnotherHostsDisks(t *testing.T) {
	capability, e, cluster, waived := uncoveredRetirement(t)
	prepared, err := capability.Apply(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	other := cluster.Hosts[1].Machine
	if other == waived.Machine {
		t.Fatal("the fixture has one host")
	}
	relaxations := map[string][]string{other: {lifecycle.EraseRetain}}
	canonical, _ := cluster.Canonical()
	probe := lifecycle.Probe{Block: retirementBlock(t, ClusterBlockID(cluster.Cluster), string(api.CephCluster), cluster.Cluster, Implementation, canonical),
		RetiredWithHosts: true, ApplyOperation: e.ApplyOperation, ApplyProved: append(slices.Clone(e.ApplyProved), retirementRecord(e.Block, reconciliation.Apply, prepared.Evidence)), Relaxations: relaxations}
	if q, err := New(api.CephCluster, nil).Quiescent(context.Background(), probe); err != nil || !q.Refused || q.Refusal.Code != cephRetirementRefused.Code || !strings.Contains(q.Reason, waived.Machine) {
		t.Fatalf("the cluster's quiescence under another host's waiver = %+v (%v)", q, err)
	}
	e.Relaxations = relaxations
	freezeRelaxed(&e, other, lifecycle.EraseRetain)
	if _, err := capability.Destroy(context.Background(), e); firstCode(err) != cephRetirementRefused.Code || !strings.Contains(diagnostics.Of(err)[0].Message, waived.Machine) {
		t.Fatalf("the retirement under another host's waiver = %+v", diagnostics.Of(err))
	}
}

func firstCode(err error) string {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return reported[0].Code
	}
	return ""
}
