package artifactserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheArtifactServerValidatesItsOwnEvidence(t *testing.T) {
	material, fingerprint := issue(t, validOptions())
	call := execution(t, material)
	request, err := DecodeRequest(call.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	digest := call.Block.RequestDigest
	present, absent := presenceEvidence(request, digest, fingerprint), absenceEvidence(digest)
	runner := func(evidence []byte) *fakeRunner {
		return &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: evidence}}
	}
	applied, err := New(runner(present), fixedClock{}).Apply(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := New(runner(present), fixedClock{}).Observe(context.Background(), call)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v (%v)", observed, err)
	}
	destroyed, err := New(runner(absent), fixedClock{}).Destroy(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := New(runner(absent), fixedClock{}).ObserveRemoval(context.Background(), call)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation = %+v (%v)", removed, err)
	}
	capability := New(nil, fixedClock{})
	for name, written := range map[string]struct {
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"an apply":              {reconciliation.Apply, applied.Evidence},
		"an observation":        {reconciliation.Apply, observed.Evidence},
		"a destroy":             {reconciliation.Destroy, destroyed.Evidence},
		"a removal observation": {reconciliation.Destroy, removed.Evidence},
	} {
		t.Run(name, func(t *testing.T) {
			if err := capability.ValidateEvidence(call.Block, written.verb, written.evidence); err != nil {
				t.Fatalf("the artifact server refused evidence it writes: %v", err)
			}
		})
	}
	var split Evidence
	if err := json.Unmarshal(present, &split); err != nil {
		t.Fatal(err)
	}
	served := false
	for index := range split.Listeners {
		if split.Listeners[index].Protocol == "https" {
			split.Listeners[index].Fingerprint, served = adapterprotocol.Digest(strings.ToUpper(fingerprint)), true
		}
	}
	if !served {
		t.Fatal("the fixture serves no HTTPS listener")
	}
	malformedCertificate, err := json.Marshal(split)
	if err != nil {
		t.Fatal(err)
	}
	other := call.Block
	other.RequestDigest = strings.Repeat("e", 64)
	stopped := strings.Replace(string(present), `"unit":"active"`, `"unit":"failed"`, 1)
	for name, refused := range map[string]struct {
		block    reconciliation.Block
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"undecodable":             {call.Block, reconciliation.Apply, json.RawMessage(`[`)},
		"an unknown member":       {call.Block, reconciliation.Apply, json.RawMessage(strings.Replace(string(present), "{", `{"extra":true,`, 1))},
		"another request":         {other, reconciliation.Apply, present},
		"another removal request": {other, reconciliation.Destroy, absent},
		"another unit state":      {call.Block, reconciliation.Apply, json.RawMessage(stopped)},
		"a malformed certificate": {call.Block, reconciliation.Apply, malformedCertificate},
		"an absence applied":      {call.Block, reconciliation.Apply, absent},
		"a presence removed":      {call.Block, reconciliation.Destroy, present},
		"no apply evidence":       {call.Block, reconciliation.Apply, nil},
		"no destroy evidence":     {call.Block, reconciliation.Destroy, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if err := capability.ValidateEvidence(refused.block, refused.verb, refused.evidence); err == nil {
				t.Fatal("evidence the artifact server never writes was accepted")
			}
		})
	}
}
