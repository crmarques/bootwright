package clients

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheStageValidatesItsOwnEvidence(t *testing.T) {
	selected := []prerequisites.ToolDefinition{toolDefinition("helm", "v3.17.0")}
	settledTools := &fakeTools{selected: selected, complete: true, present: true}
	settled := stage(settledTools, newDnf("libvirt-client"), &fakeSetup{}, &fakeInstaller{})
	applied := planBlock(t, settled, stateOf(libvirtGraph(cluster())...), reconciliation.Apply)
	ready := func() lifecycle.Execution {
		recorder := newRecorder(&fakeArea{sealed: true})
		recorder.published[prerequisites.ToolsDigest(selected)] = true
		return recorder.execution(t, applied, hostState())
	}
	unchanged, err := settled.Apply(context.Background(), ready())
	if err != nil || unchanged.Outcome != reconciliation.OutcomeUnchanged {
		t.Fatalf("settled apply = %+v (%v)", unchanged, err)
	}
	observed, err := settled.Observe(context.Background(), ready())
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v (%v)", observed, err)
	}
	installing := stage(&fakeTools{complete: true}, newDnf(), &fakeSetup{}, &fakeInstaller{})
	installed := planBlock(t, installing, stateOf(libvirtGraph(cluster())...), reconciliation.Apply)
	changed, err := installing.Apply(context.Background(), newRecorder(&fakeArea{}).execution(t, installed, hostState()))
	if err != nil || changed.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("installing apply = %+v (%v)", changed, err)
	}
	removed := planBlock(t, settled, stateOf(libvirtGraph(cluster())...), reconciliation.Destroy)
	destroyed, err := settled.Destroy(context.Background(), newRecorder(&fakeArea{}).execution(t, removed, hostState()))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := settled.ObserveRemoval(context.Background(), lifecycle.Execution{Operation: "op-1", Attempt: 1, Resolution: 1, Block: removed})
	if err != nil || resolved.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation = %+v (%v)", resolved, err)
	}
	for name, written := range map[string]struct {
		block    reconciliation.Block
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"a settled apply":         {applied, reconciliation.Apply, unchanged.Evidence},
		"a completed observation": {applied, reconciliation.Apply, observed.Evidence},
		"an installing apply":     {installed, reconciliation.Apply, changed.Evidence},
		"a destroy":               {removed, reconciliation.Destroy, destroyed.Evidence},
		"a removal observation":   {removed, reconciliation.Destroy, resolved.Evidence},
	} {
		t.Run(name, func(t *testing.T) {
			if err := settled.ValidateEvidence(written.block, written.verb, written.evidence); err != nil {
				t.Fatalf("the stage refused evidence it writes: %v", err)
			}
		})
	}
	other := applied
	other.RequestDigest = strings.Repeat("e", 64)
	for name, refused := range map[string]struct {
		block    reconciliation.Block
		verb     reconciliation.Verb
		evidence json.RawMessage
	}{
		"undecodable":            {applied, reconciliation.Apply, json.RawMessage(`[`)},
		"an unknown member":      {applied, reconciliation.Apply, json.RawMessage(strings.Replace(string(unchanged.Evidence), "{", `{"extra":true,`, 1))},
		"another request":        {other, reconciliation.Apply, unchanged.Evidence},
		"a removal form applied": {removed, reconciliation.Apply, destroyed.Evidence},
		"an apply form removed":  {applied, reconciliation.Destroy, unchanged.Evidence},
		"no apply evidence":      {applied, reconciliation.Apply, nil},
		"no destroy evidence":    {removed, reconciliation.Destroy, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if err := settled.ValidateEvidence(refused.block, refused.verb, refused.evidence); err == nil {
				t.Fatal("evidence the stage never writes was accepted")
			}
		})
	}
}
