package agentinstall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/material"
)

type verbEvidence struct {
	verb     reconciliation.Verb
	evidence json.RawMessage
}

func withMember(evidence json.RawMessage) json.RawMessage {
	return json.RawMessage(strings.Replace(string(evidence), "{", `{"extra":true,`, 1))
}

func TestTheBootMediaValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	execution, _ := mediaExecution(t, testDigest)
	block := execution.Block
	written := map[string]verbEvidence{}
	run := func(name string, verb reconciliation.Verb, mutate func(*MediaEvidence), call func(MediaCapability) (json.RawMessage, bool)) {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mediaEvidence(t, testDigest, mutate)}}
		evidence, ok := call(NewMedia(runner, material.AuthorizedKey))
		if !ok {
			t.Fatalf("%s did not settle", name)
		}
		written[name] = verbEvidence{verb, evidence}
	}
	applied := func(c MediaCapability) (json.RawMessage, bool) {
		result, err := c.Apply(ctx, execution)
		return result.Evidence, err == nil && result.Outcome.Settled()
	}
	destroyed := func(c MediaCapability) (json.RawMessage, bool) {
		result, err := c.Destroy(ctx, execution)
		return result.Evidence, err == nil && result.Outcome.Settled()
	}
	observed := func(want reconciliation.EffectState) func(MediaCapability) (json.RawMessage, bool) {
		return func(c MediaCapability) (json.RawMessage, bool) {
			observation, err := c.Observe(ctx, execution)
			return observation.Evidence, err == nil && observation.Effect == want
		}
	}
	removalObserved := func(want reconciliation.EffectState) func(MediaCapability) (json.RawMessage, bool) {
		return func(c MediaCapability) (json.RawMessage, bool) {
			observation, err := c.ObserveRemoval(ctx, execution)
			return observation.Evidence, err == nil && observation.Effect == want
		}
	}
	absent := func(e *MediaEvidence) { *e = MediaEvidence{Absent: true, Postcondition: true, Request: testDigest} }
	nothing := func(e *MediaEvidence) { *e = MediaEvidence{Request: testDigest} }
	partial := func(e *MediaEvidence) { e.Postcondition, e.Inputs = false, "" }
	run("apply", reconciliation.Apply, nil, applied)
	run("observed completed", reconciliation.Apply, nil, observed(reconciliation.EffectCompleted))
	run("observed no effect", reconciliation.Apply, nothing, observed(reconciliation.EffectNoEffect))
	run("observed partial", reconciliation.Apply, partial, observed(reconciliation.EffectPartial))
	run("destroy", reconciliation.Destroy, absent, destroyed)
	run("observed removal of absent", reconciliation.Destroy, absent, removalObserved(reconciliation.EffectCompleted))
	run("observed removal of nothing", reconciliation.Destroy, nothing, removalObserved(reconciliation.EffectCompleted))
	run("observed removal partial", reconciliation.Destroy, partial, removalObserved(reconciliation.EffectPartial))
	run("observed removal no effect", reconciliation.Destroy, nil, removalObserved(reconciliation.EffectNoEffect))
	media := NewMedia(nil, nil)
	for name, test := range written {
		if err := media.ValidateEvidence(block, test.verb, test.evidence); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	for name, test := range map[string]verbEvidence{
		"undecodable":     {reconciliation.Apply, json.RawMessage("[")},
		"unknown member":  {reconciliation.Apply, withMember(mediaEvidence(t, testDigest, nil))},
		"another request": {reconciliation.Apply, mediaEvidence(t, testDigest, func(e *MediaEvidence) { e.Request, e.Inputs = testDigest[:63]+"0", testDigest[:63]+"0" })},
		"another release": {reconciliation.Apply, mediaEvidence(t, testDigest, func(e *MediaEvidence) { e.Installer = "4.20.0" })},
		"absent under apply": {reconciliation.Apply, mediaEvidence(t, testDigest, func(e *MediaEvidence) {
			e.Absent = true
		})},
		"unknown member under destroy": {reconciliation.Destroy, withMember(mediaEvidence(t, testDigest, absent))},
		"another request under destroy": {reconciliation.Destroy, mediaEvidence(t, testDigest, func(e *MediaEvidence) {
			*e = MediaEvidence{Absent: true, Postcondition: true, Request: testDigest[:63] + "0"}
		})},
		"published while absent": {reconciliation.Destroy, mediaEvidence(t, testDigest, func(e *MediaEvidence) { e.Absent = true })},
		"nil under apply":        {reconciliation.Apply, nil},
		"nil under destroy":      {reconciliation.Destroy, nil},
	} {
		if err := media.ValidateEvidence(block, test.verb, test.evidence); err == nil {
			t.Fatalf("%s evidence was accepted", name)
		}
	}
}

func TestTheInstallationValidatesItsOwnEvidence(t *testing.T) {
	ctx := context.Background()
	plain, _ := installExecution(t, singleNodeCatalog(), testDigest)
	keeping, _ := installExecution(t, singleNodeCatalog(), testDigest)
	keeping.Context = testContext
	keeping.Block.Inverse = &reconciliation.Inverse{KeptHosts: []string{"sno-01"}}
	type writtenOn struct {
		block reconciliation.Block
		verbEvidence
	}
	written := map[string]writtenOn{}
	run := func(name string, execution lifecycle.Execution, verb reconciliation.Verb, mutate func(*InstallEvidence), call func(InstallCapability, lifecycle.Execution) (json.RawMessage, bool)) {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: installEvidence(t, testDigest, mutate)}}
		evidence, ok := call(NewInstall(runner), execution)
		if !ok {
			t.Fatalf("%s did not settle", name)
		}
		written[name] = writtenOn{execution.Block, verbEvidence{verb, evidence}}
	}
	applied := func(c InstallCapability, execution lifecycle.Execution) (json.RawMessage, bool) {
		result, err := c.Apply(ctx, execution)
		lifecycle.ClearProduced(result.Produced)
		return result.Evidence, err == nil && result.Outcome.Settled()
	}
	destroyed := func(c InstallCapability, execution lifecycle.Execution) (json.RawMessage, bool) {
		result, err := c.Destroy(ctx, execution)
		return result.Evidence, err == nil && result.Outcome.Settled()
	}
	observed := func(want reconciliation.EffectState) func(InstallCapability, lifecycle.Execution) (json.RawMessage, bool) {
		return func(c InstallCapability, execution lifecycle.Execution) (json.RawMessage, bool) {
			observation, err := c.Observe(ctx, execution)
			lifecycle.ClearProduced(observation.Produced)
			return observation.Evidence, err == nil && observation.Effect == want
		}
	}
	removalObserved := func(want reconciliation.EffectState) func(InstallCapability, lifecycle.Execution) (json.RawMessage, bool) {
		return func(c InstallCapability, execution lifecycle.Execution) (json.RawMessage, bool) {
			observation, err := c.ObserveRemoval(ctx, execution)
			return observation.Evidence, err == nil && observation.Effect == want
		}
	}
	released := func(e *InstallEvidence) { e.Absent, e.Postcondition, e.Media = true, true, []string{} }
	keptReleased := func(e *InstallEvidence) {
		e.Absent, e.Postcondition, e.Cluster, e.Powered = true, true, "", []string{}
		e.Media, e.OwnMedia = []string{"sno-01"}, []string{}
	}
	ownMedia := func(e *InstallEvidence) {
		e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01"}, []string{"sno-01"}
	}
	run("apply", plain, reconciliation.Apply, nil, applied)
	run("observed completed", plain, reconciliation.Apply, nil, observed(reconciliation.EffectCompleted))
	run("observed partial", plain, reconciliation.Apply, func(e *InstallEvidence) { e.Postcondition, e.Completed = false, false }, observed(reconciliation.EffectPartial))
	run("observed no effect", plain, reconciliation.Apply, func(e *InstallEvidence) {
		*e = InstallEvidence{Identity: anchorIdentity, Media: []string{}, Missing: []string{}, OwnMedia: []string{}, Powered: []string{}, Request: testDigest}
	}, observed(reconciliation.EffectNoEffect))
	run("destroy", plain, reconciliation.Destroy, released, destroyed)
	run("kept destroy", keeping, reconciliation.Destroy, keptReleased, destroyed)
	run("observed removal", plain, reconciliation.Destroy, nil, removalObserved(reconciliation.EffectCompleted))
	run("observed removal partial", plain, reconciliation.Destroy, ownMedia, removalObserved(reconciliation.EffectPartial))
	run("observed kept removal", keeping, reconciliation.Destroy, keptReleased, removalObserved(reconciliation.EffectCompleted))
	install := NewInstall(nil)
	for name, test := range written {
		if err := install.ValidateEvidence(test.block, test.verb, test.evidence); err != nil {
			t.Fatalf("%s evidence refused: %v", name, err)
		}
	}
	for name, test := range map[string]writtenOn{
		"undecodable":                   {plain.Block, verbEvidence{reconciliation.Apply, json.RawMessage("[")}},
		"unknown member":                {plain.Block, verbEvidence{reconciliation.Apply, withMember(installEvidence(t, testDigest, nil))}},
		"another request":               {plain.Block, verbEvidence{reconciliation.Apply, installEvidence(t, testDigest[:63]+"0", nil)}},
		"another release":               {plain.Block, verbEvidence{reconciliation.Apply, installEvidence(t, testDigest, func(e *InstallEvidence) { e.Release = "4.20.0" })}},
		"another cluster":               {plain.Block, verbEvidence{reconciliation.Apply, installEvidence(t, testDigest, func(e *InstallEvidence) { e.Postcondition, e.Cluster = false, foreignAnswer })}},
		"another request under destroy": {plain.Block, verbEvidence{reconciliation.Destroy, installEvidence(t, testDigest[:63]+"0", released)}},
		"own media on no media":         {plain.Block, verbEvidence{reconciliation.Destroy, installEvidence(t, testDigest, func(e *InstallEvidence) { released(e); e.OwnMedia = []string{"sno-01"} })}},
		"a Machine outside its nodes": {plain.Block, verbEvidence{reconciliation.Destroy, installEvidence(t, testDigest, func(e *InstallEvidence) {
			e.Postcondition, e.Media, e.OwnMedia = false, []string{"sno-01", "sno-02"}, []string{"sno-01"}
		})}},
		"nil under apply":   {plain.Block, verbEvidence{reconciliation.Apply, nil}},
		"nil under destroy": {plain.Block, verbEvidence{reconciliation.Destroy, nil}},
	} {
		if err := install.ValidateEvidence(test.block, test.verb, test.evidence); err == nil {
			t.Fatalf("%s evidence was accepted", name)
		}
	}
}
