package cli

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	diffAppliedRevision  = "rev-1b7e55a0"
	diffSelectedRevision = "rev-8c41d07e"
	diffApplyID          = "op-3f9a0c12"
)

func diffPool(name, size string) *api.Object {
	object := api.NewObject(api.CephPool, name, api.Value{}, api.MapValue(
		api.FieldValue{Name: "clusterRef", Value: api.StringValue("ceph-lab")},
		api.FieldValue{Name: "role", Value: api.StringValue("rbd")},
		api.FieldValue{Name: "replicated", Value: api.MapValue(
			api.FieldValue{Name: "size", Value: api.IntegerValue(size)},
			api.FieldValue{Name: "minSize", Value: api.IntegerValue("2")},
		)},
		api.FieldValue{Name: "autoscale", Value: api.MapValue(api.FieldValue{Name: "mode", Value: api.StringValue("on")})},
	))
	return &object
}

func diffClient(name string) *api.Object {
	object := api.NewObject(api.CephClient, name, api.Value{}, api.MapValue(
		api.FieldValue{Name: "clusterRef", Value: api.StringValue("ceph-lab")},
		api.FieldValue{Name: "poolRef", Value: api.StringValue("rbd-data")},
		api.FieldValue{Name: "access", Value: api.StringValue("readWrite")},
	))
	return &object
}

func placeDiff(result *lifecycle.DiffResult) *lifecycle.DiffResult {
	paths := map[api.Kind]string{
		api.CephPool: "storage/pools.yaml", api.CephClient: "storage/clients.yaml",
		api.InfraProvider: "infra/provider.yaml", api.Machine: "machines/rhel.yaml",
	}
	for index := range result.Objects {
		object := &result.Objects[index]
		object.Path = paths[object.Kind]
		if object.Real.State != "absent" {
			object.Real.Path = paths[object.Kind]
		}
	}
	return result
}

func diffApplied(object *api.Object, realization lifecycle.RealizationStatus, plan string, blocks ...string) lifecycle.ObjectDiff {
	return lifecycle.ObjectDiff{
		Kind: object.Kind(), Name: object.Name(), Plan: plan, Blocks: blocks, Realization: realization,
		Real: lifecycle.RealSide{Source: "applied", State: "present", Object: object},
	}
}

func diffRecorded() *lifecycle.DiffResult {
	changed := diffApplied(diffPool("rbd-data", "2"), lifecycle.RealizationDone, "changed", "ceph-pool-rbd-data")
	changed.Desired = diffPool("rbd-data", "3")
	added := lifecycle.ObjectDiff{
		Kind: api.CephPool, Name: "rbd-archive", Plan: "added", Blocks: []string{"ceph-pool-rbd-archive"},
		Desired: diffPool("rbd-archive", "3"),
		Real:    lifecycle.RealSide{Source: "applied", State: "absent", Reason: "no operation of this context realized it"},
	}
	removed := diffApplied(diffClient("rbd-canary"), lifecycle.RealizationDone, "removed", "ceph-client-rbd-canary")
	unchanged := diffApplied(diffClient("rbd-reader"), lifecycle.RealizationDone, "same", "ceph-client-rbd-reader")
	unchanged.Desired = diffClient("rbd-reader")
	return placeDiff(&lifecycle.DiffResult{
		Context:   lifecycle.ContextIdentity{Name: "lab", Revision: diffSelectedRevision, Mode: "ready"},
		Operation: lifecycle.DiffOperation{ID: diffApplyID, Verb: "apply", State: "done", Apply: diffApplyID, ApplyState: "done", Revision: diffAppliedRevision, Applied: "readable"},
		Input:     "changed",
		Plan:      lifecycle.DiffPlan{State: "differs", Changed: 1, Added: 1, Removed: 1, Rebuilt: []string{}},
		Objects:   []lifecycle.ObjectDiff{added, changed, removed, unchanged},
	})
}

func diffUnknown() *lifecycle.DiffResult {
	result := diffRecorded()
	result.Input = "unchanged"
	result.Plan = lifecycle.DiffPlan{State: "same", Rebuilt: []string{}}
	result.Context.Revision = diffAppliedRevision
	unknown := lifecycle.ObjectDiff{
		Kind: api.CephClient, Name: "rbd-fenced", Plan: "same", Blocks: []string{"ceph-client-rbd-fenced"}, Realization: lifecycle.RealizationFailed,
		Desired: diffClient("rbd-fenced"),
		Real: lifecycle.RealSide{
			Source: "applied", State: "unknown",
			Reason: "its blocks read failed: ceph-client-rbd-fenced",
			Remedy: "review its durable state with bootwright status --context lab",
		},
	}
	result.Objects = []lifecycle.ObjectDiff{unknown, result.Objects[3]}
	return placeDiff(result)
}

func diffNone() *lifecycle.DiffResult {
	result := diffUnknown()
	result.Objects = result.Objects[1:]
	result.Plan.Rebuilt = []string{}
	return result
}

func diffMixed() *lifecycle.DiffResult {
	result := diffRecorded()
	unknown := diffUnknown().Objects[0]
	result.Objects = []lifecycle.ObjectDiff{result.Objects[0], result.Objects[1], result.Objects[2], unknown, result.Objects[3]}
	return result
}

func diffProvider(diskGiB string) *api.Object {
	profile := api.MapValue(
		api.FieldValue{Name: "name", Value: api.StringValue("rhel")},
		api.FieldValue{Name: "diskGiB", Value: api.IntegerValue(diskGiB)},
		api.FieldValue{Name: "dataDisks", Value: api.ListValue()},
	)
	object := api.NewObject(api.InfraProvider, "lab-libvirt", api.Value{}, api.MapValue(
		api.FieldValue{Name: "libvirt", Value: api.MapValue(api.FieldValue{Name: "machineProfiles", Value: api.ListValue(profile)})},
	))
	return &object
}

func diffMachine(name string) *api.Object {
	object := api.NewObject(api.Machine, name, api.Value{}, api.MapValue(
		api.FieldValue{Name: "hardware", Value: api.MapValue(api.FieldValue{Name: "providerRef", Value: api.StringValue("lab-libvirt")})},
	))
	return &object
}

func unobservedDiffFields(paths ...string) []lifecycle.NotComparedField {
	fields := make([]lifecycle.NotComparedField, 0, len(paths))
	for _, path := range paths {
		fields = append(fields, lifecycle.NotComparedField{Path: path, Class: lifecycle.CoverageUnobserved, Reason: "projector not built"})
	}
	return fields
}

func diffObserved() *lifecycle.DiffResult {
	provider := lifecycle.ObjectDiff{
		Kind: api.InfraProvider, Name: "lab-libvirt", Plan: "same", Blocks: []string{"substrate-host-lab-libvirt"}, Realization: lifecycle.RealizationDone,
		Desired: diffProvider("80"),
		Real: lifecycle.RealSide{Source: "observed", State: "present", Object: diffProvider("100"), NotCompared: unobservedDiffFields(
			"spec.libvirt.uri", "spec.libvirt.machineRef", "spec.libvirt.bmcEmulation", "spec.libvirt.segments",
			"spec.libvirt.machineProfiles[rhel].cpu", "spec.libvirt.machineProfiles[rhel].memoryMiB",
		), Drift: []string{"spec.libvirt.machineProfiles[rhel].diskGiB"}},
	}
	partial := lifecycle.ObjectDiff{
		Kind: api.Machine, Name: "rhel-01", Plan: "same", Blocks: []string{"machine-rhel-01"}, Realization: lifecycle.RealizationDone,
		Desired: diffMachine("rhel-01"),
		Real: lifecycle.RealSide{
			Source: "observed", State: "partial", Object: diffMachine("rhel-01"),
			NotCompared: unobservedDiffFields("spec.hardware.profileRef", "spec.hardware", "spec.os", "spec.network", "spec.access"),
			Notes: []string{
				"machine-rhel-01: part of this effect is realized as its frozen request states",
				"machine-rhel-01: domain running; its BMC reports power On",
			},
		},
	}
	unknown := lifecycle.ObjectDiff{
		Kind: api.Machine, Name: "rhel-02", Plan: "same", Blocks: []string{"machine-rhel-02"}, Realization: lifecycle.RealizationDone,
		Desired: diffMachine("rhel-02"),
		Real: lifecycle.RealSide{
			Source: "observed", State: "unknown",
			Reason: "machine-rhel-02: the hypervisor did not answer for the domain",
			Remedy: "restore what the reason names, then repeat bootwright diff --context lab --observe",
		},
	}
	applied := diffApplied(diffClient("rbd-reader"), lifecycle.RealizationDone, "same", "ceph-client-rbd-reader")
	applied.Desired = diffClient("rbd-reader")
	applied.Real.Notes = []string{"observed present; client-ceph-v1 renders no field, so the fields shown are what apply " + diffApplyID + " applied"}
	return placeDiff(&lifecycle.DiffResult{
		Context:   lifecycle.ContextIdentity{Name: "lab", Revision: diffAppliedRevision, Mode: "ready"},
		Operation: lifecycle.DiffOperation{ID: diffApplyID, Verb: "apply", State: "done", Apply: diffApplyID, ApplyState: "done", Revision: diffAppliedRevision, Applied: "readable"},
		Input:     "unchanged",
		Plan:      lifecycle.DiffPlan{State: "same", Rebuilt: []string{}},
		Observed:  true,
		Blocks:    lifecycle.DiffBlocks{Observed: 3, Unknown: 1, Unprojected: 1},
		Objects:   []lifecycle.ObjectDiff{partial, unknown, provider, applied},
	})
}

func diffRebuilt() *lifecycle.DiffResult {
	result := diffNone()
	result.Plan = lifecycle.DiffPlan{State: "differs", Changed: 1, Rebuilt: []string{"ceph-pool-rbd-data"}}
	return result
}

func diffPartial() *lifecycle.DiffResult {
	result := diffObserved()
	result.Objects = result.Objects[:1]
	result.Blocks = lifecycle.DiffBlocks{Observed: 1}
	return result
}

func diffLostRecord() *lifecycle.DiffResult {
	result := diffUnknown()
	result.Operation.State = "failed"
	result.Objects[0].Real.Reason = "its blocks read failed: ceph-client-rbd-fenced; the block record is lost"
	return result
}

func diffPaused() *lifecycle.DiffResult {
	result := diffNone()
	result.Operation.State = "paused"
	return result
}

func diffDoneWithFailedBlock() *lifecycle.DiffResult {
	result := diffUnknown()
	result.Operation.State = "done"
	return result
}

func diffFiled() *lifecycle.DiffResult {
	result := diffRecorded()
	moved := result.Objects[1]
	moved.Real.Path = "storage/archive.yaml"
	stray := diffClient("rbd-stray")
	unmanaged := lifecycle.ObjectDiff{
		Kind: api.CephClient, Name: "rbd-stray", Plan: "", Realization: "",
		Real: lifecycle.RealSide{Source: "applied", State: "present", Discovered: true, Path: "storage/clients.yaml", Object: stray},
		Path: "",
	}
	result.Objects = []lifecycle.ObjectDiff{result.Objects[0], moved, result.Objects[2], unmanaged, result.Objects[3]}
	return result
}

func diffUpdatePolicy() *lifecycle.DiffResult {
	path := []string{"spec", "description"}
	return &lifecycle.DiffResult{Context: lifecycle.ContextIdentity{Name: "lab"}, UpdatePolicy: &lifecycle.UpdatePolicy{
		Selected: diffSelectedRevision, Baseline: diffAppliedRevision, Verdict: "inert",
		Reasons: []string{},
		Rules: []lifecycle.UpdateRule{{ID: "network.description", Revision: 1, Kind: api.Network,
			Path: path, Action: "inert", Scope: "completed-apply"},
			{ID: "environment.site-description", Revision: 1, Kind: api.Environment,
				Path: []string{"spec", "sites", desiredstate.NamedMemberSegment, "description"}, Action: "inert", Scope: "completed-apply"}},
		Changes: []lifecycle.UpdateChange{
			{Side: "authored", Kind: api.Network, Object: "cluster", Path: path, Action: "replace", Rule: "network.description"},
			{Side: "effective", Kind: api.Network, Object: "cluster", Path: path, Action: "replace", Rule: "network.description"},
		},
	}}
}

func diffNoSemanticChange() *lifecycle.DiffResult {
	result := diffUpdatePolicy()
	result.UpdatePolicy.Changes = []lifecycle.UpdateChange{}
	return result
}

func inspectionHistory() *lifecycle.StatusResult {
	stamp := "2026-11-29T12:00:00Z"
	return &lifecycle.StatusResult{Context: lifecycle.ContextIdentity{Name: "lab"}, History: &lifecycle.History{
		Selected: diffSelectedRevision, Current: diffApplyID,
		InvocationHorizon: 2,
		Invocations: []lifecycle.HistoryInvocation{
			{Receipt: operationstore.JournalReceipt{Sequence: 2, Admission: operationstore.JournalAdmission{Verb: "apply", Operation: diffApplyID,
				Actor: operationstore.JournalActor{UID: 1000, Login: "operator"}, Confirmation: "interactive",
				Scope: operationstore.JournalScope{Stages: []reconciliation.Stage{reconciliation.StageAddOns}, Until: "lab.example", Clusters: []string{"lab"}}},
				Build: operationstore.Executable{Version: "v1.2.3", Commit: "0123456"}, AdmittedAt: stamp,
				Outcome: operationstore.InvocationFailed, FinishedAt: stamp}, Operations: []string{diffApplyID}},
			{Receipt: operationstore.JournalReceipt{Sequence: 3, Admission: operationstore.JournalAdmission{Verb: "prepare",
				Actor: operationstore.JournalActor{UID: 1000, Login: "operator"}, Confirmation: "unattended",
				Scope: operationstore.JournalScope{Preparation: &reconciliation.PreparationScope{Command: "machine discover", Kind: "inventory", Targets: []string{"node"}, PreparePrerequisites: true}}},
				Build: operationstore.Executable{Version: "v1.2.3", Commit: "0123456"}, AdmittedAt: stamp, Interrupted: true}, Operations: []string{}},
			{Receipt: operationstore.JournalReceipt{Sequence: 4, Admission: operationstore.JournalAdmission{Verb: "destroy",
				Actor: operationstore.JournalActor{UID: 1000, Login: "operator"}, Confirmation: "interactive",
				Authorization: []operationstore.JournalAuthorization{{Kind: "data-loss"}, {Kind: "abandon", Target: "node"}}},
				Build: operationstore.Executable{Version: "v1.2.3", Commit: "0123456"}, AdmittedAt: stamp, Outcome: operationstore.InvocationOpen}, Operations: []string{}},
		}, Selections: contexts.SelectionHistory{Used: 1, Receipts: []contexts.SelectionReceipt{
			{Sequence: 1, Revision: diffSelectedRevision, Recorded: stamp},
		}}, Operations: []lifecycle.HistoryOperation{{
			ID: diffApplyID, Verb: "apply", State: "done", Revision: diffAppliedRevision, Created: stamp, Updated: stamp,
			PlanDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Blocks: []lifecycle.HistoryBlock{{ID: "example", Position: 1, Description: "realize the example fixture", State: "done", Attempts: []operationstore.HistoryAttempt{
				{Number: 1, Invocation: 1, Phase: "observed", Outcome: "failed", Effect: "unknown", Started: stamp, Updated: stamp},
				{Number: 2, Invocation: 2, Phase: "observed", Outcome: "failed", Effect: "unknown", Started: stamp, Updated: stamp},
				{Number: 1, Resolution: 1, DuringRemoval: true, Invocation: 4, Phase: "observed", Outcome: "unchanged", Effect: "completed", Started: stamp, Updated: stamp},
			}}},
		}},
	}}
}

func inspectionHistoryLinks() *lifecycle.StatusResult {
	result := inspectionHistory()
	history := result.History
	apply := &history.Operations[0]
	apply.Build = "v1.2.3 (0123456)"
	apply.Blocks[0].Attempts[0].FailureCode = "engine.example"
	apply.Blocks[0].Attempts[0].Build = "v1.2.4 (2345678) (modified)"
	const destroy = "op-01010101010101010101010101010101"
	history.Operations = append(history.Operations, lifecycle.HistoryOperation{
		ID: destroy, Verb: reconciliation.Destroy, State: reconciliation.OperationDone, Revision: apply.Revision,
		Created: apply.Created, Updated: apply.Updated, PreviousPublished: apply.ID, Source: apply.ID,
		Replaces: "op-02020202020202020202020202020202", Build: "v1.2.4 (2345678)",
		PlanDigest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Stage:      &lifecycle.HistoryStage{Floor: reconciliation.StageClusters, Clusters: []string{"edge"}},
	})
	history.Operations = append(history.Operations, lifecycle.HistoryOperation{
		ID: "op-03030303030303030303030303030303", Verb: reconciliation.Apply, State: reconciliation.OperationDone, Revision: apply.Revision,
		Created: apply.Created, Updated: apply.Updated, PreviousPublished: destroy, Predecessor: apply.ID, Restores: destroy,
		PlanDigest: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
	})
	return result
}

func inspectionHistoryDeclared() *lifecycle.StatusResult {
	result := inspectionHistory()
	operation := &result.History.Operations[0]
	operation.State = "failed"
	operation.Blocks[0].State = "failed"
	operation.Blocks[0].Attempts[1].Outcome = "failed"
	operation.Blocks[0].Attempts[1].Effect = "unknown"
	return result
}

func diffGoldens() []cliGolden {
	return []cliGolden{
		{golden: "cli-diff-update-policy", args: "diff --update-policy", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffUpdatePolicy() }},
		{golden: "cli-diff-update-policy-json", args: "diff --update-policy --output json", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffUpdatePolicy() }},
		{golden: "cli-diff-update-policy-no-semantic-change", args: "diff --update-policy", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffNoSemanticChange() }},
		{golden: "cli-status-history", args: "status --history", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistory() }},
		{golden: "cli-status-history-json", args: "status --history --output json", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistory() }},
		{golden: "cli-status-history-links", args: "status --history", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistoryLinks() }},
		{golden: "cli-status-history-links-json", args: "status --history --output json", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistoryLinks() }},
		{golden: "cli-status-history-declared", args: "status --history", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistoryDeclared() }},
		{golden: "cli-status-history-declared-json", args: "status --history --output json", record: func(r *dispatchRecord) { r.result.lifecycleStatus = inspectionHistoryDeclared() }},
		{golden: "cli-diff-color", args: "diff --color always", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffMixed() }},
		{golden: "cli-diff-files", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffFiled() }},
		{golden: "cli-diff-files-json", args: "diff --output json", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffFiled() }},
		{golden: "cli-diff-build", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffRebuilt() }},
		{golden: "cli-diff-lost-record", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffLostRecord() }},
		{golden: "cli-diff-paused", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffPaused() }},
		{golden: "cli-diff-done-failed-block", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffDoneWithFailedBlock() }},
		{golden: "cli-diff", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffRecorded() }},
		{golden: "cli-diff-json", args: "diff --output json", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffMixed() }},
		{golden: "cli-diff-none", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffNone() }},
		{golden: "cli-diff-unknown", args: "diff", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffUnknown() }},
		{golden: "cli-diff-observe", args: "diff --observe", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffObserved() }},
		{golden: "cli-diff-observe-json", args: "diff --observe --output json", record: func(r *dispatchRecord) { r.result.lifecycleDiff = diffObserved() }},
	}
}
