package cli

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CEPH-108, CEPH-S32, MACHINES-68
func TestCephClusterOnLibvirtGuestsDestroysBeforeTheirDomains(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		nativegate.Missing(t, "helm is required to render a lab case")
	}
	out := filepath.Join(t.TempDir(), "input")
	if data, err := exec.Command("../../labs/render.sh", "lab-3-nodes-ceph", "--out-dir", out, "--set", "host.address=192.0.2.10").CombinedOutput(); err != nil {
		t.Fatalf("render: %v\n%s", err, data)
	}
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Records: map[string]engine.Record{}}
	for _, s := range applied.Steps {
		r := engine.Record{Object: s.Object, Action: s.Action, Needs: s.Needs, Request: s.Request, Creator: "apply", Identity: s.ID, Outcome: "done"}
		if s.Action == "verify" || s.Action == "declare" || s.Action == "join" {
			r.Creator = ""
		}
		if strings.HasPrefix(s.ID, "Ceph") && s.ID != "CephCluster/ceph-lab" {
			r.Receipts = []engine.Receipt{{Kind: "CephResource", Name: s.ID, UID: s.ID, Basis: "CephCluster/ceph-lab"}}
		}
		state.Records[s.ID] = r
	}
	c := &command{App: App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}}, path: "destroy", options: options{all: true}}
	p, err := c.retirementSelection(b, state)
	if err != nil {
		t.Fatal(err)
	}
	at := map[string]int{}
	for i, s := range p.Steps {
		at[s.ID] = i
	}
	cluster, ok := at["CephCluster/ceph-lab"]
	if !ok || p.Steps[cluster].Action != "destroy" || !slices.Contains(p.Steps[cluster].RetireWith, "CephPool/cephfs-data") {
		t.Fatal("the cluster is not removed with its resources", p.Steps)
	}
	for _, name := range []string{"rhel-01", "rhel-02", "rhel-03"} {
		id := "Machine/" + name
		i, ok := at[id]
		if !ok || i < cluster {
			t.Fatal("a guest would go before the cluster on it", id, p.Steps)
		}
		s := p.Steps[i]
		if s.Action != "destroy" || !slices.Equal(s.RetireWith, []string{id + "/allocate"}) {
			t.Fatal("the guest does not retire with its domain", s)
		}
		if _, alone := at[id+"/allocate"]; alone {
			t.Fatal("the domain is removed apart from its install", p.Steps)
		}
	}
	for id, i := range at {
		if strings.HasPrefix(id, "MachineProvider/") && i < at["Machine/rhel-01"] {
			t.Fatal("the provider goes before its guests", p.Steps)
		}
	}
}
