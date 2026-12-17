package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Rewrite the effect goldens: ./scripts/go test ./internal/providers -run EffectGolden -update

// An acceptance id hashes the effects in this order and field content, so a
// reordered list or a changed field must show in this text.
func effectLines(effects []map[string]any) string {
	var out strings.Builder
	for i, effect := range effects {
		var line bytes.Buffer
		enc := json.NewEncoder(&line)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(effect); err != nil {
			panic(err)
		}
		fmt.Fprintf(&out, "  %d %s", i+1, line.String())
	}
	return out.String()
}

func renderEffectReview(name string, run engine.Execution, decisions []engine.Decision) (string, error) {
	effects, err := ReviewEffects(run, decisions)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "## %s\n", name)
	for _, d := range decisions {
		fmt.Fprintf(&out, "decision %s %s", d.Step, d.Decision)
		if d.Reason != "" {
			fmt.Fprintf(&out, " reason=%s", d.Reason)
		}
		if d.Note != "" {
			fmt.Fprintf(&out, " note=%q", d.Note)
		}
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "effects %d\n%s", len(effects), effectLines(effects))
	out.WriteString("\n")
	return out.String(), nil
}

func matchesEffectGolden(t *testing.T, name, text string) {
	t.Helper()
	text = strings.TrimRight(text, "\n") + "\n"
	for number, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab, which git diff --check refuses", name, number+1)
		}
	}
	path := filepath.Join("testdata", "effects", name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run ./scripts/go test ./internal/providers -run EffectGolden -update", err)
	}
	if string(want) != text {
		t.Errorf("%s differs; rerun with -update only if the consent change is intended\n--- golden\n%s--- got\n%s", path, want, text)
	}
}

func goldenClaim(machine, uuid, mac string) workspace.MachineClaim {
	return workspace.MachineClaim{Context: "ctx-00000000000000000000000000000001", Machine: machine, Endpoint: "https://bmc.example.test/redfish/v1/Systems/" + uuid[:1], UUID: uuid, Serial: "SYN-" + uuid[:1], Addresses: []string{mac}}
}

func goldenHost(machine, uuid, mac string, disks ...Drive) *physical {
	claim := goldenClaim(machine, uuid, mac)
	return &physical{proof: claim, claim: claim, power: "Off", disks: disks}
}

func overwriteHardware(root string, data ...api.DataDisk) *api.MachineHardware {
	size := int64(8192)
	return &api.MachineHardware{RootDisk: &api.RootDisk{WWN: root, SizeBytes: &size, OnInstall: "overwrite"}, DataDisks: data}
}

func goldenPlan(steps ...plan.Step) *plan.Plan { return &plan.Plan{Steps: steps} }

func goldenOperation(p *plan.Plan) *engine.Operation {
	return &engine.Operation{ID: "op-golden", Plan: p, Commits: map[string]string{"blueprint": "c0ffee"}}
}

func decide(verb string, steps ...plan.Step) []engine.Decision {
	var out []engine.Decision
	for _, s := range steps {
		out = append(out, engine.Decision{Step: s.ID, Decision: verb})
	}
	return out
}

// OpenShift on physical machines overwriting the root disk, an infra worker
// joining and a Ceph cluster initializing the data disks of its hosts.
func TestEffectGoldenPhysical(t *testing.T) {
	const wwn1, wwn2, wwn3 = "0x5000000000000001", "0x5000000000000002", "0x5000000000000003"
	drive := func(serial, wwn string) Drive { return Drive{Serial: serial, WWN: wwn, Size: 8192} }
	n1 := goldenHost("Machine/n1", "11111111-1111-1111-1111-111111111111", "00:00:5e:00:53:01", drive("os1", wwn1), drive("d1", ""))
	n2 := goldenHost("Machine/n2", "22222222-2222-2222-2222-222222222222", "00:00:5e:00:53:02", drive("os2", wwn2))
	n3 := goldenHost("Machine/n3", "33333333-3333-3333-3333-333333333333", "00:00:5e:00:53:03", drive("os3", wwn3))
	m1 := &api.MachineSpec{Hardware: overwriteHardware(wwn1)}
	m2 := &api.MachineSpec{Hardware: overwriteHardware(wwn2)}
	m3 := &api.MachineSpec{Hardware: overwriteHardware(wwn3)}
	index := map[string]api.Object{"Machine/n1": {Spec: m1}, "Machine/n2": {Spec: m2}, "Machine/n3": {Spec: m3}}
	cluster := plan.Step{ID: "OpenShiftCluster/demo", Object: "OpenShiftCluster/demo", Action: "install"}
	install := clusterInstall{
		runtime: &runtime{index: index, steps: map[string]plan.Step{}},
		spec:    &api.OpenShiftClusterSpec{Release: api.OpenShiftRelease{Version: "4.20.1"}, Nodes: []api.OpenShiftNode{{Name: "n1", MachineRef: "n1"}, {Name: "n2", MachineRef: "n2"}}},
		name:    "demo",
	}
	run := engine.Execution{Operation: goldenOperation(goldenPlan(cluster)), State: &engine.State{},
		Drivers: map[string]engine.Driver{cluster.ID: install, "Machine/n1": n1, "Machine/n2": n2}}
	got, err := renderEffectReview("openshift-physical-install", run, decide("create", cluster))
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	text.WriteString(got)

	join := plan.Step{ID: "OpenShiftCluster/demo/join/n3", Object: "OpenShiftCluster/demo", Action: "join", Target: "Machine/n3"}
	worker := workerJoin{runtime: &runtime{}, name: "demo", host: n3, node: installNode{spec: api.OpenShiftNode{Name: "n3", Role: "worker", MachineRef: "n3"}, machine: m3}}
	run = engine.Execution{Operation: goldenOperation(goldenPlan(join)), State: &engine.State{}, Drivers: map[string]engine.Driver{join.ID: worker}}
	got, err = renderEffectReview("openshift-physical-worker-join", run, decide("create", join))
	if err != nil {
		t.Fatal(err)
	}
	text.WriteString(got)

	blocked := workerJoin{runtime: &runtime{}, name: "demo", host: &physical{proof: workspace.MachineClaim{Machine: "Machine/n3"}, claim: workspace.MachineClaim{Machine: "Machine/n3"}}, node: worker.node}
	run = engine.Execution{Operation: goldenOperation(goldenPlan(join)), State: &engine.State{}, Drivers: map[string]engine.Driver{join.ID: blocked}}
	got, err = renderEffectReview("openshift-physical-worker-join-unproved", run, decide("create", join))
	if err != nil {
		t.Fatal(err)
	}
	text.WriteString(got)
	matchesEffectGolden(t, "openshift-physical", text.String())
}

func TestEffectGoldenInstallAndOSD(t *testing.T) {
	const wwn = "0x5000000000000001"
	drive := func(serial, wwn string) Drive { return Drive{Serial: serial, WWN: wwn, Size: 8192} }
	data := []api.DataDisk{{SerialNumber: "DATA-B", SizeBytes: 8192, OnInstall: "metadataClear"}, {SerialNumber: "DATA-A", WWN: "0x5000000000000009", SizeBytes: 4096, OnInstall: "metadataClear"}, {SerialNumber: "KEEP", SizeBytes: 4096}}
	host := goldenHost("Machine/store1", "44444444-4444-4444-4444-444444444444", "00:00:5e:00:53:04", drive("os4", wwn), drive("DATA-B", ""), Drive{Serial: "DATA-A", WWN: "0x5000000000000009", Size: 4096}, Drive{Serial: "KEEP", Size: 4096})
	hw := overwriteHardware(wwn, data...)
	m := &api.MachineSpec{Hardware: hw}
	machine := plan.Step{ID: "Machine/store1", Object: "Machine/store1", Action: "install"}
	profile := &api.MachineInstallProfileSpec{OS: api.OSRelease{Version: "9.6"}}
	installer := osInstall{runtime: &runtime{steps: map[string]plan.Step{}}, hardware: host, name: "store1", m: m, profile: profile}
	run := engine.Execution{Operation: goldenOperation(goldenPlan(machine)), State: &engine.State{}, Drivers: map[string]engine.Driver{machine.ID: installer}}
	var text strings.Builder
	got, err := renderEffectReview("rhel-physical-install-with-clear", run, decide("create", machine))
	if err != nil {
		t.Fatal(err)
	}
	text.WriteString(got)

	ceph := plan.Step{ID: "CephCluster/store", Object: "CephCluster/store", Action: "install"}
	spec := &api.CephClusterSpec{Topology: api.CephTopology{Hosts: []api.CephHost{{MachineRef: "store1"}, {MachineRef: "plain"}}}}
	index := map[string]api.Object{
		ceph.ID:          {Spec: spec},
		"Machine/store1": {Spec: m},
		"Machine/plain":  {Spec: &api.MachineSpec{Hardware: &api.MachineHardware{}}},
	}
	osd := cephInstall{storage: storage{runtime: &runtime{index: index}, cluster: "store"}}
	run = engine.Execution{Operation: goldenOperation(goldenPlan(ceph)), State: &engine.State{},
		Drivers: map[string]engine.Driver{ceph.ID: osd, "Machine/store1": installer}}
	got, err = renderEffectReview("ceph-osd-initialization", run, decide("create", ceph))
	if err != nil {
		t.Fatal(err)
	}
	text.WriteString(got)
	matchesEffectGolden(t, "ceph-and-install", text.String())
}

// vSphere and KubeVirt nodes under an OpenShift install, and a vSphere guest
// enrolled by cloning, each pending and already recorded.
func TestEffectGoldenGuests(t *testing.T) {
	cluster := plan.Step{ID: "OpenShiftCluster/virt", Object: "OpenShiftCluster/virt", Action: "install"}
	machine := func(provider string) api.Object {
		return api.Object{Spec: &api.MachineSpec{Hardware: &api.MachineHardware{ProviderRef: provider}}}
	}
	steps := map[string]plan.Step{
		"Machine/vs1":           {ID: "Machine/vs1", Request: "request-vs1"},
		"Machine/kv1":           {ID: "Machine/kv1", Request: "request-kv1"},
		"MachineProvider/vc":    {ID: "MachineProvider/vc", Request: "request-vc"},
		"MachineProvider/hosts": {ID: "MachineProvider/hosts", Request: "request-hosts"},
	}
	index := map[string]api.Object{"Machine/vs1": machine("vc"), "Machine/kv1": machine("hosts")}
	install := clusterInstall{
		runtime: &runtime{index: index, steps: steps, active: workspace.Context{ID: "ctx-00000000000000000000000000000001"}},
		spec:    &api.OpenShiftClusterSpec{Release: api.OpenShiftRelease{Version: "4.20.1"}, Nodes: []api.OpenShiftNode{{Name: "vs1", MachineRef: "vs1"}, {Name: "kv1", MachineRef: "kv1"}}},
		name:    "virt",
	}
	drivers := map[string]engine.Driver{cluster.ID: install, "Machine/vs1": &sphereVM{}, "Machine/kv1": &virtMachine{}}
	var text strings.Builder
	review := func(name string, state *engine.State) {
		t.Helper()
		run := engine.Execution{Operation: goldenOperation(goldenPlan(cluster)), State: state, Drivers: drivers}
		got, err := renderEffectReview(name, run, decide("create", cluster))
		if err != nil {
			t.Fatal(err)
		}
		text.WriteString(got)
	}
	review("openshift-virtual-nodes-pending", &engine.State{Records: map[string]engine.Record{}})
	done := func(id string) engine.Record {
		return engine.Record{Outcome: "done", Identity: id, Request: "x", Receipts: []engine.Receipt{{Kind: "VirtualMachine", Name: id, UID: "uid-" + id, Basis: "basis"}}}
	}
	review("openshift-virtual-nodes-created", &engine.State{Records: map[string]engine.Record{"Machine/vs1": done("vs1"), "Machine/kv1": done("kv1")}})

	enroll := plan.Step{ID: "Machine/guest", Object: "Machine/guest", Action: "install"}
	guest := osInstall{
		runtime: &runtime{steps: map[string]plan.Step{"Machine/guest/allocate": {ID: "Machine/guest/allocate", Request: "request-allocate"}}},
		guest:   &sphereVM{}, name: "guest", m: &api.MachineSpec{Hardware: &api.MachineHardware{}},
		profile: &api.MachineInstallProfileSpec{OS: api.OSRelease{Version: "9.6"}},
	}
	for _, c := range []struct {
		name   string
		record map[string]engine.Record
	}{
		{"machine-enroll-pending", map[string]engine.Record{}},
		{"machine-enroll-allocated", map[string]engine.Record{"Machine/guest/allocate": {Outcome: "done", Identity: "slot-7", Request: "request-allocate", Receipts: []engine.Receipt{{Kind: "Clone", Name: "guest", UID: "uid-7", Basis: "slot-7"}}}}},
	} {
		run := engine.Execution{Operation: goldenOperation(goldenPlan(enroll)), State: &engine.State{Records: c.record}, Drivers: map[string]engine.Driver{enroll.ID: guest}}
		got, err := renderEffectReview(c.name, run, decide("create", enroll))
		if err != nil {
			t.Fatal(err)
		}
		text.WriteString(got)
	}
	matchesEffectGolden(t, "guests", text.String())
}

// Trust effects: the source line of a driver, a changed service image, the
// sorted Secret transitions and the release fields all enter the id.
func TestEffectGoldenTrust(t *testing.T) {
	service := plan.Step{ID: "Registry/mirror", Object: "Registry/mirror", Action: "configure", Request: "request-new", ServiceTag: "stable", ServiceImage: "registry.example.test/image@sha256:new"}
	plain := plan.Step{ID: "NTPServer/time", Object: "NTPServer/time", Action: "configure", Request: "request-ntp"}
	op := goldenOperation(goldenPlan(service, plain))
	op.ReleaseRebuild = map[string]string{"demo": "direct"}
	op.ReleaseTargets = []engine.ReleaseTarget{{Cluster: "OpenShiftCluster/demo", Repository: "GitRepository/releases", Commit: "abc123", Version: "4.20.2", Input: "4.20.1", Channel: "stable-4.20"}}
	op.Trust = map[string]engine.TrustTransition{
		"zeta-ca":  {Phase: "add", Previous: "v1", Next: "v2", Consumers: map[string]string{"Registry/mirror": "id-1"}},
		"alpha-ca": {Phase: "retire", Previous: "v1", Next: "v1"},
	}
	state := &engine.State{Records: map[string]engine.Record{"Registry/mirror": {Request: "request-old", ServiceTag: "stable", ServiceImage: "registry.example.test/image@sha256:old"}}}
	run := engine.Execution{Operation: op, State: state, Drivers: map[string]engine.Driver{service.ID: goldenSource{}, plain.ID: goldenSource{}}}
	decisions := []engine.Decision{{Step: service.ID, Decision: "update", Pin: "pin-new", Continuation: "wait"}, {Step: plain.ID, Decision: "unchanged"}}
	got, err := renderEffectReview("service-image-change-and-secret-transitions", run, decisions)
	if err != nil {
		t.Fatal(err)
	}
	matchesEffectGolden(t, "trust", got)
}

type goldenSource struct{ engine.Driver }

func (goldenSource) TrustSource() string { return "service" }
