package providers

import (
	"bytes"
	"maps"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestTrustOverlapAndRollout(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "tester"}).Init(ctx, "office", nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer := "ca"
	secret := func(name, kind string, g api.SecretGeneration) api.Object {
		return api.Object{Kind: api.Secret, Metadata: api.Metadata{Name: name}, Spec: &api.SecretSpec{Type: kind, Generate: &g}}
	}
	objects := []api.Object{secret(issuer, "tlsCertificate", api.SecretGeneration{Authority: new(true), CommonName: &issuer}), secret("trust", "caBundle", api.SecretGeneration{AuthorityRefs: []string{issuer}}), secret("server", "tlsCertificate", api.SecretGeneration{IssuerRef: &issuer, CommonName: new("server.example.test")})}
	if _, err = c.Generate(objects, nil, false, false); err != nil {
		t.Fatal(err)
	}
	old, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Generate(objects, []string{issuer}, true, false); err != nil {
		t.Fatal(err)
	}
	next, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Records: map[string]engine.Record{}}
	op := &engine.Operation{Plan: &plan.Plan{}, SecretVersions: map[string]string{}}
	for _, o := range objects {
		name := o.Metadata.Name
		state.Records[o.Identity()] = engine.Record{Outcome: "done", Identity: old.Current(name).ID}
		op.Plan.Steps = append(op.Plan.Steps, plan.Step{ID: o.Identity()})
		op.SecretVersions[name] = next.Current(name).ID
	}
	for _, name := range []string{"first", "second"} {
		state.Records[name] = engine.Record{Outcome: "done", Identity: name, Pins: map[string]string{"trust": old.Current("trust").ID}}
		op.Plan.Steps = append(op.Plan.Steps, plan.Step{ID: name, Needs: []string{"Secret/trust"}})
	}
	if PlanTrust(ctx, c, op, state, false) == nil {
		t.Fatal("scoped switch")
	}
	if err = PlanTrust(ctx, c, op, state, true); err != nil {
		t.Fatal(err)
	}
	if op.SecretVersions["trust"] != "overlap/"+old.Current("trust").ID+"/"+next.Current("trust").ID {
		t.Fatal("authority pin bytes changed", op.SecretVersions["trust"])
	}
	v := next.Pinned(op.SecretVersions, "trust")
	if op.SecretVersions["server"] != old.Current("server").ID || len(op.Trust["trust"].Consumers) != 2 || !bytes.Contains(v.Parts["ca.crt"], old.Current("trust").Parts["ca.crt"]) || !bytes.Contains(v.Parts["ca.crt"], next.Current("trust").Parts["ca.crt"]) {
		t.Fatal("incomplete overlap")
	}
	if err = VerifyTrust(ctx, c, op, state); err != nil {
		t.Fatal(err)
	}
	change := op.Trust["trust"]
	change.Phase = "switch"
	now := time.Now()
	proof := authorityReview{Context: c.ID, Bundle: "trust", Previous: change.Previous, Next: change.Next, Phase: "switch", Consumers: maps.Clone(change.Consumers), Checked: now, Expires: now.Add(time.Minute)}
	if !proof.matches(now, c.ID, "trust", change) {
		t.Fatal("valid receipt")
	}
	delete(proof.Consumers, "second")
	if proof.matches(now, c.ID, "trust", change) {
		t.Fatal("offline consumer")
	}
	op.Complete = true
	state.Last = op
	state.Records["Secret/trust"] = engine.Record{Identity: v.ID, Outcome: "done"}
	restored := &engine.Operation{SecretVersions: maps.Clone(op.SecretVersions)}
	for name := range restored.SecretVersions {
		restored.SecretVersions[name] = next.Current(name).ID
	}
	removed := &engine.Operation{SecretVersions: maps.Clone(restored.SecretVersions)}
	delete(removed.SecretVersions, "trust")
	if PlanTrust(ctx, c, removed, state, true) == nil {
		t.Fatal("dropped a pending trust bundle")
	}
	if err := RecoverTrust(c, restored, state); err != nil || !maps.Equal(restored.SecretVersions, op.SecretVersions) || !TrustPending(restored) {
		t.Fatal("lost overlap during recovery", err)
	}
	state.Records["second"] = engine.Record{Identity: "replaced"}
	if VerifyTrust(ctx, c, op, state) == nil {
		t.Fatal("changed identity")
	}
}
