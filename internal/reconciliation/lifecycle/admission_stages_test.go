package lifecycle

import (
	"context"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func stagedBlock(id string, stage reconciliation.Stage, kind, object string, dependencies ...string) reconciliation.Block {
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Stage: stage, Kind: kind, Object: object, Dependencies: dependencies}}
}

// A dry run lists as deferred each cluster whose starting step waits for an
// unfinished step and the machine and add-on stages it starts; a cluster
// whose steps wait for nothing is ready, and apply lists nothing.
func TestTheDryRunDefersTheStagesOnlyTheirOwnStepsProve(t *testing.T) {
	machine := stagedBlock("machine", reconciliation.StageMachines, "Machine", "node")
	waiting := stagedBlock("cluster-sno", reconciliation.StageClusters, "OpenShiftCluster", "sno", "machine")
	ready := stagedBlock("cluster-store", reconciliation.StageClusters, "CephCluster", "store")
	addon := stagedBlock("addon", reconciliation.StageAddOns, "ClusterAddon", "metallb")
	request := AdmissionRequest{Starting: []reconciliation.Block{machine, waiting, ready, addon}, DryRun: true}
	rows, err := DeferredStages().Check.Admit(context.Background(), request)
	var got []string
	for _, row := range rows {
		got = append(got, row.ID+"="+row.Status+": "+row.Summary)
	}
	want := []string{"clusters=deferred: Cluster sno waits for prerequisites in the plan",
		"machines=deferred: Prerequisites are proved during machines execution",
		"add-ons=deferred: Prerequisites are proved during add-ons execution"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("the dry run lists %q (%v), want %q", got, err, want)
	}
	if ready, waiting := StartingClusters(request); !slices.Equal(ready, []string{"store"}) || !slices.Equal(waiting, []string{"sno"}) {
		t.Fatalf("ready %v and waiting %v", ready, waiting)
	}
	request.States = map[string]reconciliation.BlockState{"machine": reconciliation.BlockDone}
	request.Starting = []reconciliation.Block{waiting}
	if rows, err := DeferredStages().Check.Admit(context.Background(), request); err != nil || len(rows) != 0 {
		t.Fatalf("a cluster whose prerequisites are done is deferred: %+v (%v)", rows, err)
	}
	request.DryRun = false
	request.Starting = []reconciliation.Block{machine, addon}
	if rows, err := DeferredStages().Check.Admit(context.Background(), request); err != nil || len(rows) != 0 {
		t.Fatalf("apply lists %+v (%v)", rows, err)
	}
}
