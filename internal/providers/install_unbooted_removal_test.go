package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type untouchedMember struct{ calls *int }

func (m untouchedMember) Observe(context.Context, plan.Step, engine.Record) (engine.Observation, error) {
	*m.calls++
	return engine.Observation{}, engine.AwaitingInput
}

func (m untouchedMember) Act(context.Context, plan.Step, engine.Record) error {
	*m.calls++
	return engine.AwaitingInput
}

type unbootedBooks struct {
	image    bool
	booted   bool
	inserted bool
	kept     bool
	inputs   string
	receipt  string
	books    []string
	requests []object
	material []any
	values   []any
}

func (b *unbootedBooks) answer(book runner.Book, vars any) ([]byte, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(book.Path, "containercluster/"), ".yml")
	b.books = append(b.books, name)
	v := vars.(object)
	request, _ := v["bootwright_cluster_media_request"].(object)
	b.requests = append(b.requests, request)
	b.material = append(b.material, v["bootwright_cluster_media_material"])
	b.values = append(b.values, v["bootwright_cluster_media_values"])
	evidence := object{"request": v["bootwright_cluster_media_digest"]}
	switch name {
	case "media_observe":
		evidence["work"], evidence["image"], evidence["inputs"], evidence["installer"], evidence["receipt"] = b.image, b.image, "", "", "none"
		evidence["booted"], evidence["inserted"] = b.booted, b.inserted
		if b.image {
			evidence["inputs"], evidence["installer"], evidence["receipt"] = b.inputs, "4.22.22", "read"
		}
		if b.receipt != "" {
			evidence["receipt"] = b.receipt
		}
	case "media_destroy":
		b.image = b.kept
		evidence["absent"], evidence["postcondition"] = !b.kept, !b.kept
	default:
		return nil, errors.New("an unbooted removal ran " + name)
	}
	return json.Marshal(object{"Evidence": evidence})
}

func (b *unbootedBooks) Local(_ context.Context, book runner.Book, vars any) ([]byte, error) {
	return b.answer(book, vars)
}

func (b *unbootedBooks) Prepared(_ context.Context, book runner.Book, vars any, _ func([]byte) error) ([]byte, error) {
	return b.answer(book, vars)
}

func unbootedRemoval(t *testing.T, name string) (clusterInstall, *unbootedBooks, *int, *engine.State, workspace.Context) {
	t.Helper()
	active, err := (workspace.Store{Root: t.TempDir(), Account: "test"}).Init(t.Context(), "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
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
	p, err := plan.Build(b, &api.TargetSet{Kind: api.OpenShiftCluster, Names: []string{name}}, false)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRuntime(active, b, &engine.Operation{Plan: p})
	spec := rt.index["OpenShiftCluster/"+name].Spec.(*api.OpenShiftClusterSpec)
	calls := new(int)
	books := &unbootedBooks{image: true, inputs: "pin"}
	d := clusterInstall{runtime: rt, run: books, drivers: map[string]engine.Driver{}, name: name, spec: spec}
	id := "OpenShiftCluster/" + name
	state := &engine.State{Records: map[string]engine.Record{id: {Object: id, Action: "install", Request: "req", Creator: "op-apply", Attempt: 1, Outcome: "failed", ApprovedPin: "pin"}}}
	for _, n := range spec.Nodes {
		member := "Machine/" + n.MachineRef
		d.drivers[member] = untouchedMember{calls}
		state.Records[member] = engine.Record{Object: member, Request: "machine", Creator: "op-apply", Attempt: 1, Outcome: "done", Identity: "machine-" + n.MachineRef}
	}
	return d, books, calls, state, active
}

// Proves: OPENSHIFT-45, OPENSHIFT-46, OPENSHIFT-68, OPENSHIFT-S29, DESTROY-59, DESTROY-S15
func TestUnbootedInstallRemovalReadsNoMember(t *testing.T) {
	for _, c := range []struct{ cluster, delivery string }{{"ocp-east", "fetch"}, {"hub-east", "push"}} {
		ctx := t.Context()
		d, books, calls, state, active := unbootedRemoval(t, c.cluster)
		id := "OpenShiftCluster/" + c.cluster
		step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
		op := &engine.Operation{ID: "op-destroy", Command: "destroy", Scope: "cluster", Plan: &plan.Plan{Steps: []plan.Step{step}}}
		run := engine.Retirement{Operation: op, State: state, Drivers: map[string]engine.Driver{id: d}, Save: func(*engine.State) error { return nil }}
		approved, err := run.Preview(ctx)
		if err != nil || len(approved) != 1 || approved[0].Decision != "remove" {
			t.Fatal(c.cluster, approved, err, books.books)
		}
		if *calls != 0 || !slices.Equal(books.books, []string{"media_observe"}) {
			t.Fatal(c.cluster, "the preview read a member or ran a play beyond the media observation", *calls, books.books)
		}
		request := books.requests[0]
		work := "/var/lib/bootwright-hosted/" + active.Name + "/clusters/" + c.cluster
		if request["workRoot"] != work || request["deliveryKind"] != c.delivery || request["identity"].(object)["cluster"] != c.cluster {
			t.Fatal(c.cluster, request)
		}
		path := request["image"].(object)["path"].(string)
		if c.delivery == "fetch" && !strings.HasPrefix(path, "/var/lib/bootwright-hosted/"+active.Name+"/services/") || c.delivery == "push" && path != work+"/agent.iso" {
			t.Fatal(c.cluster, "image path", path)
		}
		if lent, _ := books.material[0].(map[string]string); len(lent) != 0 || books.values[0].(map[string]string)["incarnation"] != active.ID {
			t.Fatal(c.cluster, "the removal lent material or lost the incarnation", books.material[0], books.values[0])
		}
		if err = run.Execute(ctx, approved); err != nil {
			t.Fatal(c.cluster, err, books.books)
		}
		if books.image || state.Retired[id][0].Outcome != "removed" || *calls != 0 || slices.Contains(books.books, "install_destroy") {
			t.Fatal(c.cluster, "the removal left the image, touched a member or ejected", books.books, state.Retired[id])
		}
	}
}

// Proves: OPENSHIFT-68, OPENSHIFT-S29
func TestUnbootedRemovalRefusesAWorkFolderOfOtherInputs(t *testing.T) {
	d, books, _, state, _ := unbootedRemoval(t, "ocp-east")
	books.inputs = "other"
	id := "OpenShiftCluster/ocp-east"
	step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
	_, err := d.Observe(t.Context(), step, state.Records[id])
	if !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal("removed a work folder of other inputs", err)
	}
	if slices.Contains(books.books, "media_destroy") {
		t.Fatal("deleted media of other inputs", books.books)
	}
}

func carriedCode(err error) string {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if code, ok := diagnostics.Carried(e); ok {
			return code
		}
	}
	return ""
}

// Proves: OPENSHIFT-68, OPENSHIFT-S29
func TestUnbootedRemovalRefusesAWorkFolderANodeMayHaveBootedFrom(t *testing.T) {
	cases := map[string]func(*unbootedBooks){
		"boot mark":           func(b *unbootedBooks) { b.booted = true },
		"insert record":       func(b *unbootedBooks) { b.inserted = true },
		"unreadable receipt":  func(b *unbootedBooks) { b.receipt, b.inputs = "unreadable", "" },
		"unreported evidence": func(b *unbootedBooks) { b.receipt = "maybe" },
	}
	for name, change := range cases {
		d, books, calls, state, _ := unbootedRemoval(t, "ocp-east")
		change(books)
		id := "OpenShiftCluster/ocp-east"
		step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
		for _, write := range []bool{false, true} {
			_, err := d.removeUnfinished(t.Context(), step, state.Records[id], write)
			var remedy engine.Remedy
			if carriedCode(err) != "safety.unknown-state" || !errors.As(err, &remedy) || remedy.Next != "bootwright forget --context <context> --name "+id+" --dry-run" || !strings.Contains(err.Error(), "power off the cluster's node Machines") {
				t.Fatal(name, write, err)
			}
		}
		if slices.Contains(books.books, "media_destroy") || !books.image || *calls != 0 {
			t.Fatal(name, "deleted the work folder or read a member", books.books, *calls)
		}
	}
}

// Proves: OPENSHIFT-68
func TestAnUnprovedDeletionIsANamedRefusal(t *testing.T) {
	d, books, _, state, _ := unbootedRemoval(t, "ocp-east")
	books.kept = true
	id := "OpenShiftCluster/ocp-east"
	step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
	_, err := d.removeUnfinished(t.Context(), step, state.Records[id], true)
	if carriedCode(err) != "safety.unknown-state" || !strings.Contains(err.Error(), "did not prove the deletion of the published image") || errors.Is(err, installUnverified) {
		t.Fatal(err)
	}
}

// Proves: OPENSHIFT-68
func TestUnbootedRemovalOfAFolderWithoutAReceipt(t *testing.T) {
	d, books, _, state, _ := unbootedRemoval(t, "ocp-east")
	books.inputs = ""
	id := "OpenShiftCluster/ocp-east"
	step := plan.Step{ID: id, Object: id, Action: "destroy", Request: "req"}
	books.receipt = "none"
	if _, err := d.removeUnfinished(t.Context(), step, state.Records[id], true); err != nil || books.image {
		t.Fatal("a work folder cut before its receipt was not removed", err, books.books)
	}
	d, books, _, state, _ = unbootedRemoval(t, "ocp-east")
	books.inputs = ""
	if _, err := d.removeUnfinished(t.Context(), step, state.Records[id], true); !errors.Is(err, diagnostics.ErrIdentityMismatch) || !books.image {
		t.Fatal("a whole receipt that names no inputs passed for the approved ones", err)
	}
}

// Proves: OPENSHIFT-68, OPENSHIFT-S29, DESTROY-59
func TestBootedRemovalReadsTheRecordedRoot(t *testing.T) {
	size := int64(500 << 30)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "ROOT-001", SizeBytes: &size, OnInstall: "overwrite"}}
	host := goldenPortHost()
	host.proof.Context, host.proof.Machine = "ctx-test", "Machine/n1"
	host.power, host.linuxPending, host.inventoryPlanned = "Off", true, true
	n := installNode{spec: api.OpenShiftNode{MachineRef: "n1"}, machine: &api.MachineSpec{Hardware: hw}, host: "n1",
		net: nodeNetwork{Install: "192.0.2.11", Interfaces: []map[string]string{{"name": "eth0", "macAddress": "00:00:5e:00:53:01"}}}}
	r := engine.Record{Identity: host.proof.Identity()}
	job := func() installJob {
		return installJob{media: object{"deliveryKind": "fetch"}, roots: map[string]inspectedDisk{}, installParts: map[string][]byte{}, installValues: map[string]string{}}
	}
	ci := clusterInstall{runtime: &runtime{active: workspace.Context{ID: "ctx-test"}}}
	j := job()
	if _, err := ci.node(t.Context(), &j, n, 0, host, r, false); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal("an install without a boot intent must wait for the planned inventory", err)
	}
	root, _ := json.Marshal(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: size, Blank: true})
	ci.bootProof = &bootIntent{roots: map[string][]byte{"Machine/n1": root}}
	j = job()
	node, err := ci.node(t.Context(), &j, n, 0, host, r, false)
	if err != nil {
		t.Fatal("a removal with a boot intent asked for a fresh inventory", err)
	}
	if got := node["hardware"].(object)["rootDisk"].(object); got["serialNumber"] != "ROOT-001" || j.roots["Machine/n1"].WWN != "0x5000000000000001" {
		t.Fatal("the removal did not use the recorded root", got, j.roots)
	}
}
