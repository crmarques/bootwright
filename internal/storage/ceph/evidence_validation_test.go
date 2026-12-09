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
	"github.com/crmarques/bootwright/internal/secrets"
)

type evidenceValidator interface {
	ValidateEvidence(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
}

type writtenEvidence struct {
	validator evidenceValidator
	block     reconciliation.Block
	verb      reconciliation.Verb
	evidence  json.RawMessage
}

func applied(t *testing.T, name string, v evidenceValidator, block reconciliation.Block, result lifecycle.Result, err error) writtenEvidence {
	t.Helper()
	if err != nil || !result.Outcome.Settled() {
		t.Fatalf("%s: apply %+v (%+v)", name, result, diagnostics.Of(err))
	}
	return writtenEvidence{v, block, reconciliation.Apply, result.Evidence}
}

func observed(t *testing.T, name string, v evidenceValidator, block reconciliation.Block, verb reconciliation.Verb, observation lifecycle.Observation, err error) writtenEvidence {
	t.Helper()
	if err != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("%s: observation %+v (%+v)", name, observation, diagnostics.Of(err))
	}
	return writtenEvidence{v, block, verb, observation.Evidence}
}

func destroyed(t *testing.T, name string, v evidenceValidator, block reconciliation.Block, result lifecycle.Result, err error) writtenEvidence {
	t.Helper()
	if err != nil || !result.Outcome.Settled() {
		t.Fatalf("%s: destroy %+v (%+v)", name, result, diagnostics.Of(err))
	}
	return writtenEvidence{v, block, reconciliation.Destroy, result.Evidence}
}

func writtenEvidences(t *testing.T) map[string]writtenEvidence {
	t.Helper()
	ctx := context.Background()
	out := map[string]writtenEvidence{}

	r := coreRequest()
	e := withMaterial(executionFor(t, r), r)
	e.Attempt, e.Resolution = 1, 1
	for _, host := range r.Hosts {
		e.ApplyProved = append(e.ApplyProved, originalDiskProof(t, host))
	}
	ready := readyEvidence(coreRuntime(r))
	ready.Request = e.Block.RequestDigest
	core := New(api.CephCluster, &recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidenceBytes(t, ready), Produced: dashboardProduced(dashboardPassword)}}).WithProofs(dependencyProofs{})
	result, err := core.Apply(ctx, e)
	out["core apply"] = applied(t, "core apply", core, e.Block, result, err)
	observation, _, err := coreObservation(t, nil, nil)
	out["core observe"] = observed(t, "core observe", core, e.Block, reconciliation.Apply, observation, err)

	for name, situations := range dispatchRows(t) {
		for _, situation := range []string{"kept", "retired", "physical"} {
			row := situations[situation]
			v := row.capability.(evidenceValidator)
			result, err := row.capability.Destroy(ctx, row.execution)
			out[name+" "+situation+" destroy"] = destroyed(t, name+" "+situation, v, row.execution.Block, result, err)
			observation, err := row.capability.ObserveRemoval(ctx, row.execution)
			out[name+" "+situation+" removal"] = observed(t, name+" "+situation, v, row.execution.Block, reconciliation.Destroy, observation, err)
		}
	}
	owned := coreRequest()
	owned.Owner, owned.FSID = "apply-original", FSIDFor("apply-original", owned.Cluster)
	kept := New(api.CephCluster, &keptRunner{}).WithProofs(dependencyProofs{})
	result, err = kept.Destroy(ctx, keptExecution(t, owned))
	out["core kept cluster destroy"] = destroyed(t, "core kept cluster", kept, keptExecution(t, owned).Block, result, err)
	observation, err = kept.ObserveRemoval(ctx, keptExecution(t, owned))
	out["core kept cluster removal"] = observed(t, "core kept cluster", kept, keptExecution(t, owned).Block, reconciliation.Destroy, observation, err)
	stretch := providedStretchRequest(t)
	tiebreaker := New(api.CephCluster, &tiebreakerRunner{evidence: removedTiebreaker(stretch, true, true)}).WithProofs(dependencyProofs{})
	result, err = tiebreaker.Destroy(ctx, tiebreakerExecution(t, stretch))
	out["core tiebreaker destroy"] = destroyed(t, "core tiebreaker", tiebreaker, tiebreakerExecution(t, stretch).Block, result, err)
	observation, err = tiebreaker.ObserveRemoval(ctx, tiebreakerExecution(t, stretch))
	out["core tiebreaker removal"] = observed(t, "core tiebreaker", tiebreaker, tiebreakerExecution(t, stretch).Block, reconciliation.Destroy, observation, err)
	abandoned := tiebreakerExecution(t, stretch)
	abandoned.Relaxations = map[string][]string{"tie": {lifecycle.Abandon}}
	freezeRelaxed(&abandoned, "tie", lifecycle.Abandon)
	result, err = tiebreaker.Destroy(ctx, abandoned)
	out["core abandoned tiebreaker destroy"] = destroyed(t, "core abandoned tiebreaker", tiebreaker, abandoned.Block, result, err)

	consumerRequest, consumerExecution := consumerFixture(t)
	consumerRunner := &recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: consumerReady(t, consumerRequest, consumerExecution, nil), Produced: detailsProduced(t, syntheticDetails(consumerRequest, consumerExecution.ApplyOperation))}}
	consumer := NewConsumer(consumerRunner).WithProofs(hostProofs{})
	result, err = consumer.Apply(ctx, consumerExecution)
	lifecycle.ClearProduced(result.Produced)
	out["consumer apply"] = applied(t, "consumer apply", consumer, consumerExecution.Block, result, err)
	consumerRunner.result.Produced = detailsProduced(t, syntheticDetails(consumerRequest, consumerExecution.ApplyOperation))
	observation, err = consumer.Observe(ctx, consumerExecution)
	lifecycle.ClearProduced(observation.Produced)
	out["consumer observe"] = observed(t, "consumer observe", consumer, consumerExecution.Block, reconciliation.Apply, observation, err)

	hostExecution, hostRequest, proofs := hostExecution(t, "node-2")
	host := NewHost(&recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: preparedEvidence(t, hostExecution, hostRequest, nil)}}).WithProofs(proofs)
	result, err = host.Apply(ctx, hostExecution)
	out["host apply"] = applied(t, "host apply", host, hostExecution.Block, result, err)
	observation, err = host.Observe(ctx, hostExecution)
	out["host observe"] = observed(t, "host observe", host, hostExecution.Block, reconciliation.Apply, observation, err)
	released := preparedEvidence(t, hostExecution, hostRequest, func(v *HostEvidence) {
		*v = HostEvidence{Version: v.Version, Request: v.Request, Host: v.Host, Owner: v.Owner, FSID: v.FSID, Image: v.Image, Removed: true, Devices: []HostDevice{}}
	})
	host = NewHost(&recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: released}}).WithProofs(proofs)
	result, err = host.Destroy(ctx, hostExecution)
	out["host release destroy"] = destroyed(t, "host release", host, hostExecution.Block, result, err)
	observation, err = host.ObserveRemoval(ctx, hostExecution)
	out["host release removal"] = observed(t, "host release", host, hostExecution.Block, reconciliation.Destroy, observation, err)
	keptHost := hostExecution
	keptHost.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-2"}}
	host = NewHost(&recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: released}}).WithProofs(proofs)
	result, err = host.Destroy(ctx, keptHost)
	out["host kept destroy"] = destroyed(t, "host kept", host, keptHost.Block, result, err)
	observation, err = host.ObserveRemoval(ctx, keptHost)
	out["host kept removal"] = observed(t, "host kept", host, keptHost.Block, reconciliation.Destroy, observation, err)

	policy, physicalExecution, cluster, _ := physicalRetirementFixture(t)
	result, err = policy.Apply(ctx, physicalExecution)
	out["physical apply"] = applied(t, "physical apply", policy, physicalExecution.Block, result, err)
	observation, err = policy.Observe(ctx, physicalExecution)
	out["physical observe"] = observed(t, "physical observe", policy, physicalExecution.Block, reconciliation.Apply, observation, err)
	result, err = policy.Destroy(ctx, physicalExecution)
	out["physical destroy"] = destroyed(t, "physical", policy, physicalExecution.Block, result, err)
	observation, err = policy.ObserveRemoval(ctx, physicalExecution)
	out["physical removal"] = observed(t, "physical", policy, physicalExecution.Block, reconciliation.Destroy, observation, err)
	physicalExecution.ApplyProved = append(physicalExecution.ApplyProved, retirementRecord(physicalExecution.Block, reconciliation.Apply, out["physical apply"].evidence))
	canonical, _ := cluster.Canonical()
	physicalExecution.Block = retirementBlock(t, ClusterBlockID(cluster.Cluster), string(api.CephCluster), cluster.Cluster, Implementation, canonical)
	physicalExecution.RetiredWithHosts = true
	for _, pair := range physicalExecution.RemovalProved {
		if pair.Applied.Implementation != HostImplementation {
			continue
		}
		physicalExecution.Block = pair.Applied.Block
		release := NewHost(&recordingRunner{}).WithProofs(policy.proofs)
		result, err = release.Destroy(ctx, physicalExecution)
		out["host physical "+pair.Applied.Block.ID+" destroy"] = destroyed(t, "host physical", release, pair.Applied.Block, result, err)
		observation, err = release.ObserveRemoval(ctx, physicalExecution)
		out["host physical "+pair.Applied.Block.ID+" removal"] = observed(t, "host physical", release, pair.Applied.Block, reconciliation.Destroy, observation, err)
	}

	block := imageBlock(t, "example", PinnedRepository+":"+PinnedTag)
	image := imageCapability(&recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: resolvedEvidence(t, block.RequestDigest, resolvedDigest)}})
	result, err = image.Apply(ctx, imageExecution(block))
	out["image apply"] = applied(t, "image apply", image, block, result, err)
	observation, err = image.Observe(ctx, imageExecution(block))
	out["image observe"] = observed(t, "image observe", image, block, reconciliation.Apply, observation, err)
	out["image declared removal"] = writtenEvidence{image, block, reconciliation.Destroy, nil}

	replicationRequest, replicationExecution := replicationExecution(t)
	_, scopes, err := NewReplication(nil).prepare(ctx, replicationExecution)
	if err != nil {
		t.Fatal(err)
	}
	replicationExecution.Material = map[string]secrets.Material{}
	for _, scope := range scopes {
		for _, host := range scope.Hosts {
			replicationExecution.Material[host.SSHKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("fleet-private")})
			replicationExecution.Material[host.HostKeyRef] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: hostPublicKey()})
		}
	}
	replication := NewReplication(&recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: replicationReady(t, replicationRequest, replicationExecution, nil)}}).WithProofs(provedHostKeys{})
	result, err = replication.Apply(ctx, replicationExecution)
	out["replication apply"] = applied(t, "replication apply", replication, replicationExecution.Block, result, err)
	observation, err = replication.Observe(ctx, replicationExecution)
	out["replication observe"] = observed(t, "replication observe", replication, replicationExecution.Block, reconciliation.Apply, observation, err)

	_, signOnExecution := signOnRun(t, "apply-original")
	_, unit, err := NewSignOn(nil).prepare(ctx, signOnExecution)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	signOn := newTestSignOn(&recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: signOnReady(t, signOnExecution, unit, nil)}})
	result, err = signOn.Apply(ctx, signOnExecution)
	out["sign-on apply"] = applied(t, "sign-on apply", signOn, signOnExecution.Block, result, err)
	observation, err = signOn.Observe(ctx, signOnExecution)
	out["sign-on observe"] = observed(t, "sign-on observe", signOn, signOnExecution.Block, reconciliation.Apply, observation, err)
	suspended := signOnExecution
	suspended.SignOn = lifecycle.SignOnSuspended
	signOn = NewSignOn(&recordingRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: suspensionEvidence(t, suspended.Block.RequestDigest, signOnSuspended, true, nil)}})
	observation, err = signOn.Observe(ctx, suspended)
	out["sign-on suspended observe"] = observed(t, "sign-on suspended observe", signOn, suspended.Block, reconciliation.Apply, observation, err)

	smbRequest, smbExecution := smbShareRun(t)
	smb := NewSMB(&recordingRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: smbReady(t, smbExecution, smbRequest, nil)}})
	result, err = smb.Apply(ctx, smbExecution)
	out["smb apply"] = applied(t, "smb apply", smb, smbExecution.Block, result, err)
	observation, err = smb.Observe(ctx, smbExecution)
	out["smb observe"] = observed(t, "smb observe", smb, smbExecution.Block, reconciliation.Apply, observation, err)
	return out
}

func TestEveryCephCapabilityValidatesTheEvidenceItWrites(t *testing.T) {
	for name, written := range writtenEvidences(t) {
		if err := written.validator.ValidateEvidence(written.block, written.verb, written.evidence); err != nil {
			t.Errorf("%s: its own %s evidence %s was refused: %+v", name, written.verb, written.evidence, diagnostics.Of(err))
		}
	}
}

func withMember(t *testing.T, data json.RawMessage, member string, value json.RawMessage) json.RawMessage {
	t.Helper()
	members := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &members); err != nil {
		t.Fatal(err)
	}
	members[member] = value
	changed, err := json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestEveryCephCapabilityRefusesEvidenceItNeverWrites(t *testing.T) {
	written := writtenEvidences(t)
	replaced := json.RawMessage(`"replaced"`)
	for name, tc := range map[string]struct {
		member   string
		value    json.RawMessage
		digested bool
	}{
		"core apply":                        {"version", replaced, true},
		"core retired destroy":              {"action", replaced, false},
		"core physical destroy":             {"pendingErase", json.RawMessage(`false`), false},
		"core tiebreaker destroy":           {"tiebreaker", json.RawMessage(`{"host":"tie","machine":"tie","removed":false}`), false},
		"core abandoned tiebreaker destroy": {"tiebreaker", json.RawMessage(`{"host":"tie","machine":"tie","removed":true}`), false},
		"core kept destroy":                 {"version", replaced, true},
		"core kept cluster destroy":         {"hosts", json.RawMessage(`[]`), true},
		"consumer apply":                    {"version", replaced, true},
		"consumer retired destroy":          {"action", replaced, false},
		"consumer kept destroy":             {"owner", replaced, true},
		"host apply":                        {"version", replaced, true},
		"host release destroy":              {"removed", json.RawMessage(`false`), true},
		"image apply":                       {"absent", json.RawMessage(`true`), true},
		"physical apply":                    {"retired", json.RawMessage(`true`), true},
		"physical destroy":                  {"receipts", json.RawMessage(`[]`), true},
		"replication apply":                 {"version", replaced, true},
		"replication retired destroy":       {"object", replaced, false},
		"replication kept destroy":          {"version", replaced, true},
		"sign-on apply":                     {"action", replaced, true},
		"sign-on suspended observe":         {"state", json.RawMessage(`"prepared"`), true},
		"sign-on retired destroy":           {"action", replaced, false},
		"smb apply":                         {"version", replaced, true},
		"smb retired destroy":               {"action", replaced, false},
		"smb kept destroy":                  {"version", replaced, true},
	} {
		t.Run(name, func(t *testing.T) {
			w, ok := written[name]
			if !ok {
				t.Fatal("no such written evidence")
			}
			if err := w.validator.ValidateEvidence(w.block, w.verb, w.evidence); err != nil {
				t.Fatalf("its own evidence was refused: %+v", diagnostics.Of(err))
			}
			other := w.block
			other.RequestDigest = strings.Repeat("e", 64)
			cases := map[string]struct {
				block    reconciliation.Block
				evidence json.RawMessage
			}{
				"undecodable":    {w.block, json.RawMessage(`[`)},
				"unknown member": {w.block, withMember(t, w.evidence, "unknown", json.RawMessage(`true`))},
				"closed value":   {w.block, withMember(t, w.evidence, tc.member, tc.value)},
				"no evidence":    {w.block, nil},
			}
			if tc.digested {
				cases["another request"] = struct {
					block    reconciliation.Block
					evidence json.RawMessage
				}{other, w.evidence}
			}
			for refused, c := range cases {
				if err := w.validator.ValidateEvidence(c.block, w.verb, c.evidence); err == nil {
					t.Errorf("%s evidence was accepted", refused)
				}
			}
			for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
				if verb != w.verb && w.validator.ValidateEvidence(w.block, verb, w.evidence) == nil {
					t.Errorf("its %s evidence was accepted for %s", w.verb, verb)
				}
			}
		})
	}
	image := written["image declared removal"]
	if image.validator.ValidateEvidence(image.block, reconciliation.Destroy, written["image apply"].evidence) == nil {
		t.Error("the image's declared removal accepted evidence it never writes")
	}
}

func TestTheCephDestroyValidatorsChooseTheirFormFromTheBlockNotTheEvidence(t *testing.T) {
	written := writtenEvidences(t)
	for _, name := range []string{"core", "consumer", "sign-on", "smb", "replication"} {
		for _, situation := range []string{"kept", "retired", "physical"} {
			key := name + " " + situation + " destroy"
			w, ok := written[key]
			if !ok {
				t.Fatalf("no written evidence %q", key)
			}
			if err := w.validator.ValidateEvidence(w.block, reconciliation.Destroy, w.evidence); err != nil {
				t.Fatalf("%s: its own evidence was refused: %+v", key, diagnostics.Of(err))
			}
			other := w.block
			if keptBlock(w.block) {
				other.Inverse = &reconciliation.Inverse{}
			} else {
				other.Inverse = &reconciliation.Inverse{KeptHosts: []string{"node-1"}}
			}
			if err := w.validator.ValidateEvidence(other, reconciliation.Destroy, w.evidence); err == nil {
				t.Errorf("%s: its evidence validated for a block the other removal form owns (kept=%v)", key, keptBlock(other))
			}
		}
	}
}
