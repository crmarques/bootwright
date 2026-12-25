package input

import (
	"encoding/json"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

// The tests use the real kinds with made-up products: testdata/build has extensions and add-ons, testdata/platform
// an input that passes every check.

func files(t *testing.T, from fs.FS, into fstest.MapFS, folder string) {
	t.Helper()
	err := fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(from, name)
		into[name] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func build(t *testing.T, own fs.FS) *definition.Set {
	t.Helper()
	all := fstest.MapFS{}
	files(t, bootwright.Files, all, "apis")
	files(t, os.DirFS("testdata/build"), all, ".")
	set, err := definition.Load(all, own)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// platform gives the valid input with changes: the name of a file, an old text and the new one, three by three. An
// empty old text appends.
func platform(t *testing.T, changes ...string) fstest.MapFS {
	t.Helper()
	all := fstest.MapFS{}
	files(t, os.DirFS("testdata/platform"), all, ".")
	for ; len(changes) > 0; changes = changes[3:] {
		name, old, new := "input-files/"+changes[0]+".yaml", changes[1], changes[2]
		if old == "" {
			if all[name] == nil {
				all[name] = &fstest.MapFile{}
			}
			all[name].Data = append(all[name].Data, new...)
			continue
		}
		if all[name] == nil || !strings.Contains(string(all[name].Data), old) {
			t.Fatalf("%s does not hold %q", name, old)
		}
		all[name].Data = []byte(strings.Replace(string(all[name].Data), old, new, 1))
	}
	return all
}

func load(t *testing.T, set *definition.Set, changes ...string) *Model {
	t.Helper()
	m, err := Load(platform(t, changes...), set)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func object(t *testing.T, m *Model, id string) *Object {
	t.Helper()
	kind, name, _ := strings.Cut(id, "/")
	o := m.Object(kind, name)
	if o == nil {
		t.Fatalf("%s is missing", id)
	}
	return o
}

// Proves: ENVIRONMENT-2, ENVIRONMENT-3, ENVIRONMENT-5, ENVIRONMENT-6, ENVIRONMENT-22, OBJECTS-34, OBJECTS-35, NETWORKS-16
func TestObjects(t *testing.T) {
	m := load(t, build(t, nil))
	if len(m.Notes) > 0 || len(m.Objects()) != 48 || len(m.Objects("Secret", "Network")) != 12 {
		t.Errorf("%d objects, notes %v", len(m.Objects()), m.Notes)
	}
	for id, want := range map[string]map[string]any{
		"MachineOS/system":        {"spec.egressProfileRef": "platform", "spec.ntp[0].serverRef": "time"},
		"KubernetesCluster/hub":   {"spec.managed": true, "spec.ntp[0].serverRef": "time", "spec.config": nil},
		"KubernetesCluster/other": {"spec.managed": false, "spec.ntp": nil},
		"StoragePool/volumes":     {"spec.replicated.size": int64(2)},
		"MachineProvider/cloud":   {"spec.networkAttachments[name=lan].config.bridge": "br0"},
		"Secret/login":            {"spec.generate.keyType": "ed25519", "spec.generate.bytes": nil},
		"Secret/trust":            {"spec.generate.validityDays": nil},
	} {
		for path, value := range want {
			if got := object(t, m, id).Get(path); !reflect.DeepEqual(got, value) {
				t.Errorf("%s %s is %v", id, path, got)
			}
		}
	}
	for id, want := range map[string][2]any{ // built, extension by interface
		"KubernetesCluster/west": {true, "KubernetesCluster demo-kube-plus"}, "KubernetesCluster/other": {false, "KubernetesCluster demo-kube"},
		"StoragePool/volumes": {true, "StorageObject demo-store"}, "Machine/store-01": {true, "MachineProvider demo-rack, MachineOS demo-os"},
		"Machine/west-01": {true, "MachineProvider demo-vm"}, "Machine/controller": {true, ""}, "GitRepository/base": {true, "GitServer demo-git"},
		"BareMetalHost/host-01": {false, "MachineProvider demo-rack"}, "AddonBinding/storage": {false, ""},
	} {
		o := object(t, m, id)
		var serving []string
		for _, s := range o.Kind.ServedBy {
			if i := o.Implementation(s.Interface); i != nil && (len(serving) == 0 || serving[len(serving)-1] != s.Interface+" "+i.Extension) {
				serving = append(serving, s.Interface+" "+i.Extension)
			}
		}
		if o.Built() != want[0] || strings.Join(serving, ", ") != want[1] {
			t.Errorf("%s: built %v, served by %v", id, o.Built(), serving)
		}
	}
	if m.HostName(object(t, m, "Machine/store-01")) != "store-01.example.test" || m.Domain(object(t, m, "KubernetesCluster/west")) != "west.clusters.example.test" {
		t.Error("wrong DNS names")
	}
	for id, want := range map[string]string{"Machine/store-01": "main 192.0.2.31 machine 192.0.2.0/24", "Machine/west-02": "main 203.0.113.12 guest 203.0.113.0/24"} {
		if a, ok := m.InstallAddress(object(t, m, id)); !ok || a.Name+" "+a.IP.String()+" "+a.Network.Name+" "+a.Range.String() != want {
			t.Errorf("%s installs with %+v", id, a)
		}
	}
	if a := m.Addresses(object(t, m, "Machine/store-01")); len(a) != 2 || a[1].Network.Name != "storage" {
		t.Errorf("got %+v", a)
	}
}

// Proves: ENVIRONMENT-20
func TestOrigin(t *testing.T) {
	m := load(t, build(t, nil))
	for _, c := range []struct {
		id, path string
		want     Origin
	}{
		{"Machine/west-02", "spec.network.addresses[name=main].address", Origin{definition.Declared, "input-files/machines/west-02.yaml", 0, "spec.network.addresses[0].address", 25, 9}},
		{"MachineOS/system", "spec.ntp[0].serverRef", Origin{definition.FromDefaults, "input-files/environment.yaml", 0, "spec.defaults.MachineOS.ntp[0].serverRef", 20, 11}},
		{"StoragePool/volumes", "spec.replicated.size", Origin{definition.FromDefaults, "input-files/environment.yaml", 0, "spec.defaults.StoragePool.replicated.size", 28, 9}},
		{"KubernetesCluster/hub", "spec.managed", Origin{Source: definition.FromDefinition, Path: "spec.managed"}},
		{"Secret/media-tls", "spec.generate.commonName", Origin{definition.Declared, "input-files/secrets.yaml", 1, "spec.generate.commonName", 23, 5}},
		{"Secret/media-tls", "spec.generate.dnsNames", Origin{definition.Declared, "input-files/secrets.yaml", 1, "spec.generate.dnsNames", 21, 3}},
	} {
		if got := object(t, m, c.id).Origin(c.path); got != c.want {
			t.Errorf("%s %s:\ngot  %+v\nwant %+v", c.id, c.path, got, c.want)
		}
	}
}

// Proves: DEFINITIONS-30, DEFINITIONS-31, DEFINITIONS-34
func TestReferences(t *testing.T) {
	m := load(t, build(t, nil))
	describe := func(id string) string {
		var found []string
		for _, r := range object(t, m, id).References {
			text := r.Path + " " + r.Object.ID() + " " + r.Entry
			if r.Order {
				text += " order"
			}
			if r.Exclusive {
				text += " exclusive"
			}
			found = append(found, strings.TrimPrefix(text, "spec."))
		}
		return strings.Join(found, "\n")
	}
	for id, want := range map[string]string{
		"ObjectGateway/objects": "clusterRef StorageCluster/store  order exclusive\nconfig.serviceRef StorageCluster/store gateway.main",
		"Machine/west-01": "hardware.nics[0].attachmentRef MachineProvider/cloud lan\nhardware.profileRef MachineProvider/cloud medium\n" +
			"hardware.providerRef MachineProvider/cloud  order\nnetwork.configRef MachineNetworkConfig/plain  order\nsiteRef Environment/demo dc2",
		"AddonBinding/content": "gitOps.repositoryRef GitRepository/base ",
		"ArtifactServer/media": "endpoints[0].addressRef Machine/controller main\nmachineRef Machine/controller  order\ntls.secretRef Secret/media-tls  order",
	} {
		if id == "Machine/west-01" {
			m = load(t, build(t, nil), "machines/west-01", "- name: eth0\n", "- name: eth0\n        attachmentRef: lan\n")
		}
		if got := describe(id); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", id, got, want)
		}
	}
	if needs := object(t, m, "MachineProvider/cloud").Needs; len(needs) != 1 || needs[0].Capability != "volumes" || needs[0].On.ID() != "KubernetesCluster/hub" {
		t.Errorf("got %+v", needs)
	}
}

// Proves: BINDINGS-1, BINDINGS-11, BINDINGS-17, BINDINGS-18, BINDINGS-36
func TestRuns(t *testing.T) {
	m := load(t, build(t, nil), "addons/ingress", "          class: slow", "          class: slow\n          hosts: []")
	var ids []string
	for _, r := range m.Runs {
		ids = append(ids, strings.TrimPrefix(r.ID(), "AddonBinding/")+" "+r.Folder()+" "+r.Application(r.Addon.Flow[0].Name))
	}
	want := []string{
		"content on KubernetesCluster/hub operator content",
		"engine on KubernetesCluster/hub engine engine-engine", "engine on KubernetesCluster/west engine engine-engine",
		"forge on KubernetesCluster/hub forge forge-server",
		"ingress on KubernetesCluster/hub ingress ingress-operator", "ingress on KubernetesCluster/west ingress ingress-operator",
		"storage on KubernetesCluster/hub storage-class storage-class-class", "storage on KubernetesCluster/west storage-class storage-class-class",
	}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("got %q", ids)
	}
	hub, west, ingress := object(t, m, "KubernetesCluster/hub"), object(t, m, "KubernetesCluster/west"), object(t, m, "AddonBinding/ingress")
	onHub, onWest := m.Run(ingress, hub), m.Run(ingress, west)
	if in := onHub.Inputs["class"]; in.From != m.Run(object(t, m, "AddonBinding/storage"), hub) || in.Output != "className" || in.Path != "spec.inputs.from.class" {
		t.Errorf("got %+v", in)
	}
	if in := onWest.Inputs["class"]; in.From != nil || in.Value != "slow" || in.Path != "spec.overrides[0].inputs.values.class" {
		t.Errorf("got %+v", in)
	}
	if in := onHub.Inputs["certificate"]; in.Object != m.Object("Secret", "media-tls") || in.Group != "secrets" {
		t.Errorf("got %+v", in)
	}
	wantInput := map[string]any{"AddonBinding/ingress on KubernetesCluster/hub": map[string]any{
		"addon": "ingress", "gitOps": map[string]any{"repositoryRef": "base", "perCluster": false},
		"inputs": map[string]any{
			"replicas": int64(3), "hosts": []any{map[string]any{"name": "a.example.test", "tls": true}}, "certificate": "media-tls",
			"class": map[string]any{"bindingRef": "storage", "outputRef": "className"},
		},
	}}
	got := onHub.Input()
	if want := []string{"AddonBinding/ingress on KubernetesCluster/hub", "Secret/authority", "Secret/media-tls"}; !reflect.DeepEqual(sorted(got), want) {
		t.Errorf("got %q", sorted(got))
	}
	delete(got, "Secret/authority")
	delete(got, "Secret/media-tls")
	if !reflect.DeepEqual(got, wantInput) {
		t.Errorf("got %v", got)
	}
	if onWest.Inputs["replicas"].Value != int64(5) || len(onWest.Inputs["hosts"].Value.([]any)) != 0 {
		t.Error("an override does not replace the input as a whole")
	}
	if got := m.Targets(object(t, m, "GitOpsEngine/engine")); !reflect.DeepEqual(got, []*Object{hub, west}) {
		t.Errorf("got %v", got)
	}
	if len(m.RunsOn(west)) != 3 || UnitID(object(t, m, "GitOpsEngine/engine"), west) != "GitOpsEngine/engine on KubernetesCluster/west" {
		t.Error("wrong runs of a target")
	}
}

func TestMatches(t *testing.T) {
	o := &Object{Labels: map[string]string{"role": "hub", "site": "a"}}
	expression := func(key, operator string, values ...any) map[string]any {
		return map[string]any{"matchExpressions": []any{map[string]any{"key": key, "operator": operator, "values": values}}}
	}
	for i, c := range []struct {
		selector map[string]any
		want     bool
	}{
		{map[string]any{"matchLabels": map[string]any{"role": "hub", "site": "a"}}, true},
		{map[string]any{"matchLabels": map[string]any{"role": "hub", "site": "b"}}, false},
		{map[string]any{"matchLabels": map[string]any{"none": ""}}, false},
		{expression("role", "In", "x", "hub"), true}, {expression("role", "In", "x"), false}, {expression("none", "In", "x"), false},
		{expression("role", "NotIn", "hub"), false}, {expression("role", "NotIn", "x"), true}, {expression("none", "NotIn", "x"), true},
		{expression("role", "Exists"), true}, {expression("none", "Exists"), false},
		{expression("role", "DoesNotExist"), false}, {expression("none", "DoesNotExist"), true},
	} {
		if got := o.Matches(c.selector); got != c.want {
			t.Errorf("%d: %v gives %v", i, c.selector, got)
		}
	}
}

// Proves: BUILD-6, BUILD-7, OBJECTS-31
func TestInput(t *testing.T) {
	set := build(t, nil)
	before := load(t, set)
	input := before.Input(object(t, before, "Machine/store-01"))
	want := []string{"BareMetalHost/host-01", "DNSServer/names", "EgressProfile/platform", "Machine/store-01", "MachineNetworkConfig/bonded", "MachineOS/system",
		"MachineProvider/rack", "NTPServer/time", "Network/machine", "Network/storage", "Proxy/outside", "Secret/authority", "Secret/hardware", "Secret/login", "Secret/trust"}
	if got := sorted(input); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	record, err := definition.Decode([]byte(marshal(t, input)))
	if err != nil {
		t.Fatal(err)
	}
	// The order of keyed entries and a rewritten default change nothing.
	after := load(t, set,
		"machines/store-01", "      - name: main\n        address: 192.0.2.31\n        interface: bond0.101\n\n      - name: storage\n        address: 198.51.100.31\n        interface: bond0.200",
		"      - name: storage\n        address: 198.51.100.31\n        interface: bond0.200\n\n      - name: main\n        address: 192.0.2.31\n        interface: bond0.101",
		"services/system", "  extension: demo-os", "  extension: demo-os\n  egressProfileRef: platform")
	if same := after.Input(object(t, after, "Machine/store-01")); definition.Digest(same) != definition.Digest(record) || Changes(record.(map[string]any), same) != nil {
		t.Errorf("got %+v", Changes(record.(map[string]any), same))
	}
	after = load(t, set, "machines/store-01", "192.0.2.31", "192.0.2.35", "services/proxy", "3128", "3129", "services/system", "  extension: demo-os", "  extension: demo-os\n  egressProfileRef: null")
	got := Changes(record.(map[string]any), after.Input(object(t, after, "Machine/store-01")))
	paths := []string{}
	for _, c := range got {
		paths = append(paths, c.Object+" "+c.Path)
	}
	if want := []string{"EgressProfile/platform spec", "Machine/store-01 spec.network.addresses[name=main].address", "MachineOS/system spec.egressProfileRef", "Proxy/outside spec"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("got %q", paths)
	}
	if got[1].Old != "192.0.2.31" || got[1].New != "192.0.2.35" || got[2].New != nil {
		t.Errorf("got %+v", got)
	}

	// Real values of the platform, by the paths that an implementation gives.
	store := object(t, after, "StorageCluster/store")
	services := []any{map[string]any{"type": "gateway", "id": "main"}, map[string]any{"type": "monitor"}}
	if got := store.Differences("spec.config.services", services); got != nil {
		t.Errorf("got %+v", got)
	}
	services[1] = map[string]any{"type": "manager"}
	if got := store.Differences("spec.config.services", services); len(got) != 2 || got[0].Path != "spec.config.services[type=manager]" || got[1].Path != "spec.config.services[type=monitor]" {
		t.Errorf("got %+v", got)
	}
	if got := object(t, after, "StoragePool/volumes").Differences("spec.replicated.size", int64(3)); !reflect.DeepEqual(got, []definition.Difference{{Path: "spec.replicated.size", Old: int64(2), New: int64(3)}}) {
		t.Errorf("got %+v", got)
	}
}

// Proves: INPUT-3, INPUT-4, INPUT-5, OBJECTS-4
func TestReading(t *testing.T) {
	set := build(t, nil)
	moved := platform(t)
	moved["input-files/a/b/c/anything.yml"] = moved["input-files/networks/machine.yaml"]
	delete(moved, "input-files/networks/machine.yaml")
	moved["input-files/notes.txt"] = &fstest.MapFile{Data: []byte(": no YAML")}
	moved["README.yaml"] = &fstest.MapFile{Data: []byte(": no YAML")}
	if _, err := Load(moved, set); err != nil {
		t.Errorf("the place of a file has a meaning: %v", err)
	}
	for name, c := range map[string]struct {
		file    *fstest.MapFile
		message string
	}{
		"input-files/link.yaml":        {&fstest.MapFile{Data: []byte("environment.yaml"), Mode: fs.ModeSymlink}, "a symbolic link cannot stand here"},
		"input-files/link":             {&fstest.MapFile{Data: []byte("networks"), Mode: fs.ModeSymlink}, "a symbolic link cannot stand here"},
		"input-files/pipe.yaml":        {&fstest.MapFile{Mode: fs.ModeNamedPipe}, "this is no regular file"},
		"input-files/large.yaml":       {&fstest.MapFile{Data: make([]byte, 1<<20+1)}, "the file is larger than 1 MiB"},
		"input-files/empty.yaml":       {&fstest.MapFile{Data: []byte("# nothing\n")}, "the file holds no object"},
		"gitops-repos/base/large.yaml": {&fstest.MapFile{Data: make([]byte, 1<<20+1)}, "the file is larger than 1 MiB"},
		"gitops-repos/base/link.yaml":  {&fstest.MapFile{Data: []byte("operator"), Mode: fs.ModeSymlink}, "a symbolic link cannot stand here"},
	} {
		all := platform(t)
		all[name] = c.file
		_, err := Load(all, set)
		if found := fail.All(err); len(found) != 1 || found[0].File != name || found[0].Code != invalid || !strings.Contains(found[0].Message, c.message) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := Load(fstest.MapFS{"x": &fstest.MapFile{}}, set); fail.Code(err) != invalid {
		t.Errorf("a repository without `input-files/`: got %v", err)
	}
	dir := t.TempDir()
	if err := os.Symlink("/etc", dir+"/input-files"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(os.DirFS(dir), set); err == nil || !strings.Contains(err.Error(), "this must be a folder") {
		t.Errorf("a link in place of `input-files/`: got %v", err)
	}
	// An error of the first stage ends the check.
	if _, err := Load(platform(t, "networks/guest", "spec:", "spec: &x", "networks/storage", "cidr:", "cdr:"), set); len(fail.All(err)) != 1 {
		t.Errorf("got %v", err)
	}
}

// Proves: INPUT-8, INPUT-12
func TestLaterStages(t *testing.T) {
	set := build(t, nil)
	calls := 0
	refuse := func(m *Model) fail.List {
		calls++
		return fail.List{object(t, m, "MachineOS/system").Wrong("spec.ntp[0].serverRef", "demo.wrong", "no")}
	}
	_, err := Load(platform(t), set, func(m *Model) fail.List { calls++; return nil }, refuse, refuse)
	if found := fail.All(err); calls != 2 || len(found) != 1 || found[0].File != "input-files/environment.yaml" || found[0].Line != 20 ||
		found[0].Detail[0] != "The value comes from `spec.defaults.MachineOS.ntp[0].serverRef` of the Environment." {
		t.Errorf("%d calls, %+v", calls, found)
	}
	if _, err := Load(platform(t, "networks/storage", "cidr:", "cdr:"), set, refuse); calls != 2 || err == nil {
		t.Error("a later stage runs after an error")
	}
}

func marshal(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
