package input

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/fail"
)

type wrong struct {
	name    string
	changes []string // of the valid platform
	want    []string // `code object path: message`, the message only in part
}

func check(t *testing.T, cases []wrong) {
	t.Helper()
	set := build(t, nil)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(platform(t, c.changes...), set)
			var got []string
			for _, e := range fail.All(err) {
				got = append(got, fmt.Sprintf("%s %s %s: %s", e.Code, e.Object, e.Path, e.Message))
				if e.File == "" || e.Line == 0 {
					t.Errorf("no position: %+v", e)
				}
				if strings.ToUpper(c.name[:3]) == c.name[:3] && !slices.Contains(e.Detail, "Rule "+strings.Fields(c.name)[0]+".") {
					t.Errorf("wrong rule: %v", e.Detail)
				}
			}
			ok := len(got) == len(c.want)
			for i := range min(len(got), len(c.want)) {
				place, message, _ := strings.Cut(c.want[i], ": ")
				ok = ok && strings.HasPrefix(got[i], place+": ") && strings.Contains(got[i], message)
			}
			if !ok {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

// Proves: INPUT-8, OBJECTS-4, OBJECTS-6, OBJECTS-7, OBJECTS-10, OBJECTS-39, ENVIRONMENT-11
func TestWrongObjects(t *testing.T) {
	head := func(kind, name string) string {
		return "apiVersion: bootwright.io/v1alpha1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\nspec:\n"
	}
	check(t, []wrong{
		{"unknown kind", []string{"services/time", "kind: NTPServer", "kind: NtpServer"},
			[]string{"input.invalid  kind: there is no such kind. Did you mean `NTPServer`?"}},
		{"kind of a definition", []string{"new", "", head("Extension", "x")}, []string{"input.invalid Extension/x kind: `Extension` is a part of Bootwright"}},
		{"other version", []string{"services/time", "v1alpha1", "v1"}, []string{"input.invalid NTPServer/time apiVersion: "}},
		{"unknown field above spec", []string{"services/time", "metadata:", "status: {}\nmetadata:"}, []string{"input.invalid NTPServer/time status: there is no such field"}},
		{"bad name", []string{"services/time", "name: time", "name: Time_1"}, []string{"input.invalid  metadata.name: a name has 1 to 63 lower-case"}},
		{"no name", []string{"networks/storage", "  name: storage", "  labels: {}"}, []string{"input.invalid  metadata.name: "}},
		{"bad label", []string{"services/time", "  name: time", "  name: time\n  labels:\n    a b: c\n    d: e f"},
			[]string{"input.invalid NTPServer/time metadata.labels[\"a b\"]: ", "input.invalid NTPServer/time metadata.labels.d: the value of a label is a text"}},
		{"twice", []string{"new", "", head("NTPServer", "time") + "  address: 192.0.2.99\n"},
			[]string{"input.invalid NTPServer/time metadata.name: "}},
		{"a second Environment", []string{"new", "", head("Environment", "two") + "  domains:\n    base: example.test\n    clusters: c.example.test\n"},
			[]string{"input.invalid Environment/two metadata.name: the input has exactly one `Environment`"}},
		{"several documents", []string{"networks/guest", "", "---\n" + head("NTPServer", "x") + "  address: 192.0.2.99\n"},
			[]string{"input.invalid Network/guest kind: a file holds one object", "input.invalid NTPServer/x kind: a file holds one object"}},
		{"unknown field", []string{"networks/storage", "cidr:", "cdir:"},
			[]string{"input.invalid Network/storage spec.ipv4.cidr: ", "input.invalid Network/storage spec.ipv4.cdir: there is no such field. Did you mean `cidr`?"}},
		{"unknown extension", []string{"clusters/hub", "demo-kube", "demo-cube"}, []string{"input.unknown-extension KubernetesCluster/hub spec.extension: "}},
		{"extension without the interface", []string{"clusters/hub", "demo-kube", "demo-store"}, []string{"input.unknown-extension KubernetesCluster/hub spec.extension: "}},
		{"field of the product", []string{"clusters/west", "flavor: large", "flavor: huge"}, []string{"input.invalid KubernetesCluster/west spec.config.flavor: "}},
		{"wrong default", []string{"environment", "      size: 2", "      size: 1"}, []string{"input.invalid Environment/demo spec.defaults.StoragePool.replicated.size: "}},
		{"default of a kind that is not there", []string{"environment", "  StoragePool:", "  StoragePol:"},
			[]string{"input.invalid Environment/demo spec.defaults.StoragePol: "}},
	})
}

// Proves: INPUT-7, SERVICES-44, DEFINITIONS-35
func TestWrongReferences(t *testing.T) {
	check(t, []wrong{
		{"unknown object", []string{"machines/west-01", "configRef: plain", "configRef: plan"},
			[]string{"input.unknown-reference Machine/west-01 spec.network.configRef: there is no `MachineNetworkConfig` with the name `plan`"}},
		{"from a default", []string{"environment", "egressProfileRef: platform", "egressProfileRef: other"},
			[]string{"input.unknown-reference MachineOS/system spec.egressProfileRef: there is no `EgressProfile` with the name `other`"}},
		{"unknown entry", []string{"machines/west-01", "profileRef: medium", "profileRef: large"},
			[]string{"input.unknown-reference Machine/west-01 spec.hardware.profileRef: "}},
		{"unknown site", []string{"machines/west-01", "siteRef: dc2", "siteRef: dc3"},
			[]string{"input.unknown-reference Machine/west-01 spec.siteRef: "}},
		{"entry beside", []string{"machines/store-01", "configRef: bonded", "configRef: bonded\n    installAddressRef: other"},
			[]string{"input.unknown-reference Machine/store-01 spec.network.installAddressRef: "}},
		{"entry of an unknown object", []string{"machines/west-01", "providerRef: cloud", "providerRef: clod"},
			[]string{"input.unknown-reference Machine/west-01 spec.hardware.providerRef: there is no `MachineProvider` with the name `clod`"}},
		{"entry of an absent list", []string{"storage/store", "    services:\n      - type: monitor\n\n      - type: gateway\n        id: main\n", ""},
			[]string{"input.unknown-reference ObjectGateway/objects spec.config.serviceRef: "}},
		{"entry of the product", []string{"storage/objects", "gateway.main", "gateway"},
			[]string{"input.unknown-reference ObjectGateway/objects spec.config.serviceRef: "}},
		{"wrong type of a Secret", []string{"machines/store-01", "keyPairRef: login", "keyPairRef: hardware"},
			[]string{"input.invalid Machine/store-01 spec.os.install.keyPairRef: "}},
		{"object that failed before", []string{"networks/plain", "nmstate:", "nmstat:"},
			[]string{"input.invalid MachineNetworkConfig/plain spec.nmstate: ", "input.invalid MachineNetworkConfig/plain spec.nmstat: there is no such field"}},
	})
}

// Proves: BINDINGS-3, BINDINGS-5, BINDINGS-8, BINDINGS-9, BINDINGS-12, BINDINGS-14, BINDINGS-15, BINDINGS-22, BINDINGS-23, BINDINGS-35, BINDINGS-37, SECRETS-120
func TestWrongBindings(t *testing.T) {
	check(t, []wrong{
		{"unknown add-on", []string{"addons/ingress", "addon: ingress", "addon: ingres"},
			[]string{"input.unknown-extension AddonBinding/ingress spec.addon: "}},
		{"other kind", []string{"addons/engine", "kind: KubernetesCluster", "kind: StorageCluster", "addons/engine", "- hub", "- store", "addons/engine", "    - west\n", ""},
			[]string{"bindings.invalid AddonBinding/engine spec.targets.kind: the add-on `engine` is for a `KubernetesCluster`"}},
		{"unknown target", []string{"addons/engine", "- west", "- wst"}, []string{"input.unknown-reference AddonBinding/engine spec.targets.names[1]: "}},
		{"unknown input", []string{"addons/ingress", "replicas: 3", "replica: 3"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.values.replica: the add-on `ingress` has no such input. Did you mean `replicas`?"}},
		{"wrong group", []string{"addons/ingress", "  secrets:\n", "  objects:\n"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.objects.certificate: this input belongs to `secrets`"}},
		{"given twice", []string{"addons/ingress", "replicas: 3", "class: fast"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.from.class: the input is given twice, also in `spec.inputs.values.class`"}},
		{"wrong value", []string{"addons/ingress", "replicas: 5", "replicas: many", "addons/ingress", "- name: a.example.test", "- nam: a.example.test"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.values.hosts[0].nam: there is no such field",
				"bindings.invalid AddonBinding/ingress spec.inputs.values.hosts[0].name: ",
				"bindings.invalid AddonBinding/ingress spec.overrides[0].inputs.values.replicas: "}},
		{"wrong Secret", []string{"addons/ingress", "certificate: media-tls", "certificate: seed\n      seed: other-login"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.secrets.certificate: `Secret/seed` has the type `opaque`, and the add-on needs `tlsCertificate`",
				"bindings.invalid AddonBinding/ingress spec.inputs.secrets.seed: `Secret/other-login` needs exactly the parts `seed`"}},
		{"authority that is not asked for", []string{"addons/ingress", "certificate: media-tls", "certificate: signer", "new", "",
			"apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n  name: signer\nspec:\n  type: tlsCertificate\n  generate:\n    authority: true\n    issuerRef: authority\n    commonName: signer\n"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.secrets.certificate: `Secret/signer` is an authority that can sign for every name, and the add-on does not ask for one"}},
		{"no authority", []string{"addons/ingress", "certificate: media-tls", "certificate: media-tls\n      signer: media-tls"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.secrets.signer: `Secret/media-tls` is no authority, and the add-on needs one"}},
		{"unknown object", []string{"addons/storage", "pool: volumes", "pool: volume"},
			[]string{"input.unknown-reference AddonBinding/storage spec.inputs.objects.pool: there is no `StoragePool` with the name `volume`"}},
		{"unknown output", []string{"addons/ingress", "outputRef: className", "outputRef: class"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.from.class.outputRef: the add-on `storage-class` delivers no such output. Possible are `className`"}},
		{"output of another type", []string{"addons/ingress", "    certificate: media-tls", "    seed: seed", "addons/ingress", "    class:\n", "    certificate:\n"},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs.from.certificate.outputRef: the output is of the type `value`, and the input needs `tlsCertificate`"}},
		{"missing input", []string{"addons/ingress", "  from:\n      class:\n        bindingRef: storage\n        outputRef: className\n", ""},
			[]string{"bindings.invalid AddonBinding/ingress spec.inputs: the add-on `ingress` needs the input `class`, also for `hub`"}},
		{"override of another target", []string{"addons/ingress", "          - west", "          - other"},
			[]string{"bindings.invalid AddonBinding/ingress spec.overrides[0].targets.names[0]: this binding does not select `KubernetesCluster/other`"}},
		{"source that lacks the target", []string{"addons/storage", "            - workload\n", "", "addons/ingress", "        class: slow", "        class: slow", "addons/ingress", "  dependsOn:\n    - storage\n", ""},
			[]string{"bindings.not-delivered AddonBinding/ingress spec.targets: no add-on delivers `volumes` on `KubernetesCluster/west`"}},
		{"input from a run that is not there", []string{"addons/storage", "            - workload\n", "", "addons/ingress", "          class: slow\n", "", "addons/ingress", "  dependsOn:\n    - storage\n", ""},
			[]string{"bindings.not-delivered AddonBinding/ingress spec.targets: no add-on delivers `volumes` on `KubernetesCluster/west`",
				"bindings.invalid AddonBinding/ingress spec.inputs.from.class.bindingRef: `AddonBinding/storage` does not select `KubernetesCluster/west`"}},
		{"dependsOn without the target", []string{"addons/ingress", "    - storage\n", "    - forge\n"},
			[]string{"bindings.invalid AddonBinding/ingress spec.dependsOn[0]: `AddonBinding/forge` does not select `KubernetesCluster/west`"}},
		{"add-on twice on a target", []string{"new", "", "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: more\nspec:\n  addon: engine\n  targets:\n    kind: KubernetesCluster\n    names:\n      - hub\n"},
			[]string{"bindings.invalid AddonBinding/more spec.targets: `KubernetesCluster/hub` already gets the add-on `engine` from `AddonBinding/engine on KubernetesCluster/hub`"}},
		{"nothing for Git", []string{"addons/engine", "  targets:", "  gitOps:\n    repositoryRef: base\n\n  targets:"},
			[]string{"bindings.invalid AddonBinding/engine spec.gitOps: nothing of the add-on `engine` goes to Git"}},
		{"path of a shipped add-on", []string{"addons/ingress", "repositoryRef: base", "repositoryRef: base\n    path: x"},
			[]string{"bindings.invalid AddonBinding/ingress spec.gitOps.path: only an add-on with content of the operator has a `path`"}},
		{"content without path", []string{"addons/content", "    path: operator\n", ""},
			[]string{"bindings.invalid AddonBinding/content spec.gitOps.path: the add-on `content` takes the content of a folder"}},
		{"capability for a provider", []string{"machines/cloud", "- volumes", "- networks"},
			[]string{"bindings.not-delivered MachineProvider/cloud spec.config.requires[0]: no add-on delivers `networks` on `KubernetesCluster/hub`"}},
	})
}

// lan is a binding that gives addresses out on some clusters, each pool as its fields.
func lan(name, targets string, pools ...string) []string {
	text := "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: " + name + "\nspec:\n  addon: balancer\n" +
		"  targets:\n    kind: KubernetesCluster\n    names: [" + targets + "]\n  inputs:\n    values:\n      pools:\n"
	for i, pool := range pools {
		text += fmt.Sprintf("        - {name: pool-%d, %s}\n", i, pool)
	}
	return []string{"addons/" + name, "", text}
}

// Proves: DEFINITIONS-39, NETWORKS-45, NETWORKS-46, NETWORKS-47, OBJECTS-31
func TestAddressRanges(t *testing.T) {
	const machine, guest = "networkRef: machine, ", "networkRef: guest, "
	twin := func(name, site string) []string {
		return []string{"networks/" + name, "", "apiVersion: bootwright.io/v1alpha1\nkind: Network\nmetadata:\n  name: " + name +
			"\nspec:\n  siteRefs: [" + site + "]\n  ipv4:\n    cidr: 198.18.0.0/24\n"}
	}
	store := func(address string) []string {
		return []string{"storage/store", "    services:\n", "    virtualAddress: " + address + "\n\n    services:\n"}
	}
	for name, changes := range map[string][]string{
		"free addresses":           lan("lan", "hub", machine+`ranges: [192.0.2.128/28, 192.0.2.240-192.0.2.243, "192.0.2.250-192.0.2.250"]`),
		"one address at the edges": lan("lan", "hub", machine+"ranges: [192.0.2.254/32, 192.0.2.2-192.0.2.9]"),
		"no Network, so nothing is compared": slices.Concat(lan("lan", "hub", "ranges: [192.0.2.0/24]"),
			lan("more", "west", "ranges: [192.0.2.0/24]")),
		"two Networks with one range, at two sites": slices.Concat(lan("lan", "hub", "networkRef: twin-1, ranges: [198.18.0.8/30]"),
			lan("more", "west", "networkRef: twin-2, ranges: [198.18.0.8/30]"), twin("twin-1", "dc1"), twin("twin-2", "dc2"),
			[]string{"machines/rack", "        - storage\n", "        - storage\n        - twin-1\n",
				"machines/cloud", "Ref: guest\n", "Ref: guest\n\n      taggedNetworkRefs:\n        - twin-2\n"}),
		"nobody knows the NICs of a cluster of others": lan("lan", "other", guest+"ranges: [203.0.113.240/30]"),
		"nothing says what arrives at the NICs": slices.Concat(lan("lan", "hub", guest+"ranges: [203.0.113.240/30]"),
			[]string{"machines/rack", "  networkAttachments:\n    - name: trunk\n\n      taggedNetworkRefs:\n        - machine\n        - storage\n\n", ""}),
		"an exception of a proxy": slices.Concat(lan("lan", "hub", machine+"ranges: [192.0.2.240/30]"),
			[]string{"services/platform", "    - 192.0.2.0/24\n", "    - 192.0.2.0/24\n    - 192.0.2.241\n"}),
		"only one of two names the Network": slices.Concat(lan("lan", "hub", machine+"ranges: [192.0.2.240/30]"),
			lan("more", "west", "ranges: [192.0.2.240/30]")),
	} {
		if _, err := Load(platform(t, changes...), build(t, nil)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	const at = " AddonBinding/lan spec.inputs.values.pools[0]"
	check(t, []wrong{
		{"unknown Network", lan("lan", "hub", "networkRef: machines, ranges: [192.0.2.240/30]"),
			[]string{"input.unknown-reference" + at + ".networkRef: there is no `Network` with the name `machines`. Did you mean `machine`?"}},
		{"NETWORKS-45 form", lan("lan", "hub", "ranges: [192.0.2.200, 192.0.2.201/30, 192.0.2.9-192.0.2.8, \"192.0.2.1-2001:db8::1\", 192.0.2.1 - 192.0.2.2]"),
			[]string{"networks.invalid" + at + ".ranges[0]: this is no range of addresses", "networks.invalid" + at + ".ranges[1]: ", "networks.invalid" + at + ".ranges[2]: ",
				"networks.invalid" + at + ".ranges[3]: ", "networks.invalid" + at + ".ranges[4]: "}},
		{"NETWORKS-45", lan("lan", "west", guest+"ranges: [203.0.113.254-203.0.113.255, 192.0.2.240/30, \"2001:db8::/126\"]"),
			[]string{"networks.invalid" + at + ".ranges[0]: each address must be a host address of `Network/guest`", "networks.invalid" + at + ".ranges[1]: ", "networks.invalid" + at + ".ranges[2]: "}},
		{"NETWORKS-46 machine", lan("lan", "hub", machine+"ranges: [192.0.2.30-192.0.2.31]"),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `192.0.2.31`, which also stands in `Machine/store-01` at `spec.network.addresses[0].address`"}},
		{"NETWORKS-45 no member there", lan("lan", "hub", guest+"ranges: [203.0.113.240/30, 203.0.113.250/32]"),
			[]string{"networks.invalid" + at + ".networkRef: `Network/guest` arrives at no port of `Machine/hub-01`, and any member of `KubernetesCluster/hub` can be the one that answers for the addresses"}},
		{"NETWORKS-45 not at each member", slices.Concat(lan("lan", "west", "networkRef: twin-2, ranges: [198.18.0.8/30]"), twin("twin-2", "dc2"),
			[]string{"machines/cloud", "Attachments:\n", "Attachments:\n    - name: both\n      untaggedNetworkRef: guest\n      taggedNetworkRefs: [twin-2]\n      config: {}\n",
				"machines/west-01", "- name: eth0\n", "- name: eth0\n        attachmentRef: both\n",
				"machines/west-02", "- name: eth0\n", "- name: eth0\n        attachmentRef: lan\n"}),
			[]string{"networks.invalid" + at + ".networkRef: `Network/twin-2` arrives at no port of `Machine/west-02`, and any member of `KubernetesCluster/west` can"}},
		{"NETWORKS-45 at no member", lan("lan", "west", machine+"ranges: [192.0.2.240/30]"),
			[]string{"networks.invalid" + at + ".networkRef: `Network/machine` arrives at no port of `Machine/west-01`, `Machine/west-02`, and any"}},
		{"NETWORKS-46 endpoint", lan("lan", "west", guest+"ranges: [203.0.113.101/32]"),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `203.0.113.101`, which also stands in `KubernetesCluster/west` at `spec.endpoints.ingress.address`"}},
		{"NETWORKS-46 service", lan("lan", "hub", machine+"ranges: [192.0.2.53/32]"),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `192.0.2.53`, which also stands in `DNSServer/names`"}},
		{"NETWORKS-46 settings of a product", slices.Concat(store("192.0.2.77/24"), lan("lan", "hub", machine+"ranges: [192.0.2.76/30]")),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `192.0.2.77`, which also stands in `StorageCluster/store` at `spec.config.virtualAddress`"}},
		{"NETWORKS-46 one address as a CIDR", slices.Concat(store("192.0.2.77/32"), lan("lan", "hub", machine+"ranges: [192.0.2.76/30]")),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `192.0.2.77`"}},
		{"NETWORKS-46 URL", lan("lan", "hub", machine+"ranges: [192.0.2.201/32]"),
			[]string{"networks.invalid" + at + ".ranges[0]: the range holds `192.0.2.201`, which also stands in "}},
		{"NETWORKS-45 first address", lan("lan", "hub", machine+"ranges: [192.0.2.0/32]"),
			[]string{"networks.invalid" + at + ".ranges[0]: each address must be a host address of `Network/machine`"}},
		{"NETWORKS-47 one target", lan("lan", "hub", "ranges: [192.0.2.240/30]", "ranges: [192.0.2.243/32]"),
			[]string{"networks.invalid AddonBinding/lan spec.inputs.values.pools[1].ranges[0]: the range overlaps `192.0.2.240/30` of `AddonBinding/lan on KubernetesCluster/hub`"}},
		{"NETWORKS-47 two bindings on one target", slices.Concat(lan("lan", "hub", machine+"ranges: [192.0.2.240/30]"), lan("more", "hub", machine+"ranges: [192.0.2.240/30]")),
			[]string{"networks.invalid AddonBinding/more spec.inputs.values.pools[0].ranges[0]: "}},
		{"NETWORKS-47 two targets", slices.Concat(lan("lan", "hub", machine+"ranges: [192.0.2.240/30]"), lan("more", "other", machine+"ranges: [192.0.2.238-192.0.2.240]")),
			[]string{"networks.invalid AddonBinding/more spec.inputs.values.pools[0].ranges[0]: the range overlaps `192.0.2.240/30` of `AddonBinding/lan on KubernetesCluster/hub` in the same Network"}},
		{"NETWORKS-47 one binding", lan("lan", "hub, other", machine+"ranges: [192.0.2.240/30]"),
			[]string{"networks.invalid" + at + ".ranges[0]: "}},
	})
	m := load(t, build(t, nil), lan("lan", "hub", machine+"ranges: [192.0.2.240/30]")...)
	run := m.Run(object(t, m, "AddonBinding/lan"), object(t, m, "KubernetesCluster/hub"))
	if got := run.Input(); len(got) != 2 || !reflect.DeepEqual(got["Network/machine"], object(t, m, "Network/machine").Canonical()) {
		t.Errorf("the Network is no part of the input: %v", got)
	}

	// The order of entries with a key locks nothing (BUILD-7, OBJECTS-31).
	two := func(first, second string) map[string]any {
		changes := lan("lan", "hub", "ranges: [192.0.2.240/30]")
		changes[2] = changes[2][:strings.Index(changes[2], "        - {")] + "        - {" + first + "}\n        - {" + second + "}\n"
		m := load(t, build(t, nil), changes...)
		return m.Run(object(t, m, "AddonBinding/lan"), object(t, m, "KubernetesCluster/hub")).Input()
	}
	a, b := "name: a, ranges: [192.0.2.240/30]", "name: b, ranges: [192.0.2.248/30]"
	if !reflect.DeepEqual(two(a, b), two(b, a)) || reflect.DeepEqual(two(a, b), two(a, "name: c, ranges: [192.0.2.248/30]")) {
		t.Errorf("got %v and %v", two(a, b), two(b, a))
	}
}

// Proves: BINDINGS-35, OBJECTS-17
func TestEmptySelection(t *testing.T) {
	m := load(t, build(t, nil), "addons/content", "role: hub", "role: none")
	if len(m.Notes) != 1 || m.Notes[0].Code != "objects.empty-selection" || m.Notes[0].Path != "spec.targets.selector" {
		t.Errorf("got %v", m.Notes)
	}
}

// Proves: ADDONS-21
func TestOwnAddons(t *testing.T) {
	own := fstest.MapFS{"addons/mine/addon.yaml": &fstest.MapFile{Data: []byte("kind: Addon\n")}}
	set := build(t, own)
	if _, err := Load(platform(t), set); err != nil {
		t.Errorf("an add-on that no binding names: %v", err)
	}
	_, err := Load(platform(t, "addons/content", "addon: content", "addon: mine"), set)
	if found := fail.All(err); len(found) != 4 || found[1].Code != "addons.invalid" || found[1].File != "addons/mine/addon.yaml" {
		t.Errorf("got %v", err)
	}
}

// Proves: OBJECTS-8, MACHINES-9, MACHINES-15, MACHINES-57, SAFETY-12, SAFETY-89, DISKS-11, TRUST-39, PROVIDERS-2, PROVIDERS-10, PROVIDERS-67
// Proves: CLUSTERS-1, CLUSTERS-2, CLUSTERS-4, CLUSTERS-33, SERVICES-44, SERVICES-78, SECRETS-14, SECRETS-20, SECRETS-114
// Proves: GIT-4, GIT-37, GIT-40, GIT-88, BINDINGS-38, ENGINE-5, ENGINE-6, ENGINE-46, ENGINE-60
func TestRelations(t *testing.T) {
	object := func(kind, name, spec string) string {
		return "apiVersion: bootwright.io/v1alpha1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\nspec:\n" + spec
	}
	signer := object("Secret", "signer", "  type: tlsCertificate\n  generate:\n    authority: true\n    issuerRef: authority\n    commonName: signer\n")
	member := object("KubernetesCluster", "third", "  extension: demo-kube\n  version: \"1.0\"\n  nodes:\n    - name: a\n      machineRef: hub-01\n      role: controlPlane\n"+
		"  networks:\n    pods:\n      - cidr: 10.0.0.0/16\n    services:\n      - 10.1.0.0/16\n")
	check(t, []wrong{
		{"OBJECTS-8", []string{"storage/store", "name: store", "name: hub", "storage/volumes", "clusterRef: store", "clusterRef: hub", "storage/objects", "clusterRef: store", "clusterRef: hub", "storage/user", "clusterRef: store", "clusterRef: hub"},
			[]string{"input.invalid StorageCluster/hub metadata.name: `KubernetesCluster/hub` has the same name"}},
		{"MACHINES-9", []string{"new", "", object("Machine", "second", "  os:\n    provided: {}\n  access:\n    local: {}\n")},
			[]string{"input.invalid Machine/second spec.access.local: `Machine/controller` is already the controller"}},
		{"MACHINES-15", []string{"machines/host-01", "02:00:00:00:02:02", "02:00:00:00:02:01"},
			[]string{"input.invalid BareMetalHost/host-01 spec.nics[1].macAddress: another port of the same machine"}},
		{"MACHINES-57 host", []string{"machines/host-01", "providerRef: rack", "providerRef: cloud", "machines/host-01", "  bmc:", "  bmc:\n    credentialsRef: hardware"},
			[]string{"input.invalid BareMetalHost/host-01 spec.providerRef: "}},
		{"SAFETY-12 host", []string{"machines/store-02", "hostRef: host-02", "hostRef: host-01"},
			[]string{"safety.duplicate Machine/store-02 spec.hardware.hostRef: `BareMetalHost/host-01` is already the machine of `Machine/store-01`"}},
		{"SAFETY-12 controller", []string{"machines/host-02", "192.0.2.203/v1/Systems/1", "192.0.2.202/v1/Systems/1/"},
			[]string{"safety.duplicate BareMetalHost/host-02 spec.bmc.address: `BareMetalHost/host-01` has the same hardware controller"}},
		{"SAFETY-12 port", []string{"machines/host-02", "02:00:00:00:03:02", "02:00:00:00:04:02"},
			[]string{"safety.duplicate Machine/west-02 spec.hardware.nics[0].macAddress: `BareMetalHost/host-02` has a port"}},
		{"SAFETY-12 disk", []string{"machines/store-02", "wwn: \"0x5000000000000002\"", "serialNumber: DISK-A"},
			[]string{"safety.duplicate Machine/store-02 spec.hardware.rootDisk.serialNumber: `Machine/store-01` already names this disk"}},
		{"SAFETY-89", []string{"machines/hub-01", "    onInstall: overwrite\n", ""},
			[]string{"safety.whole-machine Machine/hub-01 spec.hardware.rootDisk.onInstall: "}},
		{"DISKS-11", []string{"machines/hub-01", "  os:", "    dataDisks:\n      - serialNumber: X\n        sizeBytes: 1000000000000\n\n  os:"},
			[]string{"input.invalid Machine/hub-01 spec.hardware.dataDisks: "}},
		{"PROVIDERS-2 nothing", []string{"machines/cloud", "      untaggedNetworkRef: guest\n", ""},
			[]string{"input.invalid MachineProvider/cloud spec.networkAttachments[0]: "}},
		{"PROVIDERS-2 twice", []string{"machines/rack", "      taggedNetworkRefs:", "      untaggedNetworkRef: machine\n      taggedNetworkRefs:"},
			[]string{"input.invalid MachineProvider/rack spec.networkAttachments[0].untaggedNetworkRef: "}},
		{"PROVIDERS-2 profiles", []string{"machines/rack", "  defaults:", "  machineProfiles:\n    - name: x\n      cpu: 4\n      memoryMiB: 16384\n      diskGiB: 100\n\n  defaults:"},
			[]string{"input.invalid MachineProvider/rack spec.machineProfiles: "}},
		{"PROVIDERS-10 login", []string{"machines/rack", "      credentialsRef: hardware\n", ""},
			[]string{"input.invalid BareMetalHost/host-01 spec.bmc.credentialsRef: ", "input.invalid BareMetalHost/host-02 spec.bmc.credentialsRef: ", "input.invalid BareMetalHost/host-hub spec.bmc.credentialsRef: "}},
		{"PROVIDERS-10 certificate", []string{"machines/host-01", "  bmc:", "  bmc:\n    tls:\n      verification: certificate"},
			[]string{"input.invalid BareMetalHost/host-01 spec.bmc.tls.trustBundleRef: "}},
		{"PROVIDERS-67", []string{"machines/cloud", "  machineProfiles:", "    - name: second\n      untaggedNetworkRef: machine\n\n  machineProfiles:"},
			[]string{"input.invalid Machine/west-01 spec.hardware.nics[0].attachmentRef: ", "input.invalid Machine/west-02 spec.hardware.nics[0].attachmentRef: "}},
		{"CLUSTERS-1", []string{"new", "", member},
			[]string{"input.invalid KubernetesCluster/third spec.nodes[0].machineRef: `Machine/hub-01` is already a member of `KubernetesCluster/hub`"}},
		{"CLUSTERS-2 cluster", []string{"clusters/hub", "machineRef: hub-01", "machineRef: controller"},
			[]string{"input.invalid KubernetesCluster/hub spec.nodes[0].machineRef: `Machine/controller` needs `os.clusterInstalled`", "input.invalid Machine/hub-01 spec.os.clusterInstalled: no `KubernetesCluster` has this machine as a member"}},
		{"CLUSTERS-2 storage", []string{"storage/store", "    - machineRef: store-02", "    - machineRef: west-02", "clusters/west", "    - name: west-02\n      machineRef: west-02\n      role: worker\n", "",
			"clusters/west", "  endpoints:\n    api:\n      address: 203.0.113.100\n\n    ingress:\n      address: 203.0.113.101\n", ""},
			[]string{"input.invalid Machine/west-02 spec.os.clusterInstalled: no `KubernetesCluster` has this machine as a member", "input.invalid StorageCluster/store spec.nodes[1].machineRef: `Machine/west-02` has `os.clusterInstalled`"}},
		{"CLUSTERS-4", []string{"clusters/west", "- name: west-02", "- name: west-02\n      fqdn: api.hub.clusters.example.test"},
			[]string{"input.invalid KubernetesCluster/west spec.nodes[1].fqdn: the host name `api.hub.clusters.example.test` also belongs to `KubernetesCluster/hub`"}},
		{"CLUSTERS-33 outside", []string{"clusters/west", "203.0.113.100", "192.0.2.100"},
			[]string{"input.invalid KubernetesCluster/west spec.endpoints.api.address: the address is in no Network of the members"}},
		{"CLUSTERS-33 missing", []string{"clusters/west", "    ingress:\n      address: 203.0.113.101\n", ""},
			[]string{"input.invalid KubernetesCluster/west spec.endpoints.ingress: a cluster with several members needs an address of its own here"}},
		{"CLUSTERS-33 one member", []string{"clusters/hub", "  networks:", "  endpoints:\n    api:\n      address: 192.0.2.99\n\n  networks:"},
			[]string{"input.invalid KubernetesCluster/hub spec.endpoints.api.address: a cluster with one member has the address of this member, `192.0.2.21`"}},
		{"SERVICES-44", []string{"services/media", "  tls:", "    - name: second\n      addressRef: main\n\n  tls:"},
			[]string{"input.invalid MachineOS/system spec.artifactServer.endpointRef: `ArtifactServer/media` has several endpoints"}},
		{"SECRETS-14", []string{"secrets", "issuerRef: authority", "issuerRef: media-tls"},
			[]string{"input.invalid Secret/media-tls spec.generate.issuerRef: `Secret/media-tls` is no authority"}},
		{"SECRETS-14 intermediate", []string{"secrets", "issuerRef: authority\n    commonName: media", "issuerRef: signer\n    commonName: media", "new", "", signer},
			[]string{"input.invalid Secret/media-tls spec.generate.issuerRef: `Secret/signer` is no authority for Secrets"}},
		{"SECRETS-14 same name", []string{"secrets", "issuerRef: authority\n    commonName: media.example.test", "issuerRef: authority\n    commonName: Demo"},
			[]string{"input.invalid Secret/media-tls spec.generate.commonName: it is the name of its authority `Secret/authority`"}},
		{"SECRETS-20 intermediate", []string{"services/media", "secretRef: media-tls", "secretRef: signer", "new", "", signer},
			[]string{"input.invalid ArtifactServer/media spec.tls.secretRef: `Secret/signer` is an authority"}},
		{"SECRETS-20 in a binding", []string{"addons/ingress", "certificate: media-tls", "certificate: media-tls\n      signer: authority"},
			[]string{"input.invalid AddonBinding/ingress spec.inputs.secrets.signer: `Secret/authority` is an authority"}},
		{"SECRETS-20", []string{"services/media", "secretRef: media-tls", "secretRef: authority"},
			[]string{"input.invalid ArtifactServer/media spec.tls.secretRef: `Secret/authority` is an authority"}},
		{"SECRETS-114 twice", []string{"new", "", object("ObjectUser", "zoe", "  clusterRef: store\n  objectGatewayRef: objects\n  accessKeyRef: user-key\n")},
			[]string{"input.invalid ObjectUser/zoe spec.accessKeyRef: `ObjectUser/user` already fills `Secret/user-key`"}},
		{"SECRETS-114 generated", []string{"secrets", "  name: user-key\n\nspec:\n  type: usernamePassword", "  name: user-key\n\nspec:\n  type: usernamePassword\n  generate:\n    username: x"},
			[]string{"input.invalid ObjectUser/user spec.accessKeyRef: `Secret/user-key` has `generate`"}},
		{"GIT-4 clusters", []string{"addons/forge", "- hub", "- hub\n      - west"},
			[]string{"git.invalid GitServer/forge spec.addonBindingRef: `AddonBinding/forge` must select exactly one"}},
		{"GIT-4 add-on", []string{"git/forge", "addonBindingRef: forge", "addonBindingRef: content"},
			[]string{"git.invalid GitServer/forge spec.addonBindingRef: the add-on of `AddonBinding/content` does not deliver `gitServer` with the output `namespace`"}},
		{"GIT-37", []string{"addons/content", "name: content", "name: content-with-a-name-that-is-by-far-too-long-for-the-chart"},
			[]string{"git.invalid AddonBinding/content-with-a-name-that-is-by-far-too-long-for-the-chart metadata.name: "}},
		{"GIT-37 twice", []string{"addons/content", "name: content", "name: forge-server"},
			[]string{"git.invalid AddonBinding/forge-server metadata.name: the application `forge-server` on `KubernetesCluster/hub` also comes from `AddonBinding/forge`"}},
		{"GIT-40 missing", []string{"addons/content", "path: operator", "path: other"},
			[]string{"git.invalid AddonBinding/content spec.gitOps.path: there is no folder `gitops-repos/base/other/`"}},
		{"GIT-40 outside", []string{"addons/content", "path: operator", "path: operator/../../x"},
			[]string{"git.invalid AddonBinding/content spec.gitOps.path: this must be a folder inside the repository"}},
		{"GIT-88 project", []string{"git/engines", "platform/engines", "platform/base"},
			[]string{"git.invalid GitRepository/engines spec.project: `GitRepository/base` has the same project"}},
		{"BINDINGS-38 engine", []string{"addons/engine", "      - west\n", ""},
			[]string{"bindings.invalid AddonBinding/ingress spec.gitOps: `KubernetesCluster/west` gets no `GitOpsEngine`", "bindings.invalid AddonBinding/storage spec.gitOps: `KubernetesCluster/west` gets no"}},
		{"ENGINE-5", []string{"git/engine", "addonBindingRef: engine", "addonBindingRef: storage"},
			[]string{"engine.invalid GitOpsEngine/engine spec.addonBindingRef: the add-on of `AddonBinding/storage` does not deliver `gitOpsEngine`"}},
		{"ENGINE-6", []string{"new", "", object("GitOpsEngine", "second", "  extension: demo-engine\n  addonBindingRef: engine\n  repositoryRef: engines\n")},
			[]string{"engine.invalid GitOpsEngine/second spec.addonBindingRef: `KubernetesCluster/hub` already gets", "engine.invalid GitOpsEngine/second spec.addonBindingRef: `KubernetesCluster/west` already gets"}},
		{"ENGINE-46", []string{"git/base", "admin: true", "namespaces:\n      - a\n\n    kinds:\n      - group: core\n        kind: Secret"},
			[]string{"engine.invalid GitRepository/base spec.access.kinds[0]: "}},
		{"ENGINE-60 engine", []string{"git/engines", "  project:", "  access:\n    admin: true\n  project:"},
			[]string{"engine.invalid GitRepository/engines spec.access: "}},
		{"ENGINE-60 content", []string{"git/base", "  access:\n    admin: true\n", ""},
			[]string{"engine.invalid GitRepository/base spec.access: ", "engine.invalid GitRepository/base spec.access: ", "engine.invalid GitRepository/base spec.access: "}},
	})
}

// Proves: GIT-88
func TestContentFolder(t *testing.T) {
	all := platform(t)
	all["gitops-repos/old/a.yaml"] = &fstest.MapFile{Data: []byte("a: b\n")}
	_, err := Load(all, build(t, nil))
	if found := fail.All(err); len(found) != 1 || !strings.Contains(found[0].Message, "the folder `gitops-repos/old/` belongs to no `GitRepository`") {
		t.Errorf("got %v", err)
	}
}

// Proves: NETWORKS-1, NETWORKS-2, NETWORKS-3, NETWORKS-6, NETWORKS-7, NETWORKS-11, NETWORKS-12, NETWORKS-13, NETWORKS-15, NETWORKS-16
// Proves: NETWORKS-18, NETWORKS-19, NETWORKS-22, NETWORKS-23, NETWORKS-24, NETWORKS-26, NETWORKS-29, NETWORKS-35, NETWORKS-40, NETWORKS-43
func TestNetworks(t *testing.T) {
	check(t, []wrong{
		{"NETWORKS-1", []string{"networks/storage", "\n  ipv4:\n    cidr: 198.51.100.0/24\n", "", "machines/store-01", "      - name: storage\n        address: 198.51.100.31\n        interface: bond0.200\n", ""},
			[]string{"networks.invalid Network/storage spec: "}},
		{"NETWORKS-2", []string{"networks/storage", "198.51.100.0/24", "198.51.100.7/24"},
			[]string{"networks.invalid Network/storage spec.ipv4.cidr: the range begins at `198.51.100.0`: write `198.51.100.0/24`"}},
		{"NETWORKS-3", []string{"networks/storage", "cidr: 198.51.100.0/24", "cidr: 198.51.100.0/24\n    gateway: 198.51.100.255"},
			[]string{"networks.invalid Network/storage spec.ipv4.gateway: "}},
		{"NETWORKS-6 range", []string{"networks/storage", "cidr: 198.51.100.0/24", "cidr: 198.51.100.0/24\n\n  ipv6:\n    cidr: 2001:db8::/48", "networks/guest", "    gateway: 203.0.113.1", "    gateway: 203.0.113.1\n\n  ipv6:\n    cidr: 2001:db8::/64"},
			[]string{"networks.invalid Network/storage spec.ipv6.cidr: the range overlaps `2001:db8::/64` of `Network/guest`"}},
		{"NETWORKS-6 vlan", []string{"networks/guest", "  siteRefs:", "  vlan: 200\n\n  siteRefs:"},
			[]string{"networks.invalid Network/storage spec.vlan: `Network/guest` has the same VLAN"}},
		{"NETWORKS-7", []string{"machines/store-01", "198.51.100.31", "198.51.100.255"},
			[]string{"networks.invalid Machine/store-01 spec.network.addresses[1].address: "}},
		{"NETWORKS-7 site", []string{"machines/west-01", "siteRef: dc2", "siteRef: dc1"},
			[]string{"networks.invalid Machine/west-01 spec.network.addresses[0].address: the address is no host address of a Network that this machine reaches"}},
		{"NETWORKS-11", []string{"networks/storage", "vlan: 200", "vlan: 201"},
			[]string{"networks.invalid Machine/store-01 spec.network.addresses[1].interface: `bond0.200` has the VLAN 200"}},
		{"NETWORKS-12", []string{"machines/rack", "        - storage\n", ""},
			[]string{"networks.invalid Machine/store-01 spec.network.addresses[1].interface: `Network/storage` must arrive tagged at the port `ens1`", "networks.invalid Machine/store-01 spec.network.addresses[1].interface: `Network/storage` must arrive tagged at the port `ens2`"}},
		{"NETWORKS-12 untagged", []string{"machines/cloud", "untaggedNetworkRef: guest", "taggedNetworkRefs:\n        - guest"},
			[]string{"networks.invalid Machine/west-01 spec.network.addresses[0].interface: `Network/guest` must arrive untagged at the port `eth0`", "networks.invalid Machine/west-02 spec.network.addresses[0].interface: `Network/guest` must arrive untagged at the port `eth0`"}},
		{"NETWORKS-13", []string{"machines/rack", "  defaults:", "    - name: more\n      taggedNetworkRefs:\n        - storage\n        - machine\n        - guest\n\n  defaults:",
			"machines/host-01", "    - name: ens1", "    - name: ens1\n      attachmentRef: trunk", "machines/host-01", "    - name: ens2", "    - name: ens2\n      attachmentRef: more",
			"machines/host-02", "    - name: ens1", "    - name: ens1\n      attachmentRef: more", "machines/host-02", "    - name: ens2", "    - name: ens2\n      attachmentRef: more",
			"machines/host-hub", "    - name: ens1", "    - name: ens1\n      attachmentRef: trunk", "machines/host-hub", "    - name: ens2", "    - name: ens2\n      attachmentRef: trunk"},
			[]string{"networks.invalid Machine/store-01 spec.network.configRef: the ports `ens1` and `ens2` of `bond0` get different Networks"}},
		{"NETWORKS-16 none", []string{"machines/store-02", "    addresses:\n      - name: main\n        address: 192.0.2.32\n        interface: bond0.101\n", ""},
			[]string{"networks.invalid Machine/store-02 spec.network.addresses: the install needs a static address"}},
		{"NETWORKS-16 several", []string{"machines/store-01", "interface: bond0.200", "interface: bond0.200\n\n      - name: more\n        address: 192.0.2.40\n        interface: bond0.101"},
			[]string{"networks.invalid Machine/store-01 spec.network.installAddressRef: "}},
		{"NETWORKS-18", []string{"networks/guest", "    gateway: 203.0.113.1", "    gateway: 203.0.113.1\n\n  ipv6:\n    cidr: 2001:db8::/64", "machines/west-01", "203.0.113.11", "\"2001:db8::11\""},
			[]string{"networks.invalid Machine/west-01 spec.network.addresses[0].address: the install uses this address, so it must be an IPv4 address"}},
		{"NETWORKS-15", []string{"networks/storage", "mtu: 9000", "mtu: 1500"},
			[]string{"networks.invalid Machine/store-01 spec.network.addresses[1].interface: `bond0.200` has the MTU 9000"}},
		{"NETWORKS-22", []string{"networks/plain", "      - name: eth0\n        type: ethernet", "      - name: eth0\n        type: ethernet\n        ipv4:\n          enabled: true\n          address:\n            - ip: 203.0.113.50\n              prefix-length: 24"},
			[]string{"networks.invalid MachineNetworkConfig/plain spec.nmstate.interfaces[0].ipv4.address: "}},
		{"NETWORKS-23", []string{"networks/plain", "        type: ethernet", "        type: ethernet\n        ipv4:\n          enabled: true\n          dhcp: true"},
			[]string{"networks.invalid Machine/west-01 spec.network.addresses[0].interface: ", "networks.invalid Machine/west-02 spec.network.addresses[0].interface: "}},
		{"NETWORKS-24", []string{"machines/host-01", "- name: ens2", "- name: ens3"},
			[]string{"networks.invalid Machine/store-01 spec.network.configRef: `ens2` of `MachineNetworkConfig/bonded` is no port of `BareMetalHost/host-01`"}},
		{"address on no interface", []string{"machines/west-01", "interface: eth0", "interface: eth1"},
			[]string{"networks.invalid Machine/west-01 spec.network.configRef: the default route", "networks.invalid Machine/west-01 spec.network.addresses[0].interface: the address needs the interface `eth1`"}},
		{"NETWORKS-24 below", []string{"networks/bonded", "      - name: bond0\n", "      - name: bond1\n", "machines/store-01", "      - name: storage\n        address: 198.51.100.31\n        interface: bond0.200\n", ""},
			[]string{"networks.invalid Machine/hub-01 spec.network.addresses[0].interface: the address needs the interface `bond0`", "networks.invalid Machine/store-01 spec.network.addresses[0].interface: the address needs", "networks.invalid Machine/store-02 spec.network.addresses[0].interface: the address needs"}},
		{"NETWORKS-26", []string{"networks/bonded", "  nmstate:", "  nmstate:\n    dns-resolver:\n      config:\n        server:\n          - 192.0.2.53\n"},
			[]string{"networks.invalid MachineNetworkConfig/bonded spec.dns: "}},
		{"NETWORKS-29", []string{"clusters/hub", "10.128.0.0/14", "192.0.0.0/16"},
			[]string{"networks.invalid KubernetesCluster/hub spec.networks.pods[0].cidr: the range overlaps `192.0.2.0/24` of `Network/machine`"}},
		{"NETWORKS-29 own", []string{"clusters/hub", "172.30.0.0/16", "10.130.0.0/16"},
			[]string{"networks.invalid KubernetesCluster/hub spec.networks.services[0]: the range overlaps `10.128.0.0/14` in `spec.networks.pods[0].cidr`"}},
		{"NETWORKS-35", []string{"machines/store-02", "192.0.2.32", "192.0.2.31"},
			[]string{"networks.invalid Machine/store-02 spec.network.addresses[0].address: the address `192.0.2.31` also stands in `Machine/store-01`"}},
		{"NETWORKS-35 service", []string{"machines/store-02", "192.0.2.32", "192.0.2.53"},
			[]string{"networks.invalid DNSServer/names spec.address: the address `192.0.2.53` also stands in `Machine/store-02`"}},
		{"NETWORKS-35 endpoint", []string{"clusters/west", "203.0.113.101", "203.0.113.100"},
			[]string{"networks.invalid KubernetesCluster/west spec.endpoints.ingress.address: "}},
		{"NETWORKS-40", []string{"networks/plain", "          next-hop-interface: eth0", "          next-hop-interface: eth0\n        - destination: 0.0.0.0/0\n          next-hop-address: 203.0.113.1\n          next-hop-interface: eth0"},
			[]string{"networks.invalid MachineNetworkConfig/plain spec.nmstate.routes.config[1]: "}},
		{"NETWORKS-43", []string{"services/platform", "- .example.test", "- \"*.example.test\""},
			[]string{"networks.invalid EgressProfile/platform spec.noProxy[0]: "}},
	})
}
