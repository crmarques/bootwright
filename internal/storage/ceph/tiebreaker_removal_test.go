package ceph

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

type tiebreakerRunner struct {
	runs     []lifecycle.RunRequest
	answer   func(lifecycle.RunRequest) (lifecycle.RunResult, error)
	evidence TiebreakerEvidence
	managers func(lifecycle.RunRequest) (lifecycle.RunResult, error)
}

func (r *tiebreakerRunner) Run(_ context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.runs = append(r.runs, request)
	if request.MaterialValues["retirement"] == managersRetirement {
		if r.managers != nil {
			return r.managers(request)
		}
		return managersAnswer(request, true)
	}
	if r.answer != nil {
		return r.answer(request)
	}
	data, _ := json.Marshal(r.evidence)
	return lifecycle.RunResult{Outcome: "changed", Evidence: data}, nil
}

func managersAnswer(request lifecycle.RunRequest, stopped bool) (lifecycle.RunResult, error) {
	var frozen Request
	if err := json.Unmarshal(request.Canonical, &frozen); err != nil {
		return lifecycle.RunResult{}, err
	}
	data, _ := json.Marshal(ManagersEvidence{FSID: frozen.FSID, Owner: frozen.Owner, Request: request.Digest, Stopped: stopped, Version: ManagersEvidenceVersion})
	outcome := reconciliation.OutcomeChanged
	if request.Operation == "observe" {
		outcome = ""
	}
	return lifecycle.RunResult{Outcome: outcome, Evidence: data}, nil
}

// A virtual host is shut off before its cluster retires and the provided tiebreaker runs a MON alone, so neither has a manager to
// stop: only a cluster on physical hosts stops its managers, and only when a host or its tiebreaker removes the FSID.
func TestOnlyAPhysicalClusterThatRemovesAnFSIDStopsItsManagers(t *testing.T) {
	stretch := providedStretchRequest(t)
	if retiresManagers(stretch) {
		t.Fatal("a virtual stretch cluster stops its managers")
	}
	physical := func(r Request, retain bool) Request {
		r.Hosts = slices.Clone(r.Hosts)
		for i := range r.Hosts {
			if !r.Hosts[i].Provided {
				r.Hosts[i].Physical, r.Hosts[i].RetainRoot = true, retain
			}
		}
		return r
	}
	if !retiresManagers(physical(stretch, false)) || !retiresManagers(physical(coreRequest(), true)) {
		t.Fatal("a physical cluster that removes an FSID does not stop its managers")
	}
	if retiresManagers(physical(coreRequest(), false)) {
		t.Fatal("a physical cluster whose hosts all erase their roots stops its managers")
	}
	pool := physical(coreRequest(), true)
	pool.Action = "pool"
	if retiresManagers(pool) {
		t.Fatal("a pool block stops the managers")
	}
	for _, cases := range []struct {
		request  Request
		machines []string
	}{
		{request: stretch},
		{request: physical(stretch, false), machines: installedMachines(stretch)},
		{request: physical(coreRequest(), false)},
		{request: physical(coreRequest(), true), machines: installedMachines(coreRequest())},
	} {
		data, err := cases.request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}}
		facts, err := (Capability{}).Facts(block)
		machines := facts.OnlineRetirement
		if err != nil || !slices.Equal(machines, cases.machines) {
			t.Fatalf("online retirement requires %v, want %v (%v)", machines, cases.machines, err)
		}
	}
}

func tiebreakerExecution(t *testing.T, r Request) lifecycle.Execution {
	t.Helper()
	frozen := r
	frozen.Owner, frozen.FSID = "", ""
	e := executionFor(t, frozen)
	e.Operation, e.RetiredWithHosts, e.Attempt = "destroy-later", true, 1
	key, err := trust.ParseAuthorizedKey(string(hostPublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	e.Material = map[string]secrets.Material{"fleet-key": secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("fleet-private")}),
		"tie-known-hosts": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(key.Line(tieAddress, 22))})}
	for _, h := range r.Hosts {
		if !h.Provided {
			e.Material[h.HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey()})
		}
	}
	return e
}

func providedStretchRequest(t *testing.T) Request {
	t.Helper()
	r := stretchRequest(t)
	for i := range r.Hosts {
		if !r.Hosts[i].Provided {
			r.Hosts[i].HostKeyRef = r.Hosts[i].Name + "-host-key"
		}
	}
	return r
}

func removedTiebreaker(r Request, removed, attempted bool) TiebreakerEvidence {
	return TiebreakerEvidence{Attempted: attempted, FSID: r.FSID, Host: "tie", Owner: r.Owner, Removed: removed, Request: strings.Repeat("b", 64), Version: TiebreakerEvidenceVersion}
}

func TestTheSurvivingHostBindingLeavesOutOnlyTheProvidedTiebreaker(t *testing.T) {
	r := providedStretchRequest(t)
	e := tiebreakerExecution(t, r)
	for _, kind := range []api.Kind{api.CephCluster, api.CephPool} {
		machines, err := boundHosts(New(kind, nil), e.Block)
		if err != nil || !slices.Equal(machines, []string{"node-1", "node-2", "node-3", "node-4"}) {
			t.Fatalf("%s host machines = %v (%v)", kind, machines, err)
		}
	}
	if !slices.Contains(requestMachines(r), "tie") || !slices.Equal(clusterRetirement(r).RetiredWith, requestMachines(r)) {
		t.Fatalf("the retirement record no longer names the tiebreaker: %v", clusterRetirement(r).RetiredWith)
	}
	q, err := New(api.CephCluster, nil).Quiescent(context.Background(), lifecycle.Probe{Block: e.Block, RetiredWithHosts: true})
	if err != nil || q.State != lifecycle.Quiescent {
		t.Fatalf("quiescence %+v (%v)", q, err)
	}
	unprovided := coreRequest()
	if machines, _ := boundHosts(New(api.CephCluster, nil), executionFor(t, unprovided).Block); !slices.Equal(machines, requestMachines(unprovided)) {
		t.Fatalf("an installed host left the binding: %v", machines)
	}
}

func TestACompleteTiebreakerDestroyRemovesItsFootprintBeforeTheRetirementRecordGolden(t *testing.T) {
	r := providedStretchRequest(t)
	runner := &tiebreakerRunner{evidence: removedTiebreaker(r, true, true)}
	result, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), tiebreakerExecution(t, r))
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("destroy %+v %+v", result, diagnostics.Of(err))
	}
	if len(runner.runs) != 1 {
		t.Fatalf("runs %d", len(runner.runs))
	}
	run := runner.runs[0]
	if run.Operation != "destroy" || run.MaterialValues["retirement"] != tiebreakerRetirement || len(run.MaterialValues) != 1 || len(run.Outputs) != 0 || run.ReadOnly {
		t.Fatalf("run %s values %v outputs %v", run.Operation, run.MaterialValues, run.Outputs)
	}
	for _, file := range run.Materials {
		if file.Secret == "cluster-key" || file.Secret == r.RegistryRef {
			t.Fatalf("the removal lent %s", file.Secret)
		}
	}
	for reason, machine := range map[string]string{"tiebreaker-foreign": "Machine/tie", "tiebreaker-unreachable": "Machine/tie at 198.51.100.10:22", "transport": "Machine/tie"} {
		if d := diagnostics.Of(run.Refusals[reason]); len(d) != 1 || !strings.Contains(d[0].Message, machine) || !strings.Contains(d[0].Remediation, "--dry-run --authorize abandon=tie") {
			t.Fatalf("%s refusal %+v", reason, d)
		}
	}
	var recorded Retirement
	if err := json.Unmarshal(result.Evidence, &recorded); err != nil || recorded.Version != RetirementVersion || recorded.Tiebreaker == nil ||
		*recorded.Tiebreaker != (RetiredTiebreaker{Host: "tie", Machine: "tie", Removed: true}) || !slices.Contains(recorded.RetiredWith, "tie") {
		t.Fatalf("retirement %s (%v)", result.Evidence, err)
	}
	matchesGolden(t, "retirement-cluster-stretch", result.Evidence, false)
	data, _ := json.Marshal(runner.evidence)
	matchesGolden(t, "evidence-tiebreaker-removed", data, false)
	if read, err := decodeTiebreakerEvidence(data, r, r.Hosts[slices.IndexFunc(r.Hosts, func(h Host) bool { return h.Provided })], strings.Repeat("b", 64)); err != nil || read != runner.evidence {
		t.Fatalf("tiebreaker evidence read back %+v %v", read, err)
	}
	if effect, err := EvaluateRetirement(result.Evidence, r, true); err != nil || effect != reconciliation.EffectCompleted {
		t.Fatalf("own record %s %v", effect, err)
	}
}

func TestATiebreakerDestroyRecordsNoRetirementUnlessAbsenceIsProved(t *testing.T) {
	r := providedStretchRequest(t)
	lost := errors.New("the reply was lost")
	for name, answer := range map[string]func(lifecycle.RunRequest) (lifecycle.RunResult, error){
		"lost reply": func(lifecycle.RunRequest) (lifecycle.RunResult, error) { return lifecycle.RunResult{}, lost },
		"unreachable": func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
			return lifecycle.RunResult{}, request.Refusals["tiebreaker-unreachable"]
		},
		"foreign": func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
			return lifecycle.RunResult{}, request.Refusals["tiebreaker-foreign"]
		},
		"not removed": func(lifecycle.RunRequest) (lifecycle.RunResult, error) {
			data, _ := json.Marshal(removedTiebreaker(r, false, true))
			return lifecycle.RunResult{Outcome: "changed", Evidence: data}, nil
		},
		"another host": func(lifecycle.RunRequest) (lifecycle.RunResult, error) {
			e := removedTiebreaker(r, true, true)
			e.Host = "node-1"
			data, _ := json.Marshal(e)
			return lifecycle.RunResult{Outcome: "changed", Evidence: data}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &tiebreakerRunner{answer: answer}
			result, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), tiebreakerExecution(t, r))
			if err == nil || result.Evidence != nil || result.Outcome == reconciliation.OutcomeChanged || len(runner.runs) != 1 {
				t.Fatalf("destroy %+v %v after %d runs", result, err, len(runner.runs))
			}
		})
	}
}

func TestEveryReadOnlyRefusalPrecedesTheTiebreakerRemoval(t *testing.T) {
	r := providedStretchRequest(t)
	e := tiebreakerExecution(t, r)
	e.ApplyOperation = ""
	runner := &tiebreakerRunner{evidence: removedTiebreaker(r, true, true)}
	if _, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), e); err == nil || len(runner.runs) != 0 {
		t.Fatalf("a refused retirement reached the tiebreaker: %v after %d runs", err, len(runner.runs))
	}
	e = tiebreakerExecution(t, r)
	e.ApplyProved = nil
	if _, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), e); err == nil || len(runner.runs) != 0 {
		t.Fatalf("an unproved image reached the tiebreaker: %v after %d runs", err, len(runner.runs))
	}
}

func TestOnlyTheStretchClusterBlockReachesItsProvidedTiebreaker(t *testing.T) {
	r := providedStretchRequest(t)
	r.Action, r.Pool = "pool", &Pool{Name: "volumes", Object: "volumes"}
	e := tiebreakerExecution(t, r)
	e.Block.ID, e.Block.Kind, e.Block.Object = "ceph-pool-volumes", string(api.CephPool), "volumes"
	runner := &tiebreakerRunner{}
	result, err := New(api.CephPool, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), e)
	var recorded Retirement
	if err != nil || len(runner.runs) != 0 || json.Unmarshal(result.Evidence, &recorded) != nil || recorded.Tiebreaker != nil || recorded.Version != RetirementVersion {
		t.Fatalf("pool retirement %s %+v after %d runs", result.Evidence, diagnostics.Of(err), len(runner.runs))
	}
}

func TestTheTiebreakerRemovalObservationReadsTheHostBeforeAnyRepeat(t *testing.T) {
	r := providedStretchRequest(t)
	for name, test := range map[string]struct {
		evidence TiebreakerEvidence
		fail     bool
		effect   reconciliation.EffectState
	}{
		"absent":                    {removedTiebreaker(r, true, true), false, reconciliation.EffectCompleted},
		"absent without an attempt": {removedTiebreaker(r, true, false), false, reconciliation.EffectCompleted},
		"partly removed":            {removedTiebreaker(r, false, true), false, reconciliation.EffectPartial},
		"untouched":                 {removedTiebreaker(r, false, false), false, reconciliation.EffectNoEffect},
		"unreachable":               {TiebreakerEvidence{}, true, reconciliation.EffectUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &tiebreakerRunner{evidence: test.evidence}
			if test.fail {
				runner.answer = func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
					return lifecycle.RunResult{}, request.Refusals["tiebreaker-unreachable"]
				}
			}
			e := tiebreakerExecution(t, r)
			observed, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).ObserveRemoval(context.Background(), e)
			if observed.Effect != test.effect || (err != nil) != test.fail || len(runner.runs) != 1 || runner.runs[0].Operation != "observe" ||
				runner.runs[0].MaterialValues["retirement"] != tiebreakerRetirement || len(runner.runs[0].Outputs) != 0 {
				t.Fatalf("observation %+v %v", observed, err)
			}
			if test.fail && !strings.Contains(diagnostics.Of(err)[0].Message, "never taken as cleaned") && !strings.Contains(diagnostics.Of(err)[0].Remediation, "never taken as cleaned") {
				t.Fatalf("unreachable %+v", diagnostics.Of(err))
			}
			if effect, _ := EvaluateRetirement(observed.Evidence, r, true); (test.effect == reconciliation.EffectCompleted) != (effect == reconciliation.EffectCompleted) {
				t.Fatalf("evidence %s", observed.Evidence)
			}
		})
	}
}

func TestARetirementRecordOfAnotherVersionRefusesByName(t *testing.T) {
	r := providedStretchRequest(t)
	other := retirementFor(r)
	data, _ := json.Marshal(other)
	_, err := EvaluateRetirement(data, r, true)
	refusedStop(t, err, cephOtherBuild, "the Ceph retirement record carries no version, and this build reads only ceph-core-retirement-v1",
		"continue this operation with the Bootwright build that recorded it")
	stray := clusterRetirement(r)
	stray.Tiebreaker.Removed = false
	data, _ = json.Marshal(stray)
	if effect, err := EvaluateRetirement(data, r, true); err == nil || effect != reconciliation.EffectUnknown {
		t.Fatalf("an uncleaned tiebreaker was accepted: %s %v", effect, err)
	}
}

// A tiebreaker an apply refused at the prerequisites never claimed proves removed with no attempt: the removal check reads
// completed, which TestARemovalResolvesAnUnknownApplyBlockByTheRemovalsCheck resolves to no effect, and the destroy retires the block.
func TestDestroyRetiresAClusterBlockWhoseApplyRefusedAtPrerequisites(t *testing.T) {
	r := providedStretchRequest(t)
	untouched, _ := json.Marshal(removedTiebreaker(r, true, false))
	runner := &tiebreakerRunner{answer: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
		outcome := reconciliation.OutcomeUnchanged
		if request.Operation == "observe" {
			outcome = ""
		}
		return lifecycle.RunResult{Outcome: outcome, Evidence: untouched}, nil
	}}
	capability := New(api.CephCluster, runner).WithProofs(dependencyProofs{})
	observed, err := capability.ObserveRemoval(context.Background(), tiebreakerExecution(t, r))
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the removal check of a tiebreaker the apply never claimed %+v %+v", observed, diagnostics.Of(err))
	}
	result, err := capability.Destroy(context.Background(), tiebreakerExecution(t, r))
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.runs) != 2 || runner.runs[1].Operation != "destroy" {
		t.Fatalf("destroy %+v %+v after %d runs", result, diagnostics.Of(err), len(runner.runs))
	}
	if effect, err := EvaluateRetirement(result.Evidence, r, true); err != nil || effect != reconciliation.EffectCompleted {
		t.Fatalf("retirement %s %s %v", result.Evidence, effect, err)
	}
	runner = &tiebreakerRunner{answer: func(lifecycle.RunRequest) (lifecycle.RunResult, error) {
		return lifecycle.RunResult{Outcome: "changed", Evidence: untouched}, nil
	}}
	if result, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).Destroy(context.Background(), tiebreakerExecution(t, r)); err == nil || result.Evidence != nil {
		t.Fatalf("a changed removal that ran no attempt retired: %+v", result)
	}
}

// The kept teardown runs over every frozen host, the provided tiebreaker
// included, and discards Bootwright's records there; the retirement leaves
// them on the operator's host. Each removal states the fate its run gives
// them, never both kept and removed.
func TestTheTiebreakersRecordsLeaveWithAKeptTeardownAndStayWithARetirement(t *testing.T) {
	r := providedStretchRequest(t)
	block := tiebreakerExecution(t, r).Block
	capability := New(api.CephCluster, nil)
	retired, err := capability.Removal(context.Background(), block)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	kept, err := capability.KeptHostsRemoval(context.Background(), block)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for name, test := range map[string]struct {
		removal lifecycle.Removal
		want    reconciliation.Disposition
	}{
		"retired": {retired, reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}},
		"kept":    {kept, reconciliation.Disposition{Kind: reconciliation.DispositionRemoved}},
	} {
		var records []reconciliation.LocatedEffect
		for _, effect := range test.removal.Effects {
			if strings.Contains(effect.Object, "Bootwright's own Ceph records") {
				records = append(records, effect)
			}
		}
		if len(records) != 1 || records[0].Location != reconciliation.RootOf("tie") || !records[0].Disposition.Equal(test.want) {
			t.Errorf("the %s removal states the tiebreaker's records as %v, want them %+v", name, records, test.want)
		}
	}
	if !slices.ContainsFunc(kept.Impacts, func(impact string) bool {
		return strings.Contains(impact, "Bootwright's cluster records from Machine/tie")
	}) {
		t.Errorf("the kept removal %v no longer discards the tiebreaker's records", kept.Impacts)
	}
}

// An abandoned provided tiebreaker makes no tiebreaker call on removal or
// observation, and the cluster retires with a record that has no tiebreaker
// member while it still names every host it retired with.
func TestAnAbandonedTiebreakerLeavesNoTiebreakerMemberAndTheDataHostsRetire(t *testing.T) {
	r := providedStretchRequest(t)
	runner := &tiebreakerRunner{evidence: removedTiebreaker(r, true, true)}
	e := tiebreakerExecution(t, r)
	e.Relaxations = map[string][]string{"tie": {lifecycle.Abandon}}
	freezeRelaxed(&e, "tie", lifecycle.Abandon)
	capability := New(api.CephCluster, runner).WithProofs(dependencyProofs{})
	result, err := capability.Destroy(context.Background(), e)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.runs) != 0 {
		t.Fatalf("destroy %+v %v, runs %d", result, diagnostics.Of(err), len(runner.runs))
	}
	var recorded Retirement
	if err := json.Unmarshal(result.Evidence, &recorded); err != nil || recorded.Tiebreaker != nil || !slices.Equal(recorded.RetiredWith, requestMachines(r)) {
		t.Fatalf("retirement %s (%v)", result.Evidence, err)
	}
	observed, err := capability.ObserveRemoval(context.Background(), e)
	if err != nil || observed.Effect != reconciliation.EffectCompleted || len(runner.runs) != 0 {
		t.Fatalf("observation %+v %v, runs %d", observed, diagnostics.Of(err), len(runner.runs))
	}
}

// The cluster block decides the tiebreaker's abandonment from its own frozen
// part: a plan-wide abandon its step never froze still reads the tiebreaker.
func TestAPlanWideAbandonTheClusterStepNeverFrozeStillReadsTheTiebreaker(t *testing.T) {
	r := providedStretchRequest(t)
	runner := &tiebreakerRunner{evidence: removedTiebreaker(r, true, true)}
	e := tiebreakerExecution(t, r)
	e.Relaxations = map[string][]string{"tie": {lifecycle.Abandon}}
	if _, err := New(api.CephCluster, runner).WithProofs(dependencyProofs{}).ObserveRemoval(context.Background(), e); len(runner.runs) == 0 {
		t.Fatalf("an unfrozen abandonment skipped the tiebreaker read (%v)", diagnostics.Of(err))
	}
}

// The cluster block offers abandonment only for its provided tiebreaker; each
// installed data host is a part that guards others and offers nothing.
func TestACephDataHostLocusGuardsOthers(t *testing.T) {
	r := providedStretchRequest(t)
	block := tiebreakerExecution(t, r).Block
	capability := New(api.CephCluster, nil)
	loci := capability.Loci(block)
	installed := installedMachines(r)
	if len(loci) != len(installed)+1 || loci[0].Machine != "tie" || loci[0].GuardsOthers || !slices.Equal(loci[0].Methods, []string{lifecycle.Abandon}) {
		t.Fatalf("loci %+v", loci)
	}
	for _, locus := range loci[1:] {
		if !locus.GuardsOthers || len(locus.Methods) != 0 || !slices.Contains(installed, locus.Machine) {
			t.Fatalf("a data host part %+v does not guard others or offers a relaxation", locus)
		}
		if _, err := capability.Relax(context.Background(), block, lifecycle.Abandon, locus.Machine); err == nil {
			t.Fatalf("the data host %s was abandoned", locus.Machine)
		}
	}
	if len(capability.Loci(executionFor(t, coreRequest()).Block)) != len(installedMachines(coreRequest())) {
		t.Fatal("a cluster with no provided tiebreaker offers an abandonable part")
	}
}

// The removal of a cluster whose tiebreaker is abandoned takes nothing back
// from it: no teardown line, no manager round the abandonment makes useless,
// and its monitor left for the engine to name kept for the abandonment.
func TestAnAbandonedTiebreakersRemovalTakesNothingBackFromIt(t *testing.T) {
	r := providedStretchRequest(t)
	block := tiebreakerExecution(t, r).Block
	relaxed, err := New(api.CephCluster, nil).Relax(context.Background(), block, lifecycle.Abandon, "tie")
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if !slices.ContainsFunc(relaxed.Effects, func(effect reconciliation.LocatedEffect) bool {
		return effect.Location == reconciliation.RootOf("tie") && effect.Object == tiebreakerMonitor(r) && effect.Disposition.Kind == ""
	}) {
		t.Errorf("the abandoned removal does not leave the tiebreaker monitor to the engine: %v", relaxed.Effects)
	}
	for _, effect := range relaxed.Effects {
		if effect.Location == reconciliation.RootOf("tie") && effect.Disposition.Kind == reconciliation.DispositionRemoved {
			t.Errorf("the abandoned removal claims %s removed", effect.Line())
		}
	}
	for _, impact := range relaxed.Impacts {
		if strings.Contains(impact, "remove every part of the footprint") || !retiresManagersOf(r, true, nil) && strings.HasPrefix(impact, "power on ") {
			t.Errorf("the abandoned removal still states %q", impact)
		}
	}
}

func freezeRelaxed(e *lifecycle.Execution, machine, method string) {
	if e.Block.Inverse == nil {
		e.Block.Inverse = &reconciliation.Inverse{}
	}
	e.Block.Inverse.Relaxed = append(e.Block.Inverse.Relaxed, reconciliation.RelaxedLocus{Machine: machine, Method: method})
}
