package ceph

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const engineGeneralReason = "its observation proved neither the effect nor its absence"

type unresolvedCase struct {
	data    json.RawMessage
	verb    reconciliation.Verb
	cause   lifecycle.UnknownKind
	subject []string
	reason  []string
}

func checkUnresolved(t *testing.T, name string, got lifecycle.Unresolved, explained bool, want unresolvedCase) {
	t.Helper()
	if !explained {
		t.Fatalf("%s: the capability explained nothing", name)
	}
	if got.Cause != want.cause || got.Reason == "" || got.Remedy == "" || got.Reason == engineGeneralReason {
		t.Fatalf("%s: explained as %+v, want cause %s", name, got, want.cause)
	}
	for _, part := range want.subject {
		if !strings.Contains(got.Subject, part) {
			t.Fatalf("%s: subject %q lacks %q", name, got.Subject, part)
		}
	}
	for _, part := range want.reason {
		if !strings.Contains(got.Reason, part) {
			t.Fatalf("%s: reason %q lacks %q", name, got.Reason, part)
		}
	}
}

func distinctReasons(t *testing.T, reasons map[string]string) {
	t.Helper()
	seen := map[string]string{}
	for name, reason := range reasons {
		if other, found := seen[reason]; found {
			t.Fatalf("%s and %s share the reason %q", name, other, reason)
		}
		seen[reason] = name
	}
}

func coreBlock(t *testing.T, r Request, kind api.Kind, object string) reconciliation.Block {
	t.Helper()
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "ceph-" + object, Kind: string(kind), Object: object, Request: data}, RequestDigest: "digest"}
}

func coreRuntime(r Request) Request {
	r.Owner = "apply-original"
	r.FSID = FSIDFor(r.Owner, r.Cluster)
	return r
}

func coreEvidence(t *testing.T, r Request, change func(*Evidence)) json.RawMessage {
	t.Helper()
	e := readyEvidence(coreRuntime(r))
	if change != nil {
		change(&e)
	}
	return evidenceBytes(t, e)
}

const foreignFSID = "6f1c0a2e-0000-5000-8000-000000000000"

func TestCoreUnresolvedForeignFSID(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	data := coreEvidence(t, r, func(e *Evidence) { e.FSID = foreignFSID })
	got, explained := New(api.CephCluster, nil).Unresolved(reconciliation.Apply, block, data, nil)
	checkUnresolved(t, "foreign FSID", got, explained, unresolvedCase{cause: lifecycle.UnknownForeign,
		subject: []string{"Ceph cluster " + foreignFSID, "Machine node-1 at 192.0.2.1"}, reason: []string{"held by an owner other than this block", "FSID"}})
}

func TestCoreUnresolvedForeignOwner(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	fsid := coreRuntime(r).FSID
	for name, change := range map[string]func(*Evidence){
		"an unowned cluster":  func(e *Evidence) { e.Owned = false },
		"an owner not named":  func(e *Evidence) { e.Owner = "" },
		"a partial unowned":   func(e *Evidence) { e.Owned, e.Ready, e.Partial = false, false, true },
		"an existing unowned": func(e *Evidence) { e.Owned, e.Ready = false, false },
	} {
		got, explained := New(api.CephCluster, nil).Unresolved(reconciliation.Apply, block, coreEvidence(t, r, change), nil)
		want := unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph cluster ", "Machine node-1 at 192.0.2.1"}}
		if name != "an owner not named" {
			want.subject = append(want.subject, fsid)
		}
		checkUnresolved(t, name, got, explained, want)
	}
}

func TestCoreUnresolvedNoMonitorQuorum(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	for name, change := range map[string]func(*Evidence){
		"no monitor answers":        func(e *Evidence) { e.Monitors, e.Health = []string{}, "HEALTH_ERR" },
		"a minority of monitors":    func(e *Evidence) { e.Monitors = []string{"node-1"} },
		"a minority and no daemons": func(e *Evidence) { e.Monitors, e.Hosts = []string{"node-1"}, []string{} },
	} {
		got, explained := New(api.CephCluster, nil).Unresolved(reconciliation.Apply, block, coreEvidence(t, r, change), nil)
		checkUnresolved(t, name, got, explained, unresolvedCase{cause: lifecycle.UnknownUnanswered,
			subject: []string{"the monitor quorum of Ceph cluster example", "Machine node-1 at 192.0.2.1"}, reason: []string{"nothing answered its read of"}})
	}
}

func TestCoreUnresolvedForeignOwnedObject(t *testing.T) {
	r := coreRequest()
	r.Action, r.Pool = "pool", &Pool{Name: "volumes"}
	block := coreBlock(t, r, api.CephPool, "volumes")
	data := coreEvidence(t, r, func(e *Evidence) {
		e.Owned, e.Resource = false, ResourceEvidence{ID: "5"}
	})
	got, explained := New(api.CephPool, nil).Unresolved(reconciliation.Apply, block, data, nil)
	checkUnresolved(t, "foreign pool", got, explained, unresolvedCase{cause: lifecycle.UnknownForeign,
		subject: []string{"Ceph pool volumes", "Machine node-1 at 192.0.2.1"}, reason: []string{"held by an owner other than this block", "resource 5"}})
	removed, explained := New(api.CephPool, nil).Unresolved(reconciliation.Destroy, block, data, nil)
	checkUnresolved(t, "foreign pool removal", removed, explained, unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph pool volumes"}})
}

func TestCoreUnresolvedEmptyOrchestratorAnswer(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	got, explained := New(api.CephCluster, nil).Unresolved(reconciliation.Apply, block, coreEvidence(t, r, func(e *Evidence) { e.Hosts = []string{} }), nil)
	checkUnresolved(t, "no hosts", got, explained, unresolvedCase{cause: lifecycle.UnknownUnanswered,
		subject: []string{"the cephadm orchestrator of Ceph cluster example", "Machine node-1 at 192.0.2.1"}, reason: []string{"listed no hosts"}})
	service := coreRequest()
	unit := gatewayUnitOf(t, delegatedCatalog(vipGateway("192.0.2.60"), nil))
	service.Action, service.Service = "service", &unit
	serviceBlock := coreBlock(t, service, api.CephCluster, "example")
	data := coreEvidence(t, service, func(e *Evidence) {
		e.Daemons = []UnitDaemon{}
		e.Endpoint = EndpointEvidence{CertificateSHA256: strings.Repeat("a", 64), Reachable: true}
	})
	got, explained = New(api.CephCluster, nil).Unresolved(reconciliation.Apply, serviceBlock, data, nil)
	checkUnresolved(t, "no daemons", got, explained, unresolvedCase{cause: lifecycle.UnknownUnanswered,
		subject: []string{"the cephadm orchestrator of Ceph cluster example"}, reason: []string{"listed no daemons"}})
	got, explained = New(api.CephCluster, nil).Unresolved(reconciliation.Apply, block, nil, nil)
	checkUnresolved(t, "no evidence", got, explained, unresolvedCase{cause: lifecycle.UnknownUnanswered,
		subject: []string{"the cephadm orchestrator of Ceph cluster example", "Machine node-1 at 192.0.2.1"}})
}

func TestCoreUnresolvedExplainsEveryOtherReadingDistinctly(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	capability := New(api.CephCluster, nil)
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"undecodable": {data: json.RawMessage(`{"request":"x"}`), cause: lifecycle.UnknownUndecodable, subject: []string{"Ceph cluster example"}, reason: []string{"could not be read"}},
		"contradictory": {data: coreEvidence(t, r, func(e *Evidence) { e.Removed = true }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph cluster example", "Machine node-1"}, reason: []string{"contradict"}},
		"a host out of scope": {data: coreEvidence(t, r, func(e *Evidence) { e.Hosts[0] = "foreign" }), cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{"Ceph cluster example on Machine node-1"}, reason: []string{"is not what its apply froze", "outside the frozen host set"}},
		"an unclean placement group": {data: coreEvidence(t, r, func(e *Evidence) { e.Readiness.PGs = PGEvidence{Total: 32, Clean: 30} }), cause: lifecycle.UnknownDriftedFrozen,
			reason: []string{"30 of 32 placement groups are clean"}},
		"another request": {data: coreEvidence(t, r, func(e *Evidence) { e.Request = "other" }), cause: lifecycle.UnknownContradictory, reason: []string{"another request than the frozen one"}},
		"a removal with daemons gone": {data: coreEvidence(t, r, func(e *Evidence) {
			e.Owned, e.Exists, e.Ready, e.Removed = true, false, false, true
			e.Monitors, e.OSDs, e.MGRActive, e.MGRStandbys = []string{}, []OSDEvidence{}, "", []string{}
		}), verb: reconciliation.Destroy, cause: lifecycle.UnknownDriftedFrozen, subject: []string{"on Machine node-1"}, reason: []string{"is not what its destroy froze", "daemon absence"}},
	} {
		verb := test.verb
		if verb == "" {
			verb = reconciliation.Apply
		}
		got, explained := capability.Unresolved(verb, block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	for name, data := range map[string]json.RawMessage{
		"orchestrator": coreEvidence(t, r, func(e *Evidence) { e.Hosts = []string{} }),
		"quorum":       coreEvidence(t, r, func(e *Evidence) { e.Monitors = []string{} }),
		"foreign":      coreEvidence(t, r, func(e *Evidence) { e.Owned = false }),
		"foreign fsid": coreEvidence(t, r, func(e *Evidence) { e.FSID = foreignFSID }),
		"no evidence":  nil,
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, block, data, nil)
		if !explained {
			t.Fatalf("%s explained nothing", name)
		}
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
}

func TestCoreUnresolvedExplainsNothingThatReadsKnown(t *testing.T) {
	r := coreRequest()
	block := coreBlock(t, r, api.CephCluster, "example")
	capability := New(api.CephCluster, nil)
	absent := func(e *Evidence) {
		e.Owned, e.Exists, e.Ready, e.Removed, e.Partial = false, false, false, false, false
		e.Monitors, e.OSDs, e.MGRActive, e.MGRStandbys = []string{}, []OSDEvidence{}, "", []string{}
	}
	partial := func(e *Evidence) { e.Ready, e.Partial = false, true }
	for name, test := range map[string]struct {
		verb   reconciliation.Verb
		change func(*Evidence)
	}{
		"a ready apply":   {reconciliation.Apply, nil},
		"a ready removal": {reconciliation.Destroy, nil},
		"an absent apply": {reconciliation.Apply, absent},
		"a partial apply": {reconciliation.Apply, partial},
	} {
		if got, explained := capability.Unresolved(test.verb, block, coreEvidence(t, r, test.change), nil); explained {
			t.Fatalf("%s was explained as %+v", name, got)
		}
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, coreEvidence(t, r, nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

func coreObservation(t *testing.T, change func(*Evidence), raw json.RawMessage) (lifecycle.Observation, json.RawMessage, error) {
	t.Helper()
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	e.Attempt, e.Resolution = 1, 1
	runtime := coreRuntime(r)
	runtime.Owner, runtime.FSID = e.ApplyOperation, FSIDFor(e.ApplyOperation, r.Cluster)
	evidence := readyEvidence(runtime)
	evidence.Request = e.Block.RequestDigest
	if change != nil {
		change(&evidence)
	}
	data := raw
	if data == nil {
		data = evidenceBytes(t, evidence)
	}
	runner := &recordingRunner{result: lifecycle.RunResult{Evidence: data, Produced: dashboardProduced(dashboardPassword)}}
	observation, err := New(api.CephCluster, runner).Observe(context.Background(), e)
	return observation, data, err
}

func TestCoreObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	for name, change := range map[string]func(*Evidence){
		"a foreign FSID": func(e *Evidence) { e.FSID = foreignFSID },
		"no quorum":      func(e *Evidence) { e.Monitors = []string{} },
		"a foreign owner": func(e *Evidence) {
			e.Owned = false
		},
	} {
		observation, data, err := coreObservation(t, change, nil)
		if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(data) || len(observation.Produced) != 0 || observation.Unknown != nil {
			t.Fatalf("%s: observation %+v (%v)", name, observation, err)
		}
	}
	observation, data, err := coreObservation(t, nil, json.RawMessage(`{"request":"x"}`))
	if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(data) || observation.Unknown == nil || observation.Unknown.Kind != lifecycle.UnknownUndecodable {
		t.Fatalf("undecodable evidence: observation %+v (%v)", observation, err)
	}
	if observation, _, err := coreObservation(t, nil, nil); err != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("a ready observation read %+v (%v)", observation, err)
	}
}

func TestACoreRemovalNamesForeignEvidenceAndNeverObservesNatively(t *testing.T) {
	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	runtime := coreRuntime(r)
	runtime.Owner, runtime.FSID = e.ApplyOperation, FSIDFor(e.ApplyOperation, r.Cluster)
	evidence := readyEvidence(runtime)
	evidence.Request, evidence.FSID = e.Block.RequestDigest, foreignFSID
	data := evidenceBytes(t, evidence)
	observation, err := New(api.CephCluster, &recordingRunner{result: lifecycle.RunResult{Evidence: data}}).ObserveRemoval(context.Background(), e)
	if d := diagnostics.Of(err); observation.Effect != reconciliation.EffectUnknown || len(observation.Evidence) != 0 || len(d) != 1 || d[0].Code != cephHostsSurvive.Code {
		t.Fatalf("a removal observation of a cluster whose hosts survive read %+v (%v)", observation, err)
	}
	got, explained := New(api.CephCluster, nil).Unresolved(reconciliation.Destroy, e.Block, data, nil)
	checkUnresolved(t, "foreign removal", got, explained, unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph cluster " + foreignFSID}})
}

// TestStatusShowsTheCephReasonForEachUnknownCluster pins, as status prints them
// beside an unknown block, the reason and remedy the core capability gives a
// foreign FSID, no monitor quorum, a foreign owned pool and an orchestrator
// that listed no hosts.
func TestStatusShowsTheCephReasonForEachUnknownCluster(t *testing.T) {
	cluster := coreRequest()
	pool := coreRequest()
	pool.Action, pool.Pool = "pool", &Pool{Name: "volumes"}
	var out strings.Builder
	for _, fixture := range []struct {
		request Request
		kind    api.Kind
		object  string
		change  func(*Evidence)
	}{
		{cluster, api.CephCluster, "example", func(e *Evidence) { e.FSID = foreignFSID }},
		{cluster, api.CephCluster, "example", func(e *Evidence) { e.Monitors, e.Health = []string{}, "HEALTH_ERR" }},
		{pool, api.CephPool, "volumes", func(e *Evidence) { e.Owned, e.Resource = false, ResourceEvidence{ID: "5"} }},
		{cluster, api.CephCluster, "example", func(e *Evidence) { e.Hosts = []string{} }},
	} {
		block := coreBlock(t, fixture.request, fixture.kind, fixture.object)
		got, explained := New(fixture.kind, nil).Unresolved(reconciliation.Apply, block, coreEvidence(t, fixture.request, fixture.change), nil)
		if !explained {
			t.Fatalf("%s: nothing explained", block.ID)
		}
		out.WriteString("Unresolved " + block.ID + "\n  Reason  " + got.Reason + "\n  Remedy  " + got.Remedy + "\n")
	}
	matchesTextGolden(t, "status-unresolved", []byte(out.String()))
}
