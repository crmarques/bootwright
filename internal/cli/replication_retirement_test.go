package cli

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func relationState() *engine.State {
	record := func(id string, needs ...string) engine.Record {
		action := "configure"
		if strings.HasPrefix(id, "CephCluster/") {
			action = "install"
		}
		return engine.Record{Object: id, Action: action, Identity: "id-" + id, Outcome: "done", Creator: "op", Request: "req-" + id, Needs: needs}
	}
	state := &engine.State{Records: map[string]engine.Record{}}
	for _, side := range []string{"east", "west"} {
		cluster := record("CephCluster/" + side)
		cluster.Identity = "fsid-" + side
		state.Records[cluster.Object] = cluster
		pool := record("CephPool/"+side, cluster.Object)
		pool.Receipts = []engine.Receipt{{Kind: "CephResource", Name: pool.Object, UID: "pool-1", Basis: cluster.Identity}}
		state.Records[pool.Object] = pool
	}
	state.Records["CephReplication/mirror"] = record("CephReplication/mirror", "CephCluster/east", "CephCluster/west", "CephPool/east", "CephPool/west")
	return state
}

// Proves: CEPH-RESOURCES-39, CEPH-RESOURCES-55, CEPH-RESOURCES-57
func TestReplicationRetirementSelection(t *testing.T) {
	b := &blueprint.Admission{ResolvedBlueprint: &api.ResolvedBlueprint{}, Dependencies: &api.Dependencies{Runs: map[string]api.Run{}}}
	newCommand := func(o options) *command {
		return &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: o}
	}

	_, err := newCommand(options{kind: "CephCluster", name: "east"}).retirementSelection(b, relationState())
	if err == nil || !strings.Contains(err.Error(), "destroy.in-use") || !strings.Contains(err.Error(), "CephReplication/mirror uses CephCluster/east") {
		t.Fatalf("a cluster destroy must name the relation that uses it: %v", err)
	}

	p, err := newCommand(options{kind: "CephReplication", name: "mirror"}).retirementSelection(b, relationState())
	if err != nil || len(p.Steps) != 1 || p.Steps[0].ID != "CephReplication/mirror" || p.Steps[0].Action != "destroy" || len(p.Steps[0].RetireWith) != 0 {
		t.Fatal(p, err)
	}

	p, err = newCommand(options{all: true}).retirementSelection(b, relationState())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, s := range p.Steps {
		ids = append(ids, s.ID)
		if s.ID == "CephReplication/mirror" && (s.Action != "destroy" || len(s.RetireWith) != 0) {
			t.Fatalf("the relation is its own step, never a member of a purge: %+v", s)
		}
		if strings.HasPrefix(s.ID, "CephCluster/") && !slices.Equal(s.RetireWith, []string{"CephPool/" + strings.TrimPrefix(s.ID, "CephCluster/")}) {
			t.Fatalf("each purge keeps its own members: %+v", s)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"CephCluster/east", "CephCluster/west", "CephReplication/mirror"}) {
		t.Fatal(ids)
	}
	position := map[string]int{}
	for i, s := range p.Steps {
		position[s.ID] = i
	}
	for _, side := range []string{"CephCluster/east", "CephCluster/west"} {
		if !slices.Contains(p.Steps[position["CephReplication/mirror"]].Needs, side) || position[side] < position["CephReplication/mirror"] {
			t.Fatalf("the withdrawal must be listed before the purge of %s: %v", side, p.Steps)
		}
	}
}
