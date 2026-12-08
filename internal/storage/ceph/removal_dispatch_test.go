package ceph

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type dispatchRow struct {
	capability lifecycle.Capability
	execution  lifecycle.Execution
}

type dispatchAnswer struct {
	destroy, destroyStop, observed, observeStop, state, reason, refusal, probeStop string
	refused, repeats                                                               bool
}

func stopOf(err error) string {
	if d := diagnostics.Of(err); len(d) != 0 {
		return d[0].Code
	}
	if err != nil {
		return "error"
	}
	return ""
}

func keptDispatch(e lifecycle.Execution) lifecycle.Execution {
	e.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-1"}}
	e.Block.RequestDigest = strings.Repeat("d", 64)
	e.Operation, e.RetiredWithHosts = "destroy-later", false
	return e
}

func physicalProved(t *testing.T) ([]lifecycle.BlockEvidence, lifecycle.Execution, PhysicalRetirementCapability) {
	t.Helper()
	capability, execution, cluster, _ := physicalRetirementFixture(t)
	prepared, err := capability.Apply(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.ApplyProved = append(execution.ApplyProved, retirementRecord(execution.Block, reconciliation.Apply, prepared.Evidence))
	canonical, _ := cluster.Canonical()
	core := retirementBlock(t, ClusterBlockID(cluster.Cluster), string(api.CephCluster), cluster.Cluster, Implementation, canonical)
	policy := execution.ApplyProved[len(execution.ApplyProved)-1]
	execution.Block, execution.RetiredWithHosts, execution.Operation = core, true, "destroy-later"
	return []lifecycle.BlockEvidence{policy}, execution, capability
}

// dispatchRows builds, per Ceph removal type, the execution each situation
// runs: kept (a staged destroy keeps the hosts), retired (the hosts leave in
// the same destroy), surviving (neither) and physical (the hosts leave
// through their selected erasures).
func dispatchRows(t *testing.T) map[string]map[string]dispatchRow {
	t.Helper()
	cluster := executionFor(t, coreRequest())
	cluster.Operation, cluster.RetiredWithHosts = "destroy-later", true
	_, smb := retiredSMB(t, requestMap("label", "mon", "count", 2))
	_, signOn := signOnRun(t, "apply-original")
	signOn.Operation, signOn.RetiredWithHosts = "destroy-later", true
	consumer := lifecycle.Execution{Block: reconciliation.Block{BlockDefinition: managedExportPlan(t, false), RequestDigest: strings.Repeat("c", 64)}, ApplyOperation: "apply-original", Operation: "destroy-later", RetiredWithHosts: true}
	_, replication := replicationExecution(t)
	replication.Operation, replication.RetiredWithHosts = "destroy-later", true
	policy, physicalCore, proofs := physicalProved(t)
	rows := map[string]map[string]dispatchRow{}
	for name, row := range map[string]dispatchRow{
		"core":        {New(api.CephCluster, nil), cluster},
		"smb":         {NewSMB(nil), smb},
		"sign-on":     {NewSignOn(nil), signOn},
		"consumer":    {NewConsumer(nil), consumer},
		"replication": {NewReplication(nil), replication},
	} {
		surviving := row.execution
		surviving.RetiredWithHosts = false
		if name == "smb" {
			surviving.ApplyProved = sambaProofs(t)
		}
		kept := keptDispatch(row.execution)
		keptCapability := row.capability
		if name == "core" {
			kept, keptCapability = keptDispatch(clientExecution(t)), New(api.CephClient, nil)
		}
		physical := row.execution
		physical.ApplyProved = append(slices.Clone(physical.ApplyProved), policy...)
		physicalCapability := row.capability
		if name == "core" {
			physical, physicalCapability = physicalCore, New(api.CephCluster, nil).WithProofs(proofs.proofs)
		}
		rows[name] = map[string]dispatchRow{
			"kept":      {keptCapability, kept},
			"retired":   row,
			"surviving": {row.capability, surviving},
			"physical":  {physicalCapability, physical},
		}
	}
	return rows
}

func dispatch(t *testing.T, row dispatchRow) (dispatchAnswer, string) {
	t.Helper()
	ctx := context.Background()
	result, err := row.capability.Destroy(ctx, row.execution)
	observed, observeErr := row.capability.ObserveRemoval(ctx, row.execution)
	probe := lifecycle.Probe{Block: row.execution.Block, ApplyOperation: row.execution.ApplyOperation, ApplyProved: row.execution.ApplyProved, RetiredWithHosts: row.execution.RetiredWithHosts}
	q, probeErr := row.capability.Quiescent(ctx, probe)
	if err == nil && string(observed.Evidence) != string(result.Evidence) {
		t.Errorf("the removal recorded %s and observes %s", result.Evidence, observed.Evidence)
	}
	return dispatchAnswer{destroy: string(result.Outcome), destroyStop: stopOf(err), observed: string(observed.Effect), observeStop: stopOf(observeErr),
		state: q.State, reason: q.Reason, refusal: q.Refusal.Code, probeStop: stopOf(probeErr), refused: q.Refused, repeats: q.Repeats}, string(result.Evidence)
}

func TestACreationWitnessDoesNotAuthorizeAnUnqualifiedOnlineInverse(t *testing.T) {
	t.Parallel()
	export := plannedExport(t, exportCatalog(3, withShares, subvolumeExport(exportNative())))
	for _, resource := range []struct {
		kind          api.Kind
		object, block string
		request       Request
		observed      ResourceEvidence
	}{
		{api.CephRBDImage, "disk", "ceph-rbd-disk", rbdRequest(), ResourceEvidence{ID: "d35ed01706a0"}},
		{api.CephSubvolume, "docs", "ceph-subvolume-docs", frozenSubvolume(), ResourceEvidence{ID: "0f8fad5b-d9cb-469f-a165-70867728950e", Path: "/volumes/_nogroup/docs/0f8fad5b-d9cb-469f-a165-70867728950e"}},
		{api.CephNFSExport, "docs", NFSExportBlockID("docs"), export, ResourceEvidence{ID: "1", Path: export.NFSExport.Native.Pseudo}},
		{api.CephObjectUser, "app-writer", ObjectUserBlockID("app-writer"), userRuntime(), ResourceEvidence{ID: "app-writer"}},
		{api.CephObjectBucket, "app-data", ObjectBucketBlockID("app-data"), bucketRuntime(), ResourceEvidence{ID: "app-data"}},
	} {
		t.Run(string(resource.kind), func(t *testing.T) {
			r := resource.request
			r.Owner, r.FSID = "", ""
			e := executionFor(t, r)
			e.Block.ID, e.Block.Kind, e.Block.Object = resource.block, string(resource.kind), resource.object
			e.Operation = "remove-later"
			r.Owner, r.FSID = e.ApplyOperation, FSIDFor(e.ApplyOperation, r.Cluster)
			ready := readyEvidence(r)
			ready.Request, ready.Resource = e.Block.RequestDigest, resource.observed
			e.PreviousEvidence = evidenceBytes(t, ready)
			runner := &recordingRunner{}
			answer, recorded := dispatch(t, dispatchRow{New(resource.kind, runner), e})
			if answer.destroyStop != cephHostsSurvive.Code || answer.observeStop != cephHostsSurvive.Code || !answer.refused ||
				answer.refusal != cephHostsSurvive.Code || runner.calls != 0 || recorded != "" {
				t.Fatalf("an unqualified online inverse reached its runner or recorded removed evidence: %+v, calls=%d", answer, runner.calls)
			}
		})
	}
}

// Every Ceph removal type (the core, SMB, sign-on, consumer and replication)
// answers the same situation through one dispatch: each kept, retired,
// surviving and physical step ends with one outcome and one stop whatever its
// type, and the evidence each records is the bytes it recorded before the
// dispatch was shared (testdata/removal-dispatch.golden, written at ecc8a6f18).
func TestEveryCephDependentShareOneRemovalDispatch(t *testing.T) {
	rows := dispatchRows(t)
	situations := []string{"kept", "retired", "surviving", "physical"}
	types := []string{"core", "smb", "sign-on", "consumer", "replication"}
	var evidence strings.Builder
	answers := map[string]map[string]dispatchAnswer{}
	for _, situation := range situations {
		answers[situation] = map[string]dispatchAnswer{}
		for _, name := range types {
			answer, recorded := dispatch(t, rows[name][situation])
			answers[situation][name] = answer
			if recorded == "" {
				recorded = "none"
			}
			fmt.Fprintf(&evidence, "%s %s %s\n", name, situation, recorded)
		}
	}
	matchesTextGolden(t, "removal-dispatch", []byte(evidence.String()))
	want := map[string]dispatchAnswer{
		"kept":      {destroy: string(reconciliation.OutcomeChanged), observed: string(reconciliation.EffectCompleted), state: lifecycle.Quiescent, reason: keptReason},
		"retired":   {destroy: string(reconciliation.OutcomeChanged), observed: string(reconciliation.EffectCompleted), state: lifecycle.Quiescent, reason: retiredReason},
		"surviving": {destroy: string(reconciliation.OutcomeFailed), destroyStop: cephHostsSurvive.Code, observed: string(reconciliation.EffectUnknown), observeStop: cephHostsSurvive.Code, state: lifecycle.Unproved, reason: survivingReason, refusal: cephHostsSurvive.Code, refused: true},
		"physical":  {destroy: string(reconciliation.OutcomeChanged), observed: string(reconciliation.EffectCompleted), state: lifecycle.Quiescent, reason: pendingPhysicalReason},
	}
	for _, situation := range situations {
		for _, name := range types {
			if got := answers[situation][name]; got != want[situation] {
				t.Errorf("%s %s answered %+v, want %+v", name, situation, got, want[situation])
			}
		}
	}
}

// physicalPolicyRows builds, per Ceph removal type, a physical retirement
// whose original apply recorded no erase policy (missing: its hosts are
// physical, proved by the cluster's own apply record) and one whose policy
// record is damaged (its request digest no longer matches).
func physicalPolicyRows(t *testing.T) map[string]map[string]dispatchRow {
	t.Helper()
	rows := dispatchRows(t)
	policy, physicalCore, proofs := physicalProved(t)
	cluster := retirementRecord(physicalCore.Block, reconciliation.Apply, []byte(`{}`))
	cluster.Operation = physicalCore.ApplyOperation
	damaged := policy[0]
	damaged.Block.RequestDigest = strings.Repeat("e", 64)
	out := map[string]map[string]dispatchRow{}
	for name, situations := range rows {
		retired := situations["retired"]
		missing, broken := retired.execution, retired.execution
		missing.ApplyProved = append(slices.DeleteFunc(slices.Clone(missing.ApplyProved), func(proof lifecycle.BlockEvidence) bool {
			return proof.Block.ID == cluster.Block.ID
		}), cluster)
		broken.ApplyProved = append(slices.Clone(missing.ApplyProved), damaged)
		capability := retired.capability
		if name == "core" {
			missing, broken, capability = physicalCore, physicalCore, New(api.CephCluster, nil).WithProofs(proofs.proofs)
			missing.ApplyProved = slices.DeleteFunc(slices.Clone(physicalCore.ApplyProved), func(proof lifecycle.BlockEvidence) bool {
				return proof.Implementation == PhysicalRetirementImplementation
			})
			broken.ApplyProved = append(slices.Clone(missing.ApplyProved), damaged)
		}
		out[name] = map[string]dispatchRow{"missing": {capability, missing}, "damaged": {capability, broken}}
	}
	return out
}

// A physical retirement whose original apply recorded no erase policy repeats
// the surviving refusal at quiescence, as every other Ceph step whose hosts
// stay, while its removal refuses ceph.retirement-refused; damaged policy
// evidence is no missing policy: quiescence stops with its own
// ceph.request-invalid, and nothing repeats a refusal the operator cannot
// clear by supplying the policy.
func TestAMissingPhysicalPolicyRepeatsTheSurvivingRefusalAndADamagedOneStops(t *testing.T) {
	want := map[string]dispatchAnswer{
		"missing": {destroy: string(reconciliation.OutcomeFailed), destroyStop: cephRetirementRefused.Code, observed: string(reconciliation.EffectUnknown), observeStop: cephRetirementRefused.Code,
			state: lifecycle.Unproved, reason: survivingReason, refusal: cephHostsSurvive.Code, refused: true, repeats: true},
		"damaged": {destroy: string(reconciliation.OutcomeFailed), destroyStop: cephRequestInvalid.Code, observed: string(reconciliation.EffectUnknown), observeStop: cephRequestInvalid.Code,
			state: lifecycle.Unproved, probeStop: cephRequestInvalid.Code},
	}
	for name, situations := range physicalPolicyRows(t) {
		for situation, row := range situations {
			if got, _ := dispatch(t, row); got != want[situation] {
				t.Errorf("%s with a %s physical policy answered %+v, want %+v", name, situation, got, want[situation])
			}
		}
	}
}

// The core's kept row above is a client, which records only that it goes with
// its cluster; a kept cluster itself runs its teardown over the kept hosts
// through the same dispatch and answers as every kept step does.
func TestAKeptClusterTakesItsTeardownThroughTheSharedDispatch(t *testing.T) {
	r := coreRequest()
	r.Owner, r.FSID = "apply-original", FSIDFor("apply-original", r.Cluster)
	runner := &keptRunner{}
	answer, recorded := dispatch(t, dispatchRow{New(api.CephCluster, runner).WithProofs(dependencyProofs{}), keptExecution(t, r)})
	want := dispatchAnswer{destroy: string(reconciliation.OutcomeChanged), observed: string(reconciliation.EffectCompleted), state: lifecycle.Quiescent, reason: keptReason}
	if answer != want {
		t.Fatalf("a kept cluster answered %+v, want %+v", answer, want)
	}
	if len(runner.runs) != 2 || runner.runs[0].Operation != "destroy" || runner.runs[1].Operation != "observe" || runner.runs[0].MaterialValues["retirement"] != keptRetirement {
		t.Fatalf("the kept cluster ran %+v", runner.runs)
	}
	if teardown, err := decodeKeptTeardown([]byte(recorded), r, strings.Repeat("b", 64)); err != nil || len(teardown.Hosts) != len(r.Hosts) {
		t.Fatalf("the kept cluster recorded %s (%v)", recorded, err)
	}
}
