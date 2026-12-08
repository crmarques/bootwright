package networking

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/machine"
)

var update = flag.Bool("update", false, "rewrite networking goldens")

var noMachines = api.NewCatalog(nil)

func matchesGolden(t *testing.T, name string, data []byte, terminated bool) {
	t.Helper()
	body := data
	if terminated {
		trimmed, found := bytes.CutSuffix(data, []byte("\n"))
		if !found || bytes.HasSuffix(trimmed, []byte("\n")) {
			t.Fatalf("%s: a terminated format ends in exactly one LF: %q", name, data[max(0, len(data)-16):])
		}
		body = trimmed
	} else if len(bytes.TrimRight(data, " \t\r\n")) != len(data) {
		t.Fatalf("%s: an unterminated format ends in no whitespace: %q", name, data[max(0, len(data)-16):])
	}
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		t.Fatalf("%s: the bytes are not one JSON document: %v", name, err)
	}
	if !bytes.Equal(compact.Bytes(), body) {
		t.Fatalf("%s: the bytes are not compact JSON, so an indented golden cannot pin them:\n%s", name, body)
	}
	if err := json.Indent(&indented, body, "", "  "); err != nil {
		t.Fatalf("%s: indenting: %v", name, err)
	}
	indented.WriteByte('\n')
	matchesTextGolden(t, name, indented.Bytes())
}

// matchesTextGolden compares bytes that are not one compact JSON document, such
// as JSON Lines, YAML or indented JSON, with testdata/<name>.golden byte for
// byte. git diff --check refuses a line ending in a space or tab and a blank
// line at the end of a file, so a golden holding either could never be
// committed.
func matchesTextGolden(t *testing.T, name string, data []byte) {
	t.Helper()
	text := string(data)
	if text == "\n" || strings.HasSuffix(text, "\n\n") {
		t.Fatalf("%s: the bytes end in a blank line, which git diff --check refuses", name)
	}
	for number, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab, which git diff --check refuses", name, number+1)
		}
	}
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != text {
		t.Errorf("%s differs (-golden +got); rerun with -update if the change is intended:\n%s%s",
			path, lineDiff(string(want), text), firstDifference(string(want), text))
	}
}

// firstDifference quotes both texts around the first byte they differ at,
// which locates a change inside one long line such as an embedded document.
func firstDifference(want, got string) string {
	at := 0
	for at < len(want) && at < len(got) && want[at] == got[at] {
		at++
	}
	excerpt := func(text string) string { return text[max(0, at-40):min(len(text), at+40)] }
	return fmt.Sprintf("first difference at byte %d: golden %q, got %q", at, excerpt(want), excerpt(got))
}

// lineDiff lists the lines only the golden holds (-) and only the output holds
// (+), each numbered in its own text, along a longest common subsequence.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	common := make([][]int, len(w)+1)
	for i := range common {
		common[i] = make([]int, len(g)+1)
	}
	for i := len(w) - 1; i >= 0; i-- {
		for j := len(g) - 1; j >= 0; j-- {
			if w[i] == g[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out strings.Builder
	for i, j := 0, 0; i < len(w) || j < len(g); {
		switch {
		case i < len(w) && j < len(g) && w[i] == g[j]:
			i, j = i+1, j+1
		case i < len(w) && (j == len(g) || common[i+1][j] >= common[i][j+1]):
			fmt.Fprintf(&out, "-%d: %s\n", i+1, w[i])
			i++
		default:
			fmt.Fprintf(&out, "+%d: %s\n", j+1, g[j])
			j++
		}
	}
	return out.String()
}

func clusterFixture() api.Object {
	network := func(name, vlan string) api.Value {
		return mapping(field("name", text(name)), field("topology", text("Localnet")), field("bridgeMapping", mapping(field("interface", text("eth1")), field("bridge", text("br-tenant")))), field("vlan", api.IntegerValue(vlan)), field("ipam", mapping(field("mode", text("Disabled")))), field("namespaceSelector", mapping(field("matchLabels", mapping(field("tenant", text(name)))))))
	}
	return api.NewObject(api.OpenShiftCluster, "cluster", mapping(), mapping(field("distribution", mapping(field("release", mapping(field("version", text("4.21.15")))))), field("nodes", api.ListValue(mapping(field("name", text("node-a")), field("machineRef", text("machine-a"))), mapping(field("name", text("node-b")), field("machineRef", text("machine-b"))))), field("networking", mapping(field("secondaryNetworks", api.ListValue(network("tenant-a", "10"), network("tenant-b", "20")))))))
}
func TestNetworkRequestGolden(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "shared-bridge", data, false)
	decoded, err := DecodeRequest(data)
	if err != nil {
		t.Fatal(err)
	}
	again, err := decoded.Canonical()
	if err != nil || !bytes.Equal(data, again) {
		t.Fatal("request failed round trip", err)
	}
	program, err := decoded.Objects()
	if err != nil {
		t.Fatal(err)
	}
	creates := []co.ObjectEntry{}
	for _, step := range program.Steps {
		if step.Create != nil {
			creates = append(creates, *step.Create)
		}
	}
	if len(creates) != 4 || creates[0].Kind != "NodeNetworkConfigurationPolicy" || creates[2].Kind != "ClusterUserDefinedNetwork" {
		t.Fatal(creates)
	}
	if len(program.Checks) != 2 {
		t.Fatal(program.Checks)
	}
}

func addressedFixture(hostAddresses string) (api.Object, api.Catalog) {
	machineObject := func(name string, addresses ...api.Value) api.Object {
		uplink := mapping(field("name", text("eth1")), field("type", text("ethernet")), field("mtu", api.IntegerValue("9000")))
		install := mapping(field("name", text("eth0")), field("type", text("ethernet")))
		return api.NewObject(api.Machine, name, mapping(), mapping(field("network", mapping(field("inline", mapping(field("nmstate", mapping(field("interfaces", api.ListValue(install, uplink)))))), field("addresses", api.ListValue(addresses...))))))
	}
	address := func(name, ip, iface string) api.Value {
		return mapping(field("name", text(name)), field("address", text(ip)), field("interface", text(iface)))
	}
	uplink := mapping(field("interface", text("eth1")), field("bridge", text("br-tenant")))
	if hostAddresses != "" {
		uplink = uplink.With("hostAddresses", text(hostAddresses))
	}
	network := mapping(field("name", text("tenant")), field("topology", text("Localnet")), field("bridgeMapping", uplink), field("vlan", api.IntegerValue("10")), field("ipam", mapping(field("mode", text("Disabled")))), field("namespaceSelector", mapping(field("matchLabels", mapping(field("tenant", text("tenant")))))))
	cluster := api.NewObject(api.OpenShiftCluster, "cluster", mapping(), mapping(field("distribution", mapping(field("release", mapping(field("version", text("4.21.15")))))), field("nodes", api.ListValue(mapping(field("name", text("node-a")), field("machineRef", text("machine-a"))), mapping(field("name", text("node-b")), field("machineRef", text("machine-b"))))), field("networking", mapping(field("secondaryNetworks", api.ListValue(network))))))
	lan := api.NewObject(api.Network, "lan", mapping(), mapping(field("provided", api.BoolValue(true)), field("ipv4", mapping(field("cidr", text("198.51.100.0/24")))), field("ipv6", mapping(field("cidr", text("2001:db8:1::/64"))))))
	return cluster, api.NewCatalog([]api.Object{
		lan,
		machineObject("machine-a", address("host-0", "198.51.100.10", "eth0"), address("host-4", "198.51.100.11", "eth1"), address("host-6", "2001:db8:1::11", "eth1")),
		machineObject("machine-b", address("host-0", "198.51.100.12", "eth0")),
	})
}

func TestAddressedBridgeRequestGolden(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	request, err := renderRequest(cluster, catalog, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "addressed-bridge", data, false)
}

func TestHostAddressesNoneRendersTheAddresslessBridge(t *testing.T) {
	cluster, _ := addressedFixture("")
	want, err := Render(cluster, api.NewCatalog(nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, placement := range []string{"", "none"} {
		cluster, catalog := addressedFixture(placement)
		got, err := Render(cluster, catalog)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Steps, want.Steps) || !reflect.DeepEqual(got.Checks, want.Checks) {
			t.Fatalf("hostAddresses %q changed the program of an addressed bridge interface", placement)
		}
	}
}

func TestAddressedBridgePolicyShape(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	networks := cluster.Spec().Get("networking", "secondaryNetworks").Items()
	policy := func(machineName string) []api.Value {
		bound, _ := catalog.Find(api.Machine, machineName)
		native, issues := machine.ComposeNetwork(bound, catalog)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		return nodePolicy(api.MapValue(field("name", text(machineName)), field("machineRef", text(machineName))), networks, native, nil).Body.Get("spec", "desiredState", "interfaces").Items()
	}
	b := policy("machine-b")
	if len(b) != 1 || b[0].Get("bridge", "port").Len() != 1 {
		t.Fatalf("a node with no bridge-interface address renders the plain bridge: %v", b)
	}
	a := policy("machine-a")
	if len(a) != 3 || a[0].Get("type").Text() != "ovs-bridge" || a[1].Get("type").Text() != "ovs-interface" || a[2].Get("name").Text() != "eth1" {
		t.Fatalf("an addressed node renders bridge, bridge interface and restated port in name order: %v", a)
	}
	if a[0].Get("bridge", "port").Len() != 2 || a[1].Get("copy-mac-from").Text() != "eth1" || a[1].Get("ipv4", "address").Len() != 1 || a[1].Get("ipv6", "address").Len() != 1 {
		t.Fatalf("bridge interface: %v", a[1])
	}
	if a[2].Get("ipv4", "enabled").Bool() || a[2].Get("ipv6", "enabled").Bool() || a[2].Get("ipv4", "address").Present() {
		t.Fatalf("restated port: %v", a[2])
	}
}

func TestABridgeInterfaceOverridesTheClusterInterfaceOnItsNode(t *testing.T) {
	cluster := clusterFixture()
	nodes := cluster.Spec().Get("nodes").Items()
	nodes[1] = nodes[1].With("bridgeInterfaces", api.ListValue(mapping(field("networkRef", text("tenant-a")), field("interface", text("ens5"))), mapping(field("networkRef", text("tenant-b")), field("interface", text("ens5")))))
	cluster = cluster.WithSpec(cluster.Spec().With("nodes", api.ListValue(nodes...)))
	program, err := Render(cluster, noMachines)
	if err != nil {
		t.Fatal(err)
	}
	ports := map[string]string{}
	for _, step := range program.Steps {
		if step.Create == nil || step.Create.Kind != "NodeNetworkConfigurationPolicy" {
			continue
		}
		var body struct {
			Spec struct {
				DesiredState struct {
					Interfaces []struct {
						Bridge struct {
							Port []struct{ Name string } `json:"port"`
						} `json:"bridge"`
					} `json:"interfaces"`
				} `json:"desiredState"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(step.Create.Body, &body); err != nil {
			t.Fatal(err)
		}
		interfaces := body.Spec.DesiredState.Interfaces
		if len(interfaces) != 1 || len(interfaces[0].Bridge.Port) != 1 {
			t.Fatalf("%s: %+v", step.Create.Name, interfaces)
		}
		ports[step.Create.Name] = interfaces[0].Bridge.Port[0].Name
	}
	if ports["bootwright-node-a"] != "eth1" || ports["bootwright-node-b"] != "ens5" {
		t.Fatalf("bridge ports = %v", ports)
	}
}

func TestForwardedBridgeRequestGolden(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	request, err := renderRequest(cluster, catalog, "controller", []string{"br-tenant"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "forwarded-bridge", data, false)
	program, err := RenderForwarding(cluster, catalog, []string{"br-tenant"})
	if err != nil {
		t.Fatal(err)
	}
	unforwarded, err := Render(cluster, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(program.Steps) != len(unforwarded.Steps) || len(program.Checks) != len(unforwarded.Checks) {
		t.Fatal("forwarding on a bridge changes only the bridge interface it restates")
	}
}

func TestForwardingOnlyRequestGolden(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	cluster = cluster.WithSpec(cluster.Spec().With("networking", mapping()))
	objects := []api.Object{}
	for _, o := range catalog.Objects() {
		if o.Kind() == api.Machine && o.Name() == "machine-b" {
			network := o.Spec().Get("network")
			addresses := append(network.Get("addresses").Items(), mapping(field("name", text("host-4")), field("address", text("198.51.100.13")), field("interface", text("eth1"))))
			o = o.WithSpec(o.Spec().With("network", network.With("addresses", api.ListValue(addresses...))))
		}
		objects = append(objects, o)
	}
	catalog = api.NewCatalog(objects)
	request, err := renderRequest(cluster, catalog, "controller", []string{"eth1"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "forwarded-interface", data, false)
	program, err := RenderForwarding(cluster, catalog, []string{"eth1"})
	if err != nil {
		t.Fatal(err)
	}
	creates := []co.ObjectEntry{}
	for _, step := range program.Steps {
		if step.Create != nil {
			creates = append(creates, *step.Create)
		}
	}
	if len(creates) != 2 || creates[0].Kind != "NodeNetworkConfigurationPolicy" || creates[1].Kind != "NodeNetworkConfigurationPolicy" || len(program.Checks) != 2 {
		t.Fatalf("a forwarding-only program creates one policy per node and checks each: %+v %+v", creates, program.Checks)
	}
	var body struct {
		Spec struct {
			DesiredState map[string]json.RawMessage `json:"desiredState"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(creates[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if _, mapped := body.Spec.DesiredState["ovn"]; mapped {
		t.Fatal("a policy without secondary networks states no bridge mappings")
	}
	if empty, err := Render(cluster, catalog); err != nil || len(empty.Steps) != 0 {
		t.Fatal("no secondary network and no forwarded interface renders nothing", err)
	}
}
