package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// keptRootWalk walks physical-3-nodes-ceph edited so that the named Machines keep their root, applied whole; the walk answers
// each kept-root host cleanup with a native-absence receipt and each waived erase with its withdrawal.
func keptRootWalk(t *testing.T, name string, edits []exampleEdit) *walkEngine {
	t.Helper()
	root := t.TempDir()
	copySources(t, exampleDirectory(t, "physical-3-nodes-ceph"), root)
	for _, edit := range edits {
		path := filepath.Join(root, edit.file)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(data), edit.old) != 1 {
			t.Fatalf("%s holds %q %d times, want once", edit.file, edit.old, strings.Count(string(data), edit.old))
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), edit.old, edit.new, 1)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{root})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	engine := newWalkEngine(t, name, sources, []string{root})
	engine.applyWhole()
	runner := engine.runner
	runner.mutex.Lock()
	runner.fault = func(request lifecycle.RunRequest) (lifecycle.RunResult, error, bool) {
		block, found := runner.block(request.Block)
		if found && request.Operation == "destroy" && block.Implementation == physicalerase.EraseImplementation && request.MaterialValues["relaxationBase64"] != "" {
			evidence, err := json.Marshal(physicalerase.EraseEvidence{Version: physicalerase.EraseImplementation, Request: block.RequestDigest, Prepared: true, Removed: true, Retained: true})
			return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, err, true
		}
		if !found || request.Operation != "destroy" || block.Implementation != ceph.HostImplementation {
			return lifecycle.RunResult{}, nil, false
		}
		execution := lifecycle.Execution{ApplyOperation: runner.apply, Block: block, ApplyProved: runner.applyProved(block)}
		fields := runner.absence(runner.rows[block.Kind+"/"+block.Implementation], execution, request.Digest)
		var proof map[string]any
		if err := json.Unmarshal(fields, &proof); err != nil {
			t.Error(err)
		}
		proof["nativeRemoved"] = true
		evidence, err := json.Marshal(proof)
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeChanged, Evidence: evidence}, err, true
	}
	runner.mutex.Unlock()
	return engine
}

// A kept-root Ceph host step, declared or waived, starts its Machine through the registered power path for its FSID cleanup and
// stops it again through the same path, so the destroy that ran it completes without warning that it left that Machine running.
func TestAKeptRootHostCleanupLeavesNoMachineRunning(t *testing.T) {
	t.Parallel()
	var declared []exampleEdit
	for _, machine := range []string{"metal-01", "metal-02", "metal-03"} {
		declared = append(declared, exampleEdit{"infra/machines/" + machine + ".yaml", "      onRemoval: logicalOverwrite\n", ""})
	}
	for _, test := range []struct {
		name        string
		edits       []exampleEdit
		relaxations map[string]string
		kept        []string
	}{
		{name: "waived", relaxations: map[string]string{"metal-01": lifecycle.EraseRetain}, kept: []string{"metal-01"}},
		{name: "declared", edits: declared, kept: []string{"metal-01", "metal-02", "metal-03"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			walkSkip(t, "physical-3-nodes-ceph")
			engine := keptRootWalk(t, "kept-root-"+test.name, test.edits)
			ctx := context.Background()
			command := lifecycle.Command{Relaxations: test.relaxations}
			planned, err := engine.service.Plan(ctx, lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy, Command: command})
			if err != nil {
				t.Fatalf("the destroy preview refuses: %+v", diagnostics.Of(err))
			}
			engine.stopMachines(planned.PowerOff)
			result, err := engine.service.Destroy(ctx, lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations, Command: command})
			log := engine.runner.drained()
			if err != nil || result == nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the destroy ends %+v", diagnostics.Of(err))
			}
			cleaned := 0
			for _, entry := range log {
				if walkRan(entry, "destroy") && strings.HasPrefix(entry.sent.Block, "ceph-host-") {
					cleaned++
				}
			}
			if cleaned != len(test.kept) {
				t.Fatalf("the destroy ran %d kept-root host cleanups, want %d", cleaned, len(test.kept))
			}
			for _, machine := range test.kept {
				if !engine.runner.stopped["machine-"+machine] {
					t.Fatalf("the destroy left Machine/%s running", machine)
				}
			}
			if slices.ContainsFunc(result.Warnings, func(warning diagnostics.Diagnostic) bool { return warning.Code == "destroy.machines-left-running" }) {
				t.Fatalf("a destroy whose kept-root host steps stopped their own Machines warns they were left running: %+v", result.Warnings)
			}
		})
	}
}

// A physical Ceph cluster that erases metal-01's root beside the roots metal-02 and metal-03 keep does not retire with its hosts,
// waiver or not: its destroy refuses ceph.hosts-survive before any removal, naming the kept and the erased roots and the
// declarations that would let it retire.
func TestAMixedRootCephDestroyRefusesNamingItsRoots(t *testing.T) {
	t.Parallel()
	walkSkip(t, "physical-3-nodes-ceph")
	edits := []exampleEdit{{"infra/machines/metal-02.yaml", "      onRemoval: logicalOverwrite\n", ""}, {"infra/machines/metal-03.yaml", "      onRemoval: logicalOverwrite\n", ""}}
	const reason = "this cluster's state stays on the roots of metal-02, metal-03, which the API keeps, while it selects the roots of metal-01 for erase, so the cluster cannot retire with its hosts"
	const remedy = "declare spec.hardware.rootDisk.onRemoval on Machine/metal-02, Machine/metal-03 so every root is erased, or remove it from Machine/metal-01 so every root is kept and each host step cleans the cluster's state off it, then apply again and repeat the destroy"
	for _, relaxations := range []map[string]string{nil, {"metal-01": lifecycle.EraseRetain}} {
		engine := keptRootWalk(t, "mixed-root", edits)
		ctx := context.Background()
		command := lifecycle.Command{Relaxations: relaxations}
		planned, err := engine.service.Plan(ctx, lifecycle.PlanRequest{ContextName: engine.name, Verb: reconciliation.Destroy, Command: command})
		if err != nil {
			t.Fatalf("under %v the destroy preview refuses: %+v", relaxations, diagnostics.Of(err))
		}
		engine.stopMachines(planned.PowerOff)
		_, err = engine.service.Destroy(ctx, lifecycle.DestroyRequest{ContextName: engine.name, SkipConfirmation: true, Unattended: true, Authorizations: planned.Authorizations, Command: command})
		reported := diagnostics.Of(err)
		if len(reported) == 0 || reported[0].Code != "ceph.hosts-survive" || !strings.Contains(reported[0].Message, "CephCluster/ceph-lab ("+reason+")") || !strings.Contains(reported[0].Remediation, remedy) {
			t.Fatalf("under %v the mixed-root destroy = %+v", relaxations, reported)
		}
		if slices.ContainsFunc(engine.runner.drained(), func(entry walkEntry) bool { return walkRan(entry, "destroy") }) {
			t.Fatalf("under %v the refused mixed-root destroy ran a removal", relaxations)
		}
	}
}
