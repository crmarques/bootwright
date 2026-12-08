package networking

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func TestTheNetworkBlockRevertsEachNodeBeforeItDeletesItsPolicy(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	request, err := renderRequest(cluster, catalog, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	capability := Capability{}
	facts, err := capability.Facts(reconciliation.Block{})
	if err != nil || !facts.KeptOnline || facts.OnKept.Mode != reconciliation.OnKeptRecords {
		t.Fatalf("the network block facts %+v do not run its removal while its cluster runs", facts)
	}
	removal, err := capability.KeptHostsRemoval(t.Context(), reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}})
	if err != nil {
		t.Fatal(err)
	}
	reverted := 0
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind == reconciliation.DispositionRetained {
			t.Fatalf("an online network removal still retains %+v", effect)
		}
		if effect.Class == reconciliation.EffectHostSetting && strings.Contains(effect.Object, "applied on node ") {
			reverted++
		}
	}
	if reverted == 0 || !removal.Reads || !strings.HasPrefix(removal.Impacts[0], "revert NodeNetworkConfigurationPolicy ") || !strings.Contains(removal.Impacts[0], " on node ") {
		t.Fatalf("an online network removal reverts %d nodes with impacts %v", reverted, removal.Impacts)
	}
	var _ lifecycle.KeptHostRemoval = capability
}

func TestEachNodePolicyFreezesItsNmstateRevert(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	program, err := request.Objects()
	if err != nil {
		t.Fatal(err)
	}
	policies := 0
	for _, step := range program.Steps {
		if step.Create != nil && step.Create.Kind == "NodeNetworkConfigurationPolicy" {
			policies++
		}
	}
	if policies == 0 || len(program.Reverts) != policies {
		t.Fatalf("%d policies freeze %d reverts", policies, len(program.Reverts))
	}
	for _, revert := range program.Reverts {
		target := revert.Enacted[0]
		if revert.Path != "spec.desiredState" || !strings.Contains(string(revert.Value), `"state":"absent"`) || strings.Contains(string(revert.Value), `"state":"present"`) ||
			target.Kind != "NodeNetworkConfigurationEnactment" || target.Name != strings.TrimPrefix(target.Subject, "node ")+"."+revert.Object.Name || target.Generation != "status.policyGeneration" {
			t.Fatalf("the revert of %s is %s waiting on %+v", revert.Object.Name, revert.Value, target)
		}
	}
}

func revertedInterface(t *testing.T, program co.Program, node, name string) map[string]any {
	t.Helper()
	for _, revert := range program.Reverts {
		if revert.Object.Name != "bootwright-"+node {
			continue
		}
		var state struct {
			Interfaces []map[string]any `json:"interfaces"`
		}
		if err := json.Unmarshal(revert.Value, &state); err != nil {
			t.Fatal(err)
		}
		for _, entry := range state.Interfaces {
			if entry["name"] == name && entry["state"] != "absent" {
				return entry
			}
		}
	}
	return nil
}

func TestAFrozenPolicyWithoutItsRevertRefusesTheOnlineRemoval(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	program, err := request.Objects()
	if err != nil {
		t.Fatal(err)
	}
	program.Reverts = program.Reverts[1:]
	if request.Program, err = co.Canonical(program); err != nil {
		t.Fatal(err)
	}
	data, err := reconciliation.Freeze(request, "cluster network")
	if err != nil {
		t.Fatal(err)
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: BlockID(request.Cluster), Request: data}, RequestDigest: strings.Repeat("a", 64)}
	answer := Capability{}.KeptHostsRefusal(block, lifecycle.RemovalRecords{State: reconciliation.BlockDone}, lifecycle.HostsKept)
	if answer.Verdict != lifecycle.KeptRefused || !strings.Contains(answer.Reason, "revert") {
		t.Fatalf("a frozen program whose policy has no revert answers %+v while its cluster runs", answer)
	}
	if _, err := (Capability{}).KeptHostsRemoval(t.Context(), block); err == nil {
		t.Fatal("a frozen program whose policy has no revert plans an online removal")
	}
}

func TestAPortNoMachineDeclaresIsRetainedUnconfigured(t *testing.T) {
	request, err := renderRequest(clusterFixture(), noMachines, "controller", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	removal, err := Capability{}.KeptHostsRemoval(t.Context(), reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: data}})
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"node-a", "node-b"} {
		retained := slices.ContainsFunc(removal.Effects, func(effect reconciliation.LocatedEffect) bool {
			return effect.Class == reconciliation.EffectHostSetting && effect.Disposition.Kind == reconciliation.DispositionRetained &&
				effect.Disposition.Reason == reconciliation.RetainedSetOnly && strings.Contains(effect.Object, "interface eth1 on node "+node) && strings.Contains(effect.Object, "unconfigured")
		})
		said := slices.ContainsFunc(removal.Impacts, func(impact string) bool {
			return strings.Contains(impact, "interface eth1 on node "+node) && strings.Contains(impact, "unconfigured")
		})
		if !retained || !said {
			t.Fatalf("a bridge port no Machine declares on %s is not named retained unconfigured: %+v %v", node, removal.Effects, removal.Impacts)
		}
	}
}

func dhcpFixture() (api.Object, api.Catalog) {
	cluster, catalog := addressedFixture("bridge")
	objects := []api.Object{}
	for _, o := range catalog.Objects() {
		if o.Kind() == api.Machine && o.Name() == "machine-b" {
			dynamic := mapping(field("name", text("eth1")), field("type", text("ethernet")), field("ipv4", mapping(field("enabled", api.BoolValue(true)), field("dhcp", api.BoolValue(true)))))
			install := mapping(field("name", text("eth0")), field("type", text("ethernet")))
			network := o.Spec().Get("network")
			o = o.WithSpec(o.Spec().With("network", network.With("inline", mapping(field("nmstate", mapping(field("interfaces", api.ListValue(install, dynamic))))))))
		}
		objects = append(objects, o)
	}
	return cluster, api.NewCatalog(objects)
}

func TestTheRevertGivesEachReleasedPortItsDeclaredAddressingBack(t *testing.T) {
	cluster, catalog := dhcpFixture()
	program, err := Render(cluster, catalog)
	if err != nil {
		t.Fatal(err)
	}
	dynamic := revertedInterface(t, program, "node-b", "eth1")
	ipv4, _ := dynamic["ipv4"].(map[string]any)
	if dynamic == nil || dynamic["state"] != "up" || ipv4["enabled"] != true || ipv4["dhcp"] != true {
		t.Fatalf("a DHCP port released from its bridge is restated as %v, not with its declared DHCP", dynamic)
	}
	static := revertedInterface(t, program, "node-a", "eth1")
	addresses, _ := static["ipv4"].(map[string]any)["address"].([]any)
	if len(addresses) != 1 || static["mtu"] != float64(9000) {
		t.Fatalf("a static port released from its bridge is restated as %v", static)
	}
	cluster, catalog = addressedFixture("")
	if program, err = Render(cluster, catalog); err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"node-a", "node-b"} {
		if port := revertedInterface(t, program, node, "eth1"); port == nil || port["state"] != "up" {
			t.Fatalf("a declared plain bridge port on %s is not restated by the revert: %v", node, port)
		}
	}
}

func TestTheRevertRestoresForwardingFromTheClusterMode(t *testing.T) {
	if priorForwarding(clusterFixture()) {
		t.Fatal("a cluster with the default ipForwarding mode restores forwarding on")
	}
	global := clusterFixture()
	global = global.WithSpec(global.Spec().With("networking", global.Spec().Get("networking").With("ovnKubernetesConfig", mapping(field("gatewayConfig", mapping(field("ipForwarding", text("Global"))))))))
	if !priorForwarding(global) {
		t.Fatal("a cluster with ipForwarding Global restores forwarding off")
	}
}

func TestEachEnactmentEndsAtOnceWhenNmstateAbortsIt(t *testing.T) {
	program, err := Render(clusterFixture(), noMachines)
	if err != nil {
		t.Fatal(err)
	}
	for _, revert := range program.Reverts {
		for _, target := range revert.Enacted {
			if !slices.Contains(target.FailOn, co.Failure{Type: "Aborted", Status: "True"}) || !slices.Contains(target.FailOn, co.Failure{Type: "Failing", Status: "True"}) {
				t.Fatalf("the enactment of %s fails only on %+v", revert.Object.Name, target.FailOn)
			}
		}
	}
}

func TestEachRevertAsksNmstateAgainThroughMaxUnavailableAndNamesALeftNode(t *testing.T) {
	program, err := Render(clusterFixture(), noMachines)
	if err != nil {
		t.Fatal(err)
	}
	for _, revert := range program.Reverts {
		retrigger := revert.Retrigger
		if retrigger == nil || retrigger.Path != "spec.maxUnavailable" || len(retrigger.Values) != 2 || string(retrigger.Values[0]) != `1` || string(retrigger.Values[1]) != `"100%"` {
			t.Fatalf("the revert of %s re-triggers nmstate through %+v", revert.Object.Name, retrigger)
		}
		for _, target := range revert.Enacted {
			if target.Unmatched == nil || *target.Unmatched != (co.Failure{Type: "Ignored", Status: "True", Reason: "NoMatchingNode"}) {
				t.Fatalf("the enactment of %s names no policy matching no node: %+v", revert.Object.Name, target.Unmatched)
			}
		}
	}
}

func TestTheRevertKeepsTheForwardingAMachineDeclares(t *testing.T) {
	cluster, catalog := addressedFixture("bridge")
	cluster = cluster.WithSpec(cluster.Spec().With("networking", mapping()))
	objects := []api.Object{}
	for _, o := range catalog.Objects() {
		if o.Kind() == api.Machine && o.Name() == "machine-b" {
			ipv4 := mapping(field("enabled", api.BoolValue(true)), field("dhcp", api.BoolValue(false)), field("forwarding", api.BoolValue(true)))
			forwarded := mapping(field("name", text("eth1")), field("type", text("ethernet")), field("ipv4", ipv4))
			install := mapping(field("name", text("eth0")), field("type", text("ethernet")))
			network := o.Spec().Get("network")
			addresses := append(network.Get("addresses").Items(), mapping(field("name", text("host-4")), field("address", text("198.51.100.13")), field("interface", text("eth1"))))
			network = network.With("addresses", api.ListValue(addresses...))
			o = o.WithSpec(o.Spec().With("network", network.With("inline", mapping(field("nmstate", mapping(field("interfaces", api.ListValue(install, forwarded))))))))
			if native, issues := machine.ComposeNetwork(o, catalog); len(issues) != 0 || !native.Present() {
				t.Fatalf("the forwarding Machine composes %v: %v", native, issues)
			}
		}
		objects = append(objects, o)
	}
	program, err := RenderForwarding(cluster, api.NewCatalog(objects), []string{"eth1"})
	if err != nil {
		t.Fatal(err)
	}
	declared, _ := revertedInterface(t, program, "node-b", "eth1")["ipv4"].(map[string]any)
	restored, _ := revertedInterface(t, program, "node-a", "eth1")["ipv4"].(map[string]any)
	if declared["forwarding"] != true || restored["forwarding"] != false {
		t.Fatalf("the revert restates forwarding %v where the Machine declares it on and %v where it declares none", declared["forwarding"], restored["forwarding"])
	}
}
