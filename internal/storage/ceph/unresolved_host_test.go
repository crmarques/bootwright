package ceph

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestHostUnresolvedExplainsEachReadingDistinctly(t *testing.T) {
	e, r, _ := hostExecution(t, "node-3")
	capability := NewHost(nil)
	evidence := func(change func(*HostEvidence)) json.RawMessage { return preparedEvidence(t, e, r, change) }
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"no evidence": {data: nil, cause: lifecycle.UnknownUnanswered, subject: []string{"Ceph host node-3 of example", "Machine node-3"}, reason: []string{"nothing answered its read"}},
		"undecodable": {data: json.RawMessage(`[`), cause: lifecycle.UnknownUndecodable, subject: []string{"Ceph host node-3 of example"}, reason: []string{"could not be read"}},
		"another request": {data: evidence(func(v *HostEvidence) { v.Request = strings.Repeat("0", 64) }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph host node-3 of example"}, reason: []string{"another request"}},
		"another owner": {data: evidence(func(v *HostEvidence) { v.Owner = "apply-other" }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph host node-3 of example", "Machine node-3"}, reason: []string{"held by an owner other than this block", "apply-other"}},
		"another FSID": {data: evidence(func(v *HostEvidence) { v.FSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph host node-3 of example"}, reason: []string{foreignFSID}},
		"another host": {data: evidence(func(v *HostEvidence) { v.Host = "node-1" }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph host node-3 of example"}, reason: []string{"node-1"}},
		"a released host": {data: evidence(func(v *HostEvidence) { v.Removed = true }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph host node-3 of example"}, reason: []string{"released"}},
		"an unbound cephadm": {data: evidence(func(v *HostEvidence) { v.CephadmSHA256 = "" }), cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{"Ceph host node-3 of example on Machine node-3"}, reason: []string{"is not what its apply froze", "cephadm"}},
		"a foreign label":  {data: evidence(func(v *HostEvidence) { v.Label = "system_u:object_r:user_tmp_t:s0" }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"label"}},
		"a guessed device": {data: evidence(func(v *HostEvidence) { v.Devices[0].Serial = "guessed" }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"device", "/dev/vdb"}},
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, e.Block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
	for name, change := range map[string]func(*HostEvidence){
		"prepared": nil,
		"absent": func(v *HostEvidence) {
			*v = HostEvidence{Version: v.Version, Request: v.Request, Host: v.Host, Owner: v.Owner, FSID: v.FSID, Image: v.Image}
		},
		"partial": func(v *HostEvidence) { v.Ready, v.Route = false, false },
	} {
		if got, explained := capability.Unresolved(reconciliation.Apply, e.Block, evidence(change), nil); explained {
			t.Fatalf("%s was explained as %+v", name, got)
		}
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, evidence(nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

func TestHostUnresolvedExplainsARetainedRootRemoval(t *testing.T) {
	e, r, _ := hostExecution(t, "node-1")
	capability := NewHost(nil)
	removed := HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, "example"), Image: PinnedRepository + "@" + resolvedDigest, Removed: true, NativeRemoved: true, Devices: []HostDevice{}}
	marshal := func(change func(*HostEvidence)) json.RawMessage {
		v := removed
		if change != nil {
			change(&v)
		}
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if got, explained := capability.Unresolved(reconciliation.Destroy, e.Block, marshal(nil), nil); explained {
		t.Fatalf("a proved native removal was explained as %+v", got)
	}
	reasons := map[string]string{}
	for name, test := range map[string]struct {
		change func(*HostEvidence)
		want   unresolvedCase
	}{
		"another owner": {func(v *HostEvidence) { v.Owner = "apply-other" }, unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph host node-1 of example"}}},
		"state still prepared": {func(v *HostEvidence) { v.Ready = true }, unresolvedCase{cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{"Ceph host node-1 of example on Machine node-1"}, reason: []string{"is not what its destroy froze", "prepared state"}}},
		"native state remaining": {func(v *HostEvidence) { v.NativeRemoved, v.Removed = false, false; v.Ready = true }, unresolvedCase{cause: lifecycle.UnknownDriftedFrozen,
			reason: []string{"native Ceph state"}}},
	} {
		got, explained := capability.Unresolved(reconciliation.Destroy, e.Block, marshal(test.change), nil)
		checkUnresolved(t, name, got, explained, test.want)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
}

func TestHostObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-3")
	for name, test := range map[string]struct {
		evidence json.RawMessage
		kind     lifecycle.UnknownKind
	}{
		"another request": {preparedEvidence(t, e, r, func(v *HostEvidence) { v.Request = strings.Repeat("0", 64) }), ""},
		"undecodable":     {json.RawMessage(`[`), lifecycle.UnknownUndecodable},
	} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: test.evidence}}
		observation, err := NewHost(runner).WithProofs(proofs).Observe(context.Background(), e)
		if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(test.evidence) || test.kind == "" && observation.Unknown != nil || test.kind != "" && (observation.Unknown == nil || observation.Unknown.Kind != test.kind) {
			t.Fatalf("%s: observation %+v (%v)", name, observation, err)
		}
		if _, explained := NewHost(nil).Unresolved(reconciliation.Apply, e.Block, observation.Evidence, nil); !explained {
			t.Fatalf("%s: the engine reads no reason", name)
		}
	}
}

func TestHostObserveRemovalOnAKeptMachineHandsRefusedEvidenceToTheEngine(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-3")
	e.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-3"}}
	foreign := preparedEvidence(t, e, r, func(v *HostEvidence) { v.Owner = "apply-other" })
	runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: foreign}}
	observation, err := NewHost(runner).WithProofs(proofs).ObserveRemoval(context.Background(), e)
	if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(foreign) || runner.calls != 1 {
		t.Fatalf("kept removal observation %+v (%v) after %d runs", observation, err, runner.calls)
	}
	got, explained := NewHost(nil).Unresolved(reconciliation.Destroy, e.Block, observation.Evidence, nil)
	checkUnresolved(t, "kept foreign host", got, explained, unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph host node-3 of example"}})
}

func TestHostObserveRemovalOfARetainedRootHandsRefusedEvidenceToTheEngine(t *testing.T) {
	e, r, proofs := hostExecution(t, "node-1")
	for i := range r.Cluster.Hosts {
		if r.Cluster.Hosts[i].Name == r.Host {
			r.Cluster.Hosts[i].Physical = true
			r.Cluster.Hosts[i].RetainRoot = true
			r.Cluster.Hosts[i].Devices = []Device{}
		}
	}
	raw, err := r.canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block = retirementBlock(t, e.Block.ID, e.Block.Kind, e.Block.Object, e.Block.Implementation, raw)
	e.RetiredWithHosts = true
	host, _ := r.target()
	claim := retirementBlock(t, "claim-"+host.Machine, string(api.Machine), host.Machine, "machine-baremetal-v1", []byte(`{}`))
	e.ApplyProved = append(e.ApplyProved, retirementRecord(claim, reconciliation.Apply, []byte(`{}`)))
	policy := PhysicalRetirementRequest{Version: PhysicalRetirementImplementation, Cluster: r.Cluster.Cluster, Hosts: []PhysicalRetirementHost{{Name: host.Name, Machine: host.Machine, RetainRoot: true, Devices: []Device{}, EraseTargets: []PhysicalEraseTarget{}}}}
	policyRaw, _ := policy.Canonical()
	block := retirementBlock(t, PhysicalRetirementBlockID(policy.Cluster), string(api.CephCluster), policy.Cluster, PhysicalRetirementImplementation, policyRaw)
	policyProof, _ := json.Marshal(PhysicalRetirementEvidence{Version: PhysicalRetirementImplementation, Cluster: policy.Cluster, Owner: e.ApplyOperation, FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Request: block.RequestDigest, Prepared: true, Receipts: []PhysicalRetirementReceipt{}})
	e.ApplyProved = append(e.ApplyProved, retirementRecord(block, reconciliation.Apply, policyProof))
	core := Request{Version: Version, Action: "cluster", Cluster: policy.Cluster, Hosts: r.Cluster.Hosts,
		Delegated: []DelegatedService{{Name: "crash", Hosts: []string{r.Host}}, {Name: "rgw.objects", Hosts: []string{r.Host}}}}
	coreRaw, _ := core.Canonical()
	coreBlock := retirementBlock(t, ClusterBlockID(core.Cluster), string(api.CephCluster), core.Cluster, Implementation, coreRaw)
	e.OriginalRemovalDependents = []lifecycle.BlockEvidence{retirementRecord(coreBlock, reconciliation.Apply, []byte(`{}`))}
	e.MachineStopped = func(context.Context, string) (bool, error) { return false, nil }
	foreign := HostEvidence{Version: HostEvidenceVersion, Request: e.Block.RequestDigest, Host: r.Host, Owner: "apply-other", FSID: FSIDFor(e.ApplyOperation, policy.Cluster), Image: PinnedRepository + "@" + resolvedDigest, Devices: []HostDevice{}}
	data, err := json.Marshal(foreign)
	if err != nil {
		t.Fatal(err)
	}
	runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: data}}
	observation, err := NewHost(runner).WithProofs(retainedHostProofs{proofs}).ObserveRemoval(context.Background(), e)
	if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(data) || runner.calls != 1 {
		t.Fatalf("retained removal observation %+v (%v) after %d runs", observation, err, runner.calls)
	}
	got, explained := NewHost(nil).Unresolved(reconciliation.Destroy, e.Block, observation.Evidence, nil)
	checkUnresolved(t, "retained foreign host", got, explained, unresolvedCase{cause: lifecycle.UnknownForeign, subject: []string{"Ceph host node-1 of example"}})
	e.MachineStopped = func(context.Context, string) (bool, error) { return false, errors.New("unproved power") }
	if observation, err := NewHost(runner).WithProofs(retainedHostProofs{proofs}).ObserveRemoval(context.Background(), e); err == nil || observation.Effect != reconciliation.EffectUnknown {
		t.Fatalf("an unreadable power state still returned evidence: %+v (%v)", observation, err)
	}
}
