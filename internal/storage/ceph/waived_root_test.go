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

// waivedHostExecution is the host step of a physical host whose root the request erases, with the cluster and policy apply records
// its removal reads; the destroy's relaxations decide whether the root erase is waived.
func waivedHostExecution(t *testing.T) (lifecycle.Execution, HostRequest, *recordingRunner, HostCapability) {
	t.Helper()
	e, r, proofs := hostExecution(t, "node-1")
	for i := range r.Cluster.Hosts {
		if r.Cluster.Hosts[i].Name == r.Host {
			r.Cluster.Hosts[i].Physical, r.Cluster.Hosts[i].RetainRoot, r.Cluster.Hosts[i].Devices = true, false, []Device{}
		}
	}
	raw, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block = retirementBlock(t, e.Block.ID, e.Block.Kind, e.Block.Object, e.Block.Implementation, raw)
	host, _ := r.target()
	claim := retirementBlock(t, "claim-"+host.Machine, string(api.Machine), host.Machine, "machine-baremetal-v1", []byte(`{}`))
	e.ApplyProved = append(e.ApplyProved, retirementRecord(claim, reconciliation.Apply, []byte(`{}`)))
	policy := PhysicalRetirementRequest{Version: PhysicalRetirementImplementation, Cluster: r.Cluster.Cluster, Hosts: []PhysicalRetirementHost{{Name: host.Name, Machine: host.Machine,
		Devices: []Device{}, EraseTargets: []PhysicalEraseTarget{{Serial: "ROOT-" + host.Machine, SizeBytes: 1 << 30}}}}}
	policyRaw, _ := policy.Canonical()
	block := retirementBlock(t, PhysicalRetirementBlockID(policy.Cluster), string(api.CephCluster), policy.Cluster, PhysicalRetirementImplementation, policyRaw)
	policyProof, _ := json.Marshal(PhysicalRetirementEvidence{Version: PhysicalRetirementImplementation, Cluster: policy.Cluster, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Request: block.RequestDigest, Prepared: true, Receipts: []PhysicalRetirementReceipt{}})
	e.ApplyProved = append(e.ApplyProved, retirementRecord(block, reconciliation.Apply, policyProof))
	proof := HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Image: PinnedRepository + "@" + resolvedDigest, Removed: true, NativeRemoved: true, Devices: []HostDevice{}}
	evidence, _ := json.Marshal(proof)
	runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
	core := Request{Version: Version, Action: "cluster", Cluster: policy.Cluster, Hosts: r.Cluster.Hosts, Delegated: []DelegatedService{{Name: "crash", Hosts: []string{r.Host}}}}
	coreRaw, _ := core.Canonical()
	coreBlock := retirementBlock(t, ClusterBlockID(core.Cluster), string(api.CephCluster), core.Cluster, Implementation, coreRaw)
	e.OriginalRemovalDependents = []lifecycle.BlockEvidence{retirementRecord(coreBlock, reconciliation.Apply, []byte(`{}`))}
	e.Attempt = 1
	return e, r, runner, NewHost(runner).WithProofs(retainedHostProofs{proofs})
}

// B2066: a host whose root the request erases releases without contacting it, but with its root erase waived the destroy keeps
// that root, so its own step removes the owned FSID from it as from a root the API keeps: Go selects the retained-root cleanup beside
// the canonical request, powers the host on for it, keeps the native-absence receipt, powers it off, and observes it settled.
func TestAWaiverOnARootErasedCephHostCleansTheKeptRoot(t *testing.T) {
	e, r, runner, capability := waivedHostExecution(t)
	host, _ := r.target()
	power := []bool{}
	e.PowerMachine = func(_ context.Context, machine string, on bool) error {
		if machine != host.Machine {
			t.Fatalf("the cleanup powered Machine/%s", machine)
		}
		power = append(power, on)
		return nil
	}
	e.PrepareRemoval = func(_ context.Context, data json.RawMessage) error {
		e.RemovalPreparations = append(e.RemovalPreparations, data)
		return nil
	}
	stopped := false
	e.MachineStopped = func(context.Context, string) (bool, error) { return stopped, nil }
	if result, err := capability.Destroy(context.Background(), e); err != nil || result.Outcome != reconciliation.OutcomeUnchanged || runner.calls != 0 || len(power) != 0 {
		t.Fatalf("an unwaived root-erased host released as %+v (%v), %d native calls, power %v", result, err, runner.calls, power)
	}
	e.Relaxations = map[string][]string{host.Machine: {lifecycle.EraseRetain}}
	if q, err := capability.Quiescent(context.Background(), lifecycle.Probe{Block: e.Block, Relaxations: e.Relaxations}); err != nil || !q.Refused || q.Refusal.Code != cephHostsSurvive.Code {
		t.Fatalf("a waived host whose cluster does not retire with it is quiescent: %+v (%v)", q, err)
	}
	if q, err := capability.Quiescent(context.Background(), lifecycle.Probe{Block: e.Block, Relaxations: e.Relaxations, RetiredWithHosts: true}); err != nil || q.State != lifecycle.Quiescent || !strings.Contains(q.Reason, "FSID-scoped native cleanup of the kept root") {
		t.Fatalf("the waived host's cleanup is not authorized: %+v (%v)", q, err)
	}
	observed, err := capability.ObserveRemoval(context.Background(), e)
	if err != nil || observed.Effect != reconciliation.EffectPartial || runner.calls != 1 || runner.request.Operation != "observe" ||
		runner.request.MaterialValues["removal"] != "true" || runner.request.MaterialValues["waivedRoot"] != "true" {
		t.Fatalf("the running waived host was observed as %+v (%v) through %+v", observed, err, runner.request.MaterialValues)
	}
	result, err := capability.Destroy(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || runner.calls != 2 || runner.request.Operation != "destroy" ||
		runner.request.MaterialValues["waivedRoot"] != "true" || !slices.Equal(power, []bool{true, false}) || len(e.RemovalPreparations) != 1 {
		t.Fatalf("the waived root's cleanup = %+v %+v, values %v, power %v", result, diagnostics.Of(err), runner.request.MaterialValues, power)
	}
	var sent HostRequest
	if err := json.Unmarshal(runner.request.Canonical, &sent); err != nil {
		t.Fatal(err)
	}
	if target, _ := sent.target(); target.RetainRoot || len(sent.Cluster.Delegated) != 1 {
		t.Fatalf("the canonical request carried the waiver or lost the daemon placement: %+v", target)
	}
	stopped = true
	if observed, err := capability.ObserveRemoval(context.Background(), e); err != nil || observed.Effect != reconciliation.EffectCompleted || runner.calls != 2 {
		t.Fatalf("the receipt and the stopped host did not settle the cleanup: %+v (%v)", observed, err)
	}
	e.Relaxations = map[string][]string{host.Machine: {lifecycle.EraseMetadataClear}}
	if result, err := capability.Destroy(context.Background(), e); err != nil || result.Outcome != reconciliation.OutcomeUnchanged || runner.calls != 2 {
		t.Fatalf("a root that metadataClear still clears was cleaned: %+v (%v)", result, err)
	}
}

// The physical retirement records a waived host by its FSID cleanup, never by an erase receipt it has none of, and its root erase
// waiver makes the cluster stop every manager first, as a kept root does.
func TestAWaivedRootRetiresWithItsHostCleanupReceipt(t *testing.T) {
	capability, e, cluster, _ := physicalRetirementFixture(t)
	waived := cluster.Hosts[0]
	var kept []lifecycle.RemovalEvidence
	for _, pair := range e.RemovalProved {
		if pair.Applied.Object == waived.Machine && pair.Applied.Implementation == "fixture-erase" {
			continue
		}
		if pair.Applied.Implementation == HostImplementation {
			request, err := DecodeHostRequest(pair.Applied.Block.Request)
			if err != nil {
				t.Fatal(err)
			}
			if target, _ := request.target(); target.Machine == waived.Machine {
				proof, _ := json.Marshal(HostEvidence{Version: HostEvidenceVersion, Request: pair.Applied.Block.RequestDigest, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, cluster.Cluster),
					Host: request.Host, Image: PinnedRepository + "@" + resolvedDigest, Removed: true, NativeRemoved: true, Devices: []HostDevice{}})
				pair.Removed = retirementRecord(pair.Applied.Block, reconciliation.Destroy, proof)
			}
		}
		kept = append(kept, pair)
	}
	e.RemovalProved = kept
	if _, err := capability.Destroy(context.Background(), e); err == nil {
		t.Fatal("a host without its erase receipt retired with its root erase unwaived")
	}
	e.Relaxations = map[string][]string{waived.Machine: {lifecycle.EraseRetain}}
	result, err := capability.Destroy(context.Background(), e)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var proof PhysicalRetirementEvidence
	if err := json.Unmarshal(result.Evidence, &proof); err != nil || !proof.Retired || len(proof.Receipts) != len(cluster.Hosts) {
		t.Fatalf("retirement %s (%v)", result.Evidence, err)
	}
	for _, receipt := range proof.Receipts {
		if receipt.Machine == waived.Machine && (!hex64(receipt.Cleanup) || receipt.Digest != "" || receipt.Block != "") ||
			receipt.Machine != waived.Machine && (receipt.Cleanup != "" || !hex64(receipt.Digest)) {
			t.Fatalf("the receipt %+v does not match its host's disposition", receipt)
		}
	}
	if retiresManagersOf(cluster, false, nil) || !retiresManagersOf(cluster, false, e.Relaxations) {
		t.Fatal("only the waived root makes the cluster stop its managers")
	}
}
