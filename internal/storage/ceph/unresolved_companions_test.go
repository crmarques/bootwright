package ceph

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

func TestPhysicalRetirementObservationRecordsNothingThatCanStayUnknown(t *testing.T) {
	capability, execution, _, _ := physicalRetirementFixture(t)
	applied, err := capability.Observe(context.Background(), execution)
	if err != nil || applied.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the policy observation read %+v (%v)", applied, err)
	}
	removed, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("the removal observation read %+v (%v)", removed, err)
	}
	for name, data := range map[string]json.RawMessage{"no evidence": nil, "the applied policy": applied.Evidence, "the retired policy": removed.Evidence, "undecodable": json.RawMessage(`[`)} {
		for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
			if got, explained := capability.Unresolved(verb, execution.Block, data, nil); explained {
				t.Fatalf("%s of a %s was explained as %+v", name, verb, got)
			}
		}
	}
}

func replicationReady(t *testing.T, r ReplicationRequest, e lifecycle.Execution, change func(*ReplicationEvidence)) json.RawMessage {
	t.Helper()
	ready := ReplicationEvidence{Version: ReplicationEvidenceVersion, Request: e.Block.RequestDigest, Owner: e.ApplyOperation, Object: r.Object, PrimaryFSID: FSIDFor(e.ApplyOperation, r.Primary.Cluster), SecondaryFSID: FSIDFor(e.ApplyOperation, r.Secondary.Cluster),
		Owned: true, Exists: true, Ready: true, Images: []ReplicatedImageEvidence{{Name: "disk", GlobalID: FSIDFor("image", "disk"), PrimaryID: "a1", SecondaryID: "b1", Synced: true}}}
	if change != nil {
		change(&ready)
	}
	data, err := json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReplicationUnresolvedExplainsEachReadingDistinctly(t *testing.T) {
	r, e := replicationExecution(t)
	capability := NewReplication(nil)
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"no evidence": {data: nil, cause: lifecycle.UnknownUnanswered, subject: []string{"Ceph replication replica", "Machine "}, reason: []string{"nothing answered its read"}},
		"undecodable": {data: json.RawMessage(`[`), cause: lifecycle.UnknownUndecodable, subject: []string{"Ceph replication replica"}, reason: []string{"could not be read"}},
		"another request": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.Request = strings.Repeat("0", 64) }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph replication replica"}, reason: []string{"another request"}},
		"a foreign secondary FSID": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.SecondaryFSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph cluster " + foreignFSID}, reason: []string{"held by an owner other than this block", "secondary"}},
		"a foreign primary FSID": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.PrimaryFSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph cluster " + foreignFSID}, reason: []string{"primary"}},
		"a foreign pair": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.Owned, v.Ready = false, false }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph replication replica"}, reason: []string{"no ownership this block recognizes"}},
		"an unsynchronized ready pair": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.Images[0].Synced = false }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph replication replica"}, reason: []string{"contradict"}},
		"another image": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.Images[0].Name = "other" }), cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{"Ceph replication replica on Machine "}, reason: []string{"is not what its apply froze", "other"}},
		"a missing image": {data: replicationReady(t, r, e, func(v *ReplicationEvidence) { v.Images = []ReplicatedImageEvidence{} }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"0 images"}},
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, e.Block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
	for name, change := range map[string]func(*ReplicationEvidence){
		"ready":   nil,
		"partial": func(v *ReplicationEvidence) { v.Ready, v.Images[0].Synced = false, false },
		"absent": func(v *ReplicationEvidence) {
			v.Ready, v.Exists, v.Owned, v.Images[0] = false, false, false, ReplicatedImageEvidence{Name: "disk"}
		},
	} {
		if got, explained := capability.Unresolved(reconciliation.Apply, e.Block, replicationReady(t, r, e, change), nil); explained {
			t.Fatalf("%s was explained as %+v", name, got)
		}
	}
	if got, explained := capability.Unresolved(reconciliation.Destroy, e.Block, replicationReady(t, r, e, nil), nil); explained {
		t.Fatalf("a removal was explained as %+v", got)
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, replicationReady(t, r, e, nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

type provedHostKeys struct{ hostProofs }

func (provedHostKeys) HostKey([]lifecycle.BlockEvidence, string, string) (trust.HostKey, error) {
	fields := strings.Fields(string(hostPublicKey()))
	return trust.HostKey{Type: fields[0], PublicKey: fields[1]}, nil
}

func TestReplicationObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	r, e := replicationExecution(t)
	_, scopes, err := NewReplication(nil).prepare(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	e.Material = map[string]secrets.Material{}
	for _, scope := range scopes {
		for _, host := range scope.Hosts {
			e.Material[host.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("fleet-private")})
			e.Material[host.HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey()})
		}
	}
	for name, test := range map[string]struct {
		evidence json.RawMessage
		kind     lifecycle.UnknownKind
	}{
		"a foreign FSID": {replicationReady(t, r, e, func(v *ReplicationEvidence) { v.SecondaryFSID = foreignFSID }), ""},
		"undecodable":    {json.RawMessage(`[`), lifecycle.UnknownUndecodable},
	} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: test.evidence}}
		observation, err := NewReplication(runner).WithProofs(provedHostKeys{}).Observe(context.Background(), e)
		if err != nil || runner.calls != 1 || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(test.evidence) || test.kind == "" && observation.Unknown != nil || test.kind != "" && (observation.Unknown == nil || observation.Unknown.Kind != test.kind) {
			t.Fatalf("%s: observation %+v (%v) after %d runs", name, observation, err, runner.calls)
		}
	}
}

func TestSMBUnresolvedExplainsEachReadingDistinctly(t *testing.T) {
	r, e := smbShareRun(t)
	capability := NewSMB(nil)
	evidence := func(change func(*SMBEvidence)) json.RawMessage { return smbReady(t, e, r, change) }
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"no evidence": {data: nil, cause: lifecycle.UnknownUnanswered, subject: []string{"Ceph SMB resource ceph.smb.share.files.docs", "Machine node-1"}, reason: []string{"nothing answered its read"}},
		"undecodable": {data: json.RawMessage(`[`), cause: lifecycle.UnknownUndecodable, subject: []string{"Ceph SMB resource ceph.smb.share.files.docs"}, reason: []string{"could not be read"}},
		"another request": {data: evidence(func(v *SMBEvidence) { v.Request = strings.Repeat("0", 64) }), cause: lifecycle.UnknownContradictory,
			subject: []string{"Ceph SMB resource ceph.smb.share.files.docs"}, reason: []string{"another request"}},
		"another FSID": {data: evidence(func(v *SMBEvidence) { v.FSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph cluster " + foreignFSID, "Machine node-1"}, reason: []string{"held by an owner other than this block"}},
		"foreign ownership": {data: evidence(func(v *SMBEvidence) { v.Owned, v.Ready = false, false }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph SMB resource ceph.smb.share.files.docs"}, reason: []string{"no ownership this block recognizes"}},
		"ready and removed": {data: evidence(func(v *SMBEvidence) { v.Removed = true }), cause: lifecycle.UnknownContradictory, reason: []string{"contradict"}},
		"no daemon":         {data: evidence(func(v *SMBEvidence) { v.Daemons = []SMBDaemon{} }), cause: lifecycle.UnknownUnanswered, subject: []string{"the SMB daemons of Ceph SMB resource ceph.smb.share.files.docs"}, reason: []string{"listed no daemons"}},
		"another service":   {data: evidence(func(v *SMBEvidence) { v.Daemons[0].Service = "smb.other" }), cause: lifecycle.UnknownDriftedFrozen, subject: []string{"on Machine node-1"}, reason: []string{"is not what its apply froze", "daemon"}},
		"another share":     {data: evidence(func(v *SMBEvidence) { v.Resource = "ceph.smb.share.files.other" }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"ceph.smb.share.files.other"}},
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, e.Block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
	for name, change := range map[string]func(*SMBEvidence){
		"ready":   nil,
		"partial": func(v *SMBEvidence) { v.Ready, v.Partial = false, true },
		"absent":  func(v *SMBEvidence) { v.Exists, v.Ready, v.Resource, v.Daemons = false, false, "", []SMBDaemon{} },
	} {
		if got, explained := capability.Unresolved(reconciliation.Apply, e.Block, evidence(change), nil); explained {
			t.Fatalf("%s was explained as %+v", name, got)
		}
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, evidence(nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

func TestSMBObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	r, e := smbShareRun(t)
	for name, test := range map[string]struct {
		evidence json.RawMessage
		kind     lifecycle.UnknownKind
	}{
		"another owner": {smbReady(t, e, r, func(s *SMBEvidence) { s.Owner = "apply-other" }), ""},
		"another share": {smbReady(t, e, r, func(s *SMBEvidence) { s.Resource = "ceph.smb.share.files.other" }), ""},
		"undecodable":   {json.RawMessage(`[`), lifecycle.UnknownUndecodable},
	} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: test.evidence}}
		observation, err := NewSMB(runner).Observe(context.Background(), e)
		if err != nil || runner.calls != 1 || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(test.evidence) || test.kind == "" && observation.Unknown != nil || test.kind != "" && (observation.Unknown == nil || observation.Unknown.Kind != test.kind) {
			t.Fatalf("%s: observation %+v (%v) after %d runs", name, observation, err, runner.calls)
		}
		if _, explained := NewSMB(nil).Unresolved(reconciliation.Apply, e.Block, observation.Evidence, nil); !explained {
			t.Fatalf("%s: the engine reads no reason", name)
		}
	}
}

func consumerFixture(t *testing.T) (ConsumerRequest, lifecycle.Execution) {
	t.Helper()
	e := consumerExecution(t)
	e.Block.RequestDigest = strings.Repeat("c", 64)
	r, err := DecodeConsumerRequest(e.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return r, e
}

func consumerReady(t *testing.T, r ConsumerRequest, e lifecycle.Execution, change func(*ConsumerEvidence)) json.RawMessage {
	t.Helper()
	owner := e.ApplyOperation
	leaders := []string{}
	for name := range r.Monitors {
		leaders = append(leaders, name)
	}
	slices.Sort(leaders)
	principals := map[string]map[string]string{}
	for suffix, caps := range r.Principals {
		principals["client."+ConsumerPrincipalPrefix(owner, r.Name)+"-"+suffix] = caps
	}
	ready := ConsumerEvidence{Leader: leaders[0], Address: r.Monitors[leaders[0]], Entries: exportEntries(r, owner), Principals: principals, KeyType: r.KeyType, Version: ConsumerEvidenceVersion,
		Name: r.Name, Owner: owner, FSID: FSIDFor(owner, r.Cluster), Request: e.Block.RequestDigest, Ready: true}
	if change != nil {
		change(&ready)
	}
	data, err := json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConsumerUnresolvedExplainsEachReadingDistinctly(t *testing.T) {
	r, e := consumerFixture(t)
	capability := NewConsumer(nil)
	evidence := func(change func(*ConsumerEvidence)) json.RawMessage { return consumerReady(t, r, e, change) }
	subject := "Ceph consumer " + r.Name
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"no evidence": {data: nil, cause: lifecycle.UnknownUnanswered, subject: []string{subject, "Machine node-1"}, reason: []string{"nothing answered its read"}},
		"undecodable": {data: json.RawMessage(`[`), cause: lifecycle.UnknownUndecodable, subject: []string{subject}, reason: []string{"could not be read"}},
		"another request": {data: evidence(func(v *ConsumerEvidence) { v.Request = strings.Repeat("0", 64) }), cause: lifecycle.UnknownContradictory,
			subject: []string{subject}, reason: []string{"another request"}},
		"another consumer": {data: evidence(func(v *ConsumerEvidence) { v.Name = "other" }), cause: lifecycle.UnknownContradictory, subject: []string{subject}, reason: []string{"other"}},
		"another FSID": {data: evidence(func(v *ConsumerEvidence) { v.FSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph cluster " + foreignFSID, "Machine node-1"}, reason: []string{"held by an owner other than this block"}},
		"another owner": {data: evidence(func(v *ConsumerEvidence) { v.Owner = "apply-other" }), cause: lifecycle.UnknownForeign, subject: []string{"Ceph cluster "}, reason: []string{"apply-other"}},
		"another key type": {data: evidence(func(v *ConsumerEvidence) { v.KeyType = "aes256k" + v.KeyType }), cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{subject + " on Machine node-1"}, reason: []string{"is not what its apply froze", "key type"}},
		"foreign principals": {data: evidence(func(v *ConsumerEvidence) {
			v.Principals = map[string]map[string]string{"client.other": {"mon": "allow r"}}
		}), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"principals"}},
		"foreign entries": {data: evidence(func(v *ConsumerEvidence) { v.Entries = map[string]string{"other": "Secret"} }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"external details"}},
		"another monitor": {data: evidence(func(v *ConsumerEvidence) { v.Address = "198.51.100.9" }), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"monitor"}},
		"details refused after a complete reading": {data: evidence(nil), cause: lifecycle.UnknownDriftedFrozen,
			subject: []string{"the external details of Ceph consumer " + r.Name}, reason: []string{"incomplete or inconsistent"}},
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, e.Block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
	if got, explained := capability.Unresolved(reconciliation.Apply, e.Block, evidence(func(v *ConsumerEvidence) { v.Ready = false }), nil); explained {
		t.Fatalf("a partial consumer was explained as %+v", got)
	}
	if got, explained := capability.Unresolved(reconciliation.Destroy, e.Block, evidence(nil), nil); explained {
		t.Fatalf("a removal was explained as %+v", got)
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, evidence(nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

func TestConsumerObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	r, e := consumerFixture(t)
	for name, test := range map[string]struct {
		evidence json.RawMessage
		kind     lifecycle.UnknownKind
	}{
		"another owner": {consumerReady(t, r, e, func(v *ConsumerEvidence) { v.Owner = "apply-other" }), ""},
		"undecodable":   {json.RawMessage(`[`), lifecycle.UnknownUndecodable},
	} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: test.evidence, Produced: smbProduced()}}
		observation, err := NewConsumer(runner).WithProofs(hostProofs{}).Observe(context.Background(), e)
		if err != nil || runner.calls != 1 || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(test.evidence) || len(observation.Produced) != 0 ||
			test.kind == "" && observation.Unknown != nil || test.kind != "" && (observation.Unknown == nil || observation.Unknown.Kind != test.kind) {
			t.Fatalf("%s: observation %+v (%v) after %d runs", name, observation, err, runner.calls)
		}
	}
}

func TestSignOnUnresolvedExplainsTheRecordedEvidence(t *testing.T) {
	r, e := signOnRun(t, "apply-original")
	_, unit, err := NewSignOn(nil).prepare(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	capability := NewSignOn(nil)
	evidence := func(change func(*Evidence)) json.RawMessage { return signOnReady(t, e, unit, change) }
	subject := "Ceph sign-on " + r.Object + " of " + r.Cluster
	reasons := map[string]string{}
	for name, test := range map[string]unresolvedCase{
		"no evidence": {data: nil, cause: lifecycle.UnknownUnanswered, subject: []string{subject, "Machine "}, reason: []string{"nothing answered its read"}},
		"undecodable": {data: json.RawMessage(`[`), cause: lifecycle.UnknownUndecodable, subject: []string{subject}, reason: []string{"could not be read"}},
		"another FSID": {data: evidence(func(v *Evidence) { v.FSID = foreignFSID }), cause: lifecycle.UnknownForeign,
			subject: []string{"Ceph cluster " + foreignFSID}, reason: []string{"held by an owner other than this block"}},
		"foreign ownership": {data: evidence(func(v *Evidence) { v.Owned, v.Ready = false, false }), cause: lifecycle.UnknownForeign, subject: []string{subject}, reason: []string{"no ownership this block recognizes"}},
		"contradictory":     {data: evidence(func(v *Evidence) { v.Removed = true }), cause: lifecycle.UnknownContradictory, subject: []string{subject}, reason: []string{"contradict"}},
		"another request":   {data: evidence(func(v *Evidence) { v.Request = "other" }), cause: lifecycle.UnknownContradictory, subject: []string{subject}, reason: []string{"another request"}},
		"no daemons":        {data: evidence(func(v *Evidence) { v.Daemons = []UnitDaemon{} }), cause: lifecycle.UnknownUnanswered, subject: []string{"the oauth2-proxy daemons of " + subject}, reason: []string{"listed no daemons"}},
		"no endpoint":       {data: evidence(func(v *Evidence) { v.Endpoint = EndpointEvidence{} }), cause: lifecycle.UnknownUnanswered, subject: []string{"the gateway endpoint of " + subject}, reason: []string{"did not answer"}},
		"single sign-on off": {data: evidence(func(v *Evidence) { v.SSO = "" }), cause: lifecycle.UnknownDriftedFrozen, subject: []string{subject + " on Machine "},
			reason: []string{"is not what its apply froze", "single sign-on"}},
		"an untolerated health": {data: evidence(func(v *Evidence) { v.Health = "HEALTH_ERR" }), cause: lifecycle.UnknownDriftedFrozen, subject: []string{subject + " on Machine "},
			reason: []string{"is not what its apply froze", "HEALTH_ERR"}},
		"a sign-on not suspended": {data: suspensionEvidence(t, e.Block.RequestDigest, signOnPrepared, false, nil), cause: lifecycle.UnknownDriftedFrozen, reason: []string{"prepared"}},
	} {
		got, explained := capability.Unresolved(reconciliation.Apply, e.Block, test.data, nil)
		checkUnresolved(t, name, got, explained, test)
		reasons[name] = got.Reason
	}
	distinctReasons(t, reasons)
	owned, explained := capability.Unresolved(reconciliation.Apply, e.Block, evidence(func(v *Evidence) { v.SSO = "" }), []lifecycle.OwnedBlock{})
	checkUnresolved(t, "an unfinished additive apply", owned, explained, unresolvedCase{cause: lifecycle.UnknownContradictory, subject: []string{subject}, reason: []string{"did not prove its oauth2-proxy daemons"}})
	for name, change := range map[string]func(*Evidence){
		"ready":   nil,
		"partial": func(v *Evidence) { v.Ready, v.Partial = false, true },
	} {
		if got, explained := capability.Unresolved(reconciliation.Apply, e.Block, evidence(change), nil); explained {
			t.Fatalf("%s was explained as %+v", name, got)
		}
	}
	if got, explained := capability.Unresolved(reconciliation.Destroy, e.Block, evidence(nil), nil); explained {
		t.Fatalf("a removal was explained as %+v", got)
	}
	if got, explained := capability.Unresolved(reconciliation.Apply, reconciliation.Block{}, evidence(nil), nil); explained {
		t.Fatalf("a request that does not decode was explained as %+v", got)
	}
}

func TestSignOnObserveHandsRefusedEvidenceToTheEngine(t *testing.T) {
	_, e := signOnRun(t, "apply-original")
	_, unit, err := NewSignOn(nil).prepare(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		evidence json.RawMessage
		kind     lifecycle.UnknownKind
	}{
		"single sign-on off": {signOnReady(t, e, unit, func(v *Evidence) { v.SSO = "" }), ""},
		"another owner":      {signOnReady(t, e, unit, func(v *Evidence) { v.Owner = "apply-other" }), ""},
		"undecodable":        {json.RawMessage(`[`), lifecycle.UnknownUndecodable},
	} {
		runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: test.evidence}}
		observation, err := newTestSignOn(runner).Observe(context.Background(), e)
		if err != nil || runner.calls != 1 || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(test.evidence) || test.kind == "" && observation.Unknown != nil || test.kind != "" && (observation.Unknown == nil || observation.Unknown.Kind != test.kind) {
			t.Fatalf("%s: observation %+v (%v) after %d runs", name, observation, err, runner.calls)
		}
	}
	e.SignOn = lifecycle.SignOnSuspended
	refused := suspensionEvidence(t, e.Block.RequestDigest, signOnPrepared, false, nil)
	runner := &recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: refused}}
	observation, err := newTestSignOn(runner).Observe(context.Background(), e)
	if err != nil || observation.Effect != reconciliation.EffectUnknown || string(observation.Evidence) != string(refused) {
		t.Fatalf("a suspended observation of refused evidence read %+v (%v)", observation, err)
	}
}
