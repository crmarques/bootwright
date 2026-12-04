package ceph

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

// mixedRootRetirement is a physical cluster whose first host keeps its root and whose second host's root the erase covers: the
// retained root makes the cluster block stop every manager, and the second host is the one a powered-off relaxation may count.
func mixedRootRetirement(t *testing.T) (PhysicalRetirementCapability, lifecycle.Execution, Request) {
	t.Helper()
	capability, execution, cluster, _ := physicalRetirementFixture(t)
	policy, err := DecodePhysicalRetirementRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	policy.Hosts[0].RetainRoot = true
	data, _ := policy.Canonical()
	execution.Block = retirementBlock(t, execution.Block.ID, execution.Block.Kind, execution.Block.Object, execution.Block.Implementation, data)
	prepared, err := capability.Apply(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.ApplyProved = append(execution.ApplyProved, retirementRecord(execution.Block, reconciliation.Apply, prepared.Evidence),
		imageProof(t, cluster.Cluster, cluster.Image, resolvedDigest))
	for _, pair := range execution.RemovalProved {
		if pair.Applied.Implementation == HostImplementation {
			execution.ApplyProved = append(execution.ApplyProved, pair.Applied)
		}
	}
	cluster.Hosts[0].RetainRoot, cluster.Controller = true, "controller"
	if execution.Material == nil {
		execution.Material = map[string]secrets.Material{}
	}
	for i := range cluster.Hosts {
		if cluster.Hosts[i].HostKeyRef == "" {
			cluster.Hosts[i].HostKeyRef = cluster.Hosts[i].Name + "-host-key"
		}
		execution.Material[cluster.Hosts[i].HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey()})
	}
	canonical, _ := cluster.Canonical()
	execution.Block, execution.RetiredWithHosts = retirementBlock(t, ClusterBlockID(cluster.Cluster), string(api.CephCluster), cluster.Cluster, Implementation, canonical), true
	execution.Operation, execution.Attempt = "destroy-later", 1
	if len(managerRetirementMachines(cluster)) < 2 || !erasedRoot(cluster.Hosts[1]) {
		t.Fatalf("the fixture has no erased-root host beside its retained root: %+v", cluster.Hosts)
	}
	return capability, execution, cluster
}

type poweredOffFleet struct {
	running map[string]bool
	calls   []string
}

func (f *poweredOffFleet) bind(t *testing.T, e *lifecycle.Execution, hosts []string) {
	e.PowerMachine = func(_ context.Context, name string, on bool) error {
		if !slices.Contains(hosts, name) {
			t.Fatalf("unexpected power target %q", name)
		}
		f.calls = append(f.calls, fmt.Sprintf("%s:%t", name, on))
		f.running[name] = on
		return nil
	}
	e.MachineStopped = func(_ context.Context, name string) (bool, error) { return !f.running[name], nil }
	e.PrepareRemoval = func(_ context.Context, receipt json.RawMessage) error {
		f.calls = append(f.calls, "receipt")
		e.RemovalPreparations = append(e.RemovalPreparations, receipt)
		return nil
	}
}

// OD21: a data host whose OS no longer answers counts as running no manager only under the per-Machine relaxation the destroy plan
// froze, read through its registered power control; the round never powers it on or reaches it, records the same five-member
// managers proof, and the host's erase stays: retain with powered-off on one Machine is a usage error, and the relaxation names it.
func TestABMCProvedOffCephHostPassesManagerRetirementUnderAFrozenRelaxationAndKeepsItsErase(t *testing.T) {
	capability, e, cluster := mixedRootRetirement(t)
	hosts := installedMachines(cluster)
	off := cluster.Hosts[1].Machine
	fleet := &poweredOffFleet{running: map[string]bool{}}
	fleet.bind(t, &e, hosts)
	e.Relaxations = map[string][]string{off: {lifecycle.PoweredOff}}
	freezeRelaxed(&e, off, lifecycle.PoweredOff)
	names, _ := json.Marshal([]string{off})
	runner := &tiebreakerRunner{managers: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
		if fleet.running[off] || request.MaterialValues["skipped"] != base64.StdEncoding.EncodeToString(names) {
			return lifecycle.RunResult{}, request.Refusals["transport"]
		}
		fleet.calls = append(fleet.calls, request.Operation)
		return managersAnswer(request, true)
	}}
	core := New(api.CephCluster, runner).WithProofs(capability.proofs)
	result, err := core.Destroy(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || result.Evidence == nil {
		t.Fatalf("destroy %+v %+v", result, diagnostics.Of(err))
	}
	var want []string
	for _, name := range hosts {
		if name != off {
			want = append(want, name+":true")
		}
	}
	want = append(want, "destroy", "receipt")
	for _, name := range hosts {
		if name != off {
			want = append(want, name+":false")
		}
	}
	if !slices.Equal(fleet.calls, want) {
		t.Fatalf("retirement performed %v, want %v", fleet.calls, want)
	}
	if len(e.RemovalPreparations) != 1 {
		t.Fatalf("managers proofs %d", len(e.RemovalPreparations))
	}
	var members map[string]json.RawMessage
	var proof ManagersEvidence
	if json.Unmarshal(e.RemovalPreparations[0], &members) != nil || len(members) != 5 || json.Unmarshal(e.RemovalPreparations[0], &proof) != nil ||
		!proof.Stopped || proof.Version != ManagersEvidenceVersion || proof.Request != e.Block.RequestDigest {
		t.Fatalf("managers proof %s (%v)", e.RemovalPreparations[0], err)
	}
	if observed, err := core.ObserveRemoval(context.Background(), e); err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation %+v %+v", observed, diagnostics.Of(err))
	}
	loci := core.Loci(e.Block)
	offered := map[string][]string{}
	for _, locus := range loci {
		if !locus.GuardsOthers {
			t.Fatalf("a data host part %+v does not guard others", locus)
		}
		offered[locus.Machine] = locus.Methods
	}
	if !slices.Equal(offered[off], []string{lifecycle.PoweredOff}) || len(offered[cluster.Hosts[0].Machine]) != 0 {
		t.Fatalf("loci %+v", loci)
	}
	relaxed, err := core.Relax(context.Background(), e.Block, lifecycle.PoweredOff, off)
	if err != nil || !slices.ContainsFunc(relaxed.Impacts, func(impact string) bool {
		return impact == "count the managers of "+off+" stopped only while its registered power control proves it off, never powering it on; its erase still runs"
	}) {
		t.Fatalf("relaxed removal %+v (%v)", relaxed, err)
	}
	if _, err := lifecycle.ParseRelaxations([]string{lifecycle.PoweredOffAuthorization + off, lifecycle.EraseAuthorization + off + ":" + lifecycle.EraseRetain}); err == nil {
		t.Fatal("powered-off combined with a waived erase")
	}
}

func TestPoweredOffNeverAppliesWithoutTheToken(t *testing.T) {
	capability, e, cluster := mixedRootRetirement(t)
	hosts := installedMachines(cluster)
	fleet := &poweredOffFleet{running: map[string]bool{}}
	fleet.bind(t, &e, hosts)
	runner := &tiebreakerRunner{managers: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
		if _, skips := request.MaterialValues["skipped"]; skips {
			t.Fatal("a destroy naming no relaxation skipped a host")
		}
		return lifecycle.RunResult{}, request.Refusals["transport"]
	}}
	core := New(api.CephCluster, runner).WithProofs(capability.proofs)
	_, err := core.Destroy(context.Background(), e)
	if len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "ceph.boundary-unproved" || len(e.RemovalPreparations) != 0 {
		t.Fatalf("an unanswered host without the token = %+v", diagnostics.Of(err))
	}
	for _, name := range hosts {
		if !slices.Contains(fleet.calls, name+":true") {
			t.Fatalf("Machine/%s was not powered on: %v", name, fleet.calls)
		}
	}
	if len(poweredOffMachines(cluster, map[string][]string{cluster.Hosts[0].Machine: {lifecycle.PoweredOff}}, nil)) != 0 {
		t.Fatal("a retained-root host was counted powered off")
	}
}

// The relaxed host is re-proved off before the round, after it and in the observation; found on, each refuses ceph.boundary-unproved naming the Machine, and no proof or cleanup follows.
func TestAPoweredOffRelaxationRefusesAHostFoundOn(t *testing.T) {
	for _, point := range []string{"before", "after", "observe"} {
		t.Run(point, func(t *testing.T) {
			capability, e, cluster := mixedRootRetirement(t)
			hosts := installedMachines(cluster)
			off := cluster.Hosts[1].Machine
			fleet := &poweredOffFleet{running: map[string]bool{}}
			fleet.bind(t, &e, hosts)
			e.Relaxations = map[string][]string{off: {lifecycle.PoweredOff}}
			freezeRelaxed(&e, off, lifecycle.PoweredOff)
			runner := &tiebreakerRunner{managers: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
				if point == "after" {
					fleet.running[off] = true
				}
				return managersAnswer(request, true)
			}}
			core := New(api.CephCluster, runner).WithProofs(capability.proofs)
			ctx := context.Background()
			var err error
			switch point {
			case "before":
				fleet.running[off] = true
				_, err = core.Destroy(ctx, e)
			case "after":
				_, err = core.Destroy(ctx, e)
			case "observe":
				if _, err := core.Destroy(ctx, e); err != nil {
					t.Fatal(diagnostics.Of(err))
				}
				fleet.running[off] = true
				var observed lifecycle.Observation
				observed, err = core.ObserveRemoval(ctx, e)
				if observed.Effect != reconciliation.EffectUnknown {
					t.Fatalf("observation %+v", observed)
				}
			}
			if len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "ceph.boundary-unproved" || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/"+off) {
				t.Fatalf("a powered-off host found on (%s) = %+v", point, diagnostics.Of(err))
			}
			if point == "before" && (len(runner.runs) != 0 || len(fleet.calls) != 0) {
				t.Fatalf("the round ran over a powered-off host found on: %d runs, %v", len(runner.runs), fleet.calls)
			}
			if point != "observe" && slices.Contains(fleet.calls, "receipt") {
				t.Fatalf("a proof followed a host found on: %v", fleet.calls)
			}
		})
	}
}

// A retained root's FSID removal runs while the cluster's other hosts may run, so it re-proves every host of its cluster the plan
// froze powered-off before it starts: one found on refuses before any call.
func TestAPoweredOffHostIsReprovedOffBeforeARetainedRootsFSIDRemoval(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-1")
	var off string
	for i := range r.Cluster.Hosts {
		switch r.Cluster.Hosts[i].Name {
		case r.Host:
			r.Cluster.Hosts[i].Physical, r.Cluster.Hosts[i].RetainRoot, r.Cluster.Hosts[i].Devices = true, true, []Device{}
		case "node-2":
			r.Cluster.Hosts[i].Physical, r.Cluster.Hosts[i].RetainRoot = true, false
			off = r.Cluster.Hosts[i].Machine
		}
	}
	raw, err := r.canonical()
	if err != nil || off == "" {
		t.Fatal(err, off)
	}
	e.Block = retirementBlock(t, e.Block.ID, e.Block.Kind, e.Block.Object, e.Block.Implementation, raw)
	e.RetiredWithHosts, e.Attempt = true, 1
	host, _ := r.target()
	claim := retirementBlock(t, "claim-"+host.Machine, string(api.Machine), host.Machine, "machine-baremetal-v1", []byte(`{}`))
	offClaim := retirementBlock(t, "claim-"+off, string(api.Machine), off, "machine-baremetal-v1", []byte(`{}`))
	e.ApplyProved = append(e.ApplyProved, retirementRecord(claim, reconciliation.Apply, []byte(`{}`)), retirementRecord(offClaim, reconciliation.Apply, []byte(`{}`)))
	policy := PhysicalRetirementRequest{Version: PhysicalRetirementImplementation, Cluster: r.Cluster.Cluster, Hosts: []PhysicalRetirementHost{{Name: host.Name, Machine: host.Machine, RetainRoot: true, Devices: []Device{}, EraseTargets: []PhysicalEraseTarget{}}}}
	policyRaw, _ := policy.Canonical()
	block := retirementBlock(t, PhysicalRetirementBlockID(policy.Cluster), string(api.CephCluster), policy.Cluster, PhysicalRetirementImplementation, policyRaw)
	policyProof, _ := json.Marshal(PhysicalRetirementEvidence{Version: PhysicalRetirementImplementation, Cluster: policy.Cluster, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Request: block.RequestDigest, Prepared: true, Receipts: []PhysicalRetirementReceipt{}})
	e.ApplyProved = append(e.ApplyProved, retirementRecord(block, reconciliation.Apply, policyProof))
	proof := HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Image: PinnedRepository + "@" + resolvedDigest, Removed: true, NativeRemoved: true, Devices: []HostDevice{}}
	evidence, _ := json.Marshal(proof)
	core := Request{Version: Version, Action: "cluster", Cluster: policy.Cluster, Hosts: r.Cluster.Hosts}
	coreRaw, _ := core.Canonical()
	coreBlock := retirementBlock(t, ClusterBlockID(core.Cluster), string(api.CephCluster), core.Cluster, Implementation, coreRaw)
	e.OriginalRemovalDependents = []lifecycle.BlockEvidence{retirementRecord(coreBlock, reconciliation.Apply, []byte(`{}`))}
	e.Relaxations = map[string][]string{off: {lifecycle.PoweredOff}}
	e.PowerMachine = func(_ context.Context, machine string, _ bool) error {
		if machine != host.Machine {
			t.Fatalf("the cleanup powered Machine/%s", machine)
		}
		return nil
	}
	e.PrepareRemoval = func(_ context.Context, data json.RawMessage) error {
		e.RemovalPreparations = append(e.RemovalPreparations, data)
		return nil
	}
	for _, found := range []bool{true, false} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
		e.MachineStopped = func(_ context.Context, machine string) (bool, error) { return machine != off || !found, nil }
		_, err := NewHost(runner).WithProofs(retainedHostProofs{proofs}).removeFromRetainedHost(context.Background(), e, host.Machine)
		if found && (len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "ceph.boundary-unproved" || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/"+off) || runner.calls != 0) {
			t.Fatalf("a powered-off host found on = %+v, calls %d", diagnostics.Of(err), runner.calls)
		}
		if !found && (err != nil || runner.calls != 1) {
			t.Fatalf("a powered-off host proved off = %+v, calls %d", diagnostics.Of(err), runner.calls)
		}
	}
}

// The cluster step's removal names the manager round it runs: a host the step
// counts powered off, or that another part of the same step counts, has no
// power-on line, while every other manager host keeps its own.
func TestAPoweredOffHostLeavesTheManagerRoundLinesOfItsStep(t *testing.T) {
	_, e, cluster := mixedRootRetirement(t)
	capability := New(api.CephCluster, nil)
	var erased []string
	for _, host := range cluster.Hosts {
		if erasedRoot(host) && slices.Contains(managerRetirementMachines(cluster), host.Machine) {
			erased = append(erased, host.Machine)
		}
	}
	powerOn := func(machine string) string {
		return "power on " + machine + ", stop the Ceph managers on " + machine + " and power it off"
	}
	for count := 1; count <= len(erased); count++ {
		block := e.Block
		block.Inverse = &reconciliation.Inverse{}
		for _, machine := range erased[:count] {
			block.Inverse.Relaxed = append(block.Inverse.Relaxed, reconciliation.RelaxedLocus{Machine: machine, Method: lifecycle.PoweredOff})
		}
		for _, machine := range erased[:count] {
			removal, err := capability.Relax(context.Background(), block, lifecycle.PoweredOff, machine)
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			for _, host := range managerRetirementMachines(cluster) {
				if counted := slices.Contains(erased[:count], host); counted == slices.Contains(removal.Impacts, powerOn(host)) {
					t.Errorf("powered off %v: the removal of %s states %q %v: %v", erased[:count], machine, powerOn(host), !counted, removal.Impacts)
				}
			}
		}
	}
}

// A powered-off data host counts stopped only while managers retire: once the
// cluster step abandons its provided tiebreaker and erases every root, the
// relaxation does nothing, so the step no longer offers it.
func TestAnAbandonedTiebreakerWithdrawsThePoweredOffPart(t *testing.T) {
	r := providedStretchRequest(t)
	for index := range r.Hosts {
		r.Hosts[index].Physical = !r.Hosts[index].Provided
	}
	e := tiebreakerExecution(t, r)
	offers := func(block reconciliation.Block) bool {
		return slices.ContainsFunc(New(api.CephCluster, nil).Loci(block), func(locus lifecycle.Locus) bool { return slices.Contains(locus.Methods, lifecycle.PoweredOff) })
	}
	if !offers(e.Block) {
		t.Fatal("a physical stretch cluster removing its tiebreaker offers no powered-off part")
	}
	freezeRelaxed(&e, "tie", lifecycle.Abandon)
	if offers(e.Block) {
		t.Fatal("the cluster step offers powered-off with its tiebreaker abandoned and every root erased")
	}
}

// The offer and the execution read one root waiver: another host's erase=<y>:retain is frozen on y's erase
// step, never on the cluster step, yet it makes the manager round run, so the cluster step offers powered-off
// for a dead erased data host once the plan shows it that waiver, and the execution skips that host.
func TestAnAbandonedTiebreakerBesideAWaivedRootKeepsThePoweredOffPart(t *testing.T) {
	r := providedStretchRequest(t)
	for index := range r.Hosts {
		r.Hosts[index].Physical = !r.Hosts[index].Provided
	}
	e := tiebreakerExecution(t, r)
	var data []string
	for _, host := range r.Hosts {
		if host.Physical && erasedRoot(host) {
			data = append(data, host.Machine)
		}
	}
	if len(data) < 2 {
		t.Fatalf("the fixture has %d erased-root physical hosts", len(data))
	}
	waived, dead := data[0], data[1]
	freezeRelaxed(&e, "tie", lifecycle.Abandon)
	offered := func(block reconciliation.Block, machine string) bool {
		return slices.ContainsFunc(New(api.CephCluster, nil).Loci(block), func(locus lifecycle.Locus) bool {
			return locus.Machine == machine && slices.Contains(locus.Methods, lifecycle.PoweredOff)
		})
	}
	if offered(e.Block, dead) {
		t.Fatal("the cluster step offers powered-off with its tiebreaker abandoned and every root erased")
	}
	seen := e.Block
	inverse := *e.Block.Inverse
	inverse.Relaxed = append(slices.Clone(inverse.Relaxed), reconciliation.RelaxedLocus{Machine: waived, Method: lifecycle.EraseRetain})
	seen.Inverse = &inverse
	if !offered(seen, dead) || offered(seen, waived) {
		t.Fatalf("the step shown the waiver of %s offers powered-off for %s=%v, for %s=%v", waived, dead, offered(seen, dead), waived, offered(seen, waived))
	}
	roots := map[string][]string{"tie": {lifecycle.Abandon}, waived: {lifecycle.EraseRetain}, dead: {lifecycle.PoweredOff}}
	own := map[string][]string{"tie": {lifecycle.Abandon}, dead: {lifecycle.PoweredOff}}
	if !retiresManagersOf(r, tiebreakerAbandoned(r, own), roots) {
		t.Fatal("the waived root does not make the managers retire")
	}
	if got := poweredOffMachines(r, own, roots); !slices.Equal(got, []string{dead}) {
		t.Fatalf("the manager round skips %v, not %s", got, dead)
	}
	if got := poweredOffMachines(r, own, map[string][]string{"tie": {lifecycle.Abandon}, dead: {lifecycle.PoweredOff}}); len(got) != 0 {
		t.Fatalf("the manager round skips %v with every root erased", got)
	}
}

// A Machine the plan keeps or abandons is never counted stopped on its power
// proof, whatever the cluster step froze.
func TestAKeptOrAbandonedMachineIsNeverCountedPoweredOff(t *testing.T) {
	_, _, cluster := mixedRootRetirement(t)
	off := cluster.Hosts[1].Machine
	own := map[string][]string{off: {lifecycle.PoweredOff}}
	if got := poweredOffMachines(cluster, own, nil); !slices.Equal(got, []string{off}) {
		t.Fatalf("powered-off machines %v", got)
	}
	for _, method := range []string{lifecycle.EraseRetain, lifecycle.Abandon} {
		if got := poweredOffMachines(cluster, own, map[string][]string{off: {lifecycle.PoweredOff, method}}); len(got) != 0 {
			t.Errorf("a Machine relaxed by %s counted powered off: %v", method, got)
		}
	}
}

// The cluster step states the manager round its execution runs: shown a
// root another step waives, the abandonment of its tiebreaker still names
// every manager host's power cycle, as retire() runs it from the plan-wide
// waiver, and a powered-off host keeps none.
func TestAnAbandonedTiebreakerBesideAWaivedRootStatesTheManagerRound(t *testing.T) {
	r := providedStretchRequest(t)
	for index := range r.Hosts {
		r.Hosts[index].Physical = !r.Hosts[index].Provided
	}
	e := tiebreakerExecution(t, r)
	var data []string
	for _, host := range r.Hosts {
		if host.Physical && erasedRoot(host) {
			data = append(data, host.Machine)
		}
	}
	waived, dead := data[0], data[1]
	powerOn := func(machine string) string {
		return "power on " + machine + ", stop the Ceph managers on " + machine + " and power it off"
	}
	block := e.Block
	block.Inverse = &reconciliation.Inverse{Relaxed: []reconciliation.RelaxedLocus{{Machine: "tie", Method: lifecycle.Abandon}}}
	abandoned, err := New(api.CephCluster, nil).Relax(context.Background(), block, lifecycle.Abandon, "tie")
	if err != nil || slices.ContainsFunc(abandoned.Impacts, func(impact string) bool { return strings.HasPrefix(impact, "power on ") }) {
		t.Fatalf("with every root erased the abandonment states %v (%v)", abandoned.Impacts, diagnostics.Of(err))
	}
	block.Inverse.Relaxed = append(block.Inverse.Relaxed, reconciliation.RelaxedLocus{Machine: waived, Method: lifecycle.EraseRetain}, reconciliation.RelaxedLocus{Machine: dead, Method: lifecycle.PoweredOff})
	for _, method := range []struct{ name, machine string }{{lifecycle.Abandon, "tie"}, {lifecycle.PoweredOff, dead}} {
		relaxed, err := New(api.CephCluster, nil).Relax(context.Background(), block, method.name, method.machine)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		for _, machine := range managerRetirementMachines(r) {
			if stated := slices.Contains(relaxed.Impacts, powerOn(machine)); stated == (machine == dead) {
				t.Errorf("%s of %s beside the waived root of %s states %q %v: %v", method.name, method.machine, waived, powerOn(machine), stated, relaxed.Impacts)
			}
		}
	}
}
