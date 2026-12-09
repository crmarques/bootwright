package hostfirewall

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const (
	firewallHostKey  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	firewallApplyOp  = "op-0123456789abcdef0123456789abcdef"
	firewallVIPCIDR  = "198.51.100.60/32"
	firewallPublish  = "ceph-ingress-rgw"
	firewallInstall  = "os-install-rhel-01"
	firewallMachine  = "rhel-01"
	firewallEnabled  = true
	firewallDisabled = false
)

func firewallProfile(enabled bool) api.Object {
	return installProfile(field("customizations", api.MapValue(
		field("localization", api.MapValue(text("language", "en_US.UTF-8"), text("keyboard", "us"), text("timezone", "Etc/UTC"))),
		field("packages", api.MapValue(text("environment", "minimal"), field("install", api.StringList("chrony", "firewalld")))),
		field("services", api.MapValue(field("enabled", api.StringList("chronyd", "firewalld")))),
		field("security", api.MapValue(field("selinux", api.MapValue(text("mode", "enforcing"))), field("firewall", api.MapValue(field("enabled", api.BoolValue(enabled)))))),
	)))
}

func ingressRequirement(machine string) HostPortRequirement {
	return HostPortRequirement{Machine: machine, Publisher: firewallPublish, Exposure: machineref.ExposureService, Open: machineref.OpenOperatorAccess, Networks: []string{firewallVIPCIDR},
		Protocols: []string{"vrrp"}, Ports: []HostPort{{Number: 443, Transport: "tcp"}, {Number: 29443, Transport: "tcp"}}}
}

func firewallInput(catalog api.Catalog, verb reconciliation.Verb) lifecycle.PlanInput {
	return lifecycle.PlanInput{Verb: verb, State: compilation.NewState(catalog, catalog, nil), Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}}
}

func staticPorts(requirements ...HostPortRequirement) HostPortRequirements {
	return func(api.Catalog) ([]HostPortRequirement, error) { return requirements, nil }
}

func firewallPlan(t *testing.T, catalog api.Catalog, ports HostPortRequirements) lifecycle.CapabilityPlan {
	t.Helper()
	plan, err := New(nil).WithHostPorts(ports).Plan(context.Background(), firewallInput(catalog, reconciliation.Apply))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return plan
}

func TestAContextWithoutHostPortRequirementsPlansNoFirewallBlock(t *testing.T) {
	catalog := labCatalog(firewallProfile(firewallEnabled))
	for name, ports := range map[string]HostPortRequirements{"unbound": nil, "empty": staticPorts()} {
		if plan := firewallPlan(t, catalog, ports); len(plan.Definitions) != 0 || len(plan.Secrets) != 0 {
			t.Fatalf("%s: plan = %+v", name, plan)
		}
	}
}

func TestOnlyAnInstalledMachineWithItsFirewallEnabledRealizesHostPorts(t *testing.T) {
	enabled := labCatalog(firewallProfile(firewallEnabled))
	for name, test := range map[string]struct {
		catalog api.Catalog
		machine string
		want    bool
	}{
		"enabled":  {enabled, firewallMachine, true},
		"disabled": {labCatalog(firewallProfile(firewallDisabled)), firewallMachine, false},
		"absent":   {labCatalog(), firewallMachine, false},
		"provided": {labCatalog(firewallProfile(firewallEnabled), guest(field("os", api.MapValue(field("provided", api.MapValue()))))), firewallMachine, false},
		"unknown":  {enabled, "metal-09", false},
	} {
		if got := RealizesHostPorts(test.catalog, test.machine); got != test.want {
			t.Errorf("%s: realizes = %v", name, got)
		}
		if plan := firewallPlan(t, test.catalog, staticPorts(ingressRequirement(test.machine))); (len(plan.Definitions) == 1) != test.want {
			t.Errorf("%s: plan = %+v", name, plan.Definitions)
		}
	}
}

func TestTheFirewallBlockWaitsForTheInstallationAndFreezesOneServicePerPublisher(t *testing.T) {
	other := ingressRequirement(firewallMachine)
	other.Publisher, other.Protocols, other.Ports = "ceph-ingress-nfs", nil, []HostPort{{Number: 2049, Transport: "tcp"}}
	plan := firewallPlan(t, labCatalog(firewallProfile(firewallEnabled)), staticPorts(ingressRequirement(firewallMachine), other))
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %+v", plan.Definitions)
	}
	definition := plan.Definitions[0]
	if definition.ID != "os-firewall-rhel-01" || definition.Kind != installation.Kind || definition.Object != firewallMachine || definition.Stage != reconciliation.StageMachines ||
		definition.Implementation != FirewallImplementation || definition.ContentDigest != FirewallContentDigest() {
		t.Fatalf("definition = %+v", definition)
	}
	if want := []reconciliation.ObjectRef{{Kind: installation.Kind, Object: firewallMachine, Family: installation.InstallFamily}}; !slices.Equal(definition.Requires, want) {
		t.Fatalf("requires = %v", definition.Requires)
	}
	ctx := context.Background()
	if err := New(nil).ProveBinding(ctx, testContext, reconciliation.Block{BlockDefinition: definition}, nil); err != nil {
		t.Fatalf("installed firewall host must rely on its installation: %v", err)
	}
	if err := New(nil).ProveBinding(ctx, testContext, reconciliation.Block{}, nil); err == nil {
		t.Fatal("invalid firewall request admitted")
	}
	request, err := DecodeFirewallRequest(definition.Request)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	install, _ := onlyRequest(t, labCatalog(firewallProfile(firewallEnabled)))
	if request.Address != install.Address || request.User != install.User || request.FleetKeyRef != install.FleetKeyRef || request.Placement != install.Placement {
		t.Fatalf("connection = %+v", request)
	}
	if len(request.Services) != 2 || request.Services[0].Publisher != "ceph-ingress-nfs" || request.Services[1].Name != "bootwright-lab-ceph-ingress-rgw" ||
		!slices.Equal(request.Services[1].Protocols, []string{"vrrp"}) || len(request.Services[1].Ports) != 2 {
		t.Fatalf("services = %+v", request.Services)
	}
	if !slices.Contains(plan.Secrets, install.FleetKeyRef) {
		t.Fatalf("secrets = %v", plan.Secrets)
	}
}

func TestTheFirewallOrdersBetweenTheInstallationAndItsConsumer(t *testing.T) {
	catalog := labCatalog(firewallProfile(firewallEnabled))
	install, err := installation.New(nil).WithMedia(labMedia()).Plan(context.Background(), firewallInput(catalog, reconciliation.Apply))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	firewall := firewallPlan(t, catalog, staticPorts(ingressRequirement(firewallMachine)))
	definitions := realizing(slices.DeleteFunc(slices.Clone(install.Definitions[0].Requires), func(reference reconciliation.ObjectRef) bool { return reference.Kind == installation.Kind }))
	definitions = append(definitions, reconciliation.BlockDefinition{ID: "machine-rhel-01", Description: "realize rhel-01", Stage: reconciliation.StageMachines,
		Kind: installation.Kind, Object: firewallMachine, Implementation: "placeholder", Family: substrate.MachineFamily, ContentDigest: strings.Repeat("a", 64), Request: json.RawMessage(`{"machine":1}`)})
	definitions = append(definitions, reconciliation.BlockDefinition{ID: "storage-consumer", Description: "consume rhel-01", Stage: reconciliation.StageClusters,
		Requires: []reconciliation.ObjectRef{{Kind: installation.Kind, Object: firewallMachine}}, Kind: "CephCluster", Object: "ceph", Implementation: "placeholder",
		ContentDigest: strings.Repeat("b", 64), Request: json.RawMessage(`{"cluster":1}`)})
	definitions = append(definitions, install.Definitions[0], firewall.Definitions[0])
	plan, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	dependencies := map[string][]string{}
	for _, block := range plan.Blocks {
		dependencies[block.ID] = block.Dependencies
	}
	if slices.Contains(dependencies[firewallInstall], "os-firewall-rhel-01") || !slices.Equal(dependencies["os-firewall-rhel-01"], []string{firewallInstall}) {
		t.Fatalf("dependencies = %v", dependencies)
	}
	if !slices.Contains(dependencies["storage-consumer"], "os-firewall-rhel-01") || !slices.Contains(dependencies["storage-consumer"], firewallInstall) {
		t.Fatalf("consumer dependencies = %v", dependencies["storage-consumer"])
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	order := []string{}
	for _, block := range inverse.Blocks {
		order = append(order, block.ID)
	}
	if slices.Index(order, "storage-consumer") > slices.Index(order, "os-firewall-rhel-01") || slices.Index(order, "os-firewall-rhel-01") > slices.Index(order, firewallInstall) ||
		slices.Index(order, firewallInstall) > slices.Index(order, "machine-rhel-01") {
		t.Fatalf("removal order = %v", order)
	}
}

func TestAFirewallServiceNameStaysBoundedForTheLongestNames(t *testing.T) {
	longContext := strings.Repeat("c", 63)
	longPublisher := strings.Repeat("p", 63)
	names := map[string]bool{}
	for _, publisher := range []string{longPublisher, longPublisher[:62] + "q", "ceph.ingress.rgw", firewallPublish} {
		for _, contextName := range []string{longContext, testContext} {
			name := FirewallServiceName(contextName, publisher)
			if len(name) > 63 || !firewallName.MatchString(name) {
				t.Fatalf("%s/%s: name %q", contextName, publisher, name)
			}
			names[name] = true
		}
	}
	if len(names) != 8 {
		t.Fatalf("names = %v", names)
	}
	if FirewallServiceName(testContext, firewallPublish) != "bootwright-lab-ceph-ingress-rgw" {
		t.Fatal(FirewallServiceName(testContext, firewallPublish))
	}
	if FirewallServiceName(testContext, "ceph.ingress.rgw") == FirewallServiceName(testContext, "ceph-ingress-rgw") {
		t.Fatal("a dotted publisher collides with its dashed spelling")
	}
}

func TestAnInvalidRequirementRefusesBeforeAnyBlock(t *testing.T) {
	catalog := labCatalog(firewallProfile(firewallEnabled))
	for name, change := range map[string]func(*HostPortRequirement){
		"no network":    func(r *HostPortRequirement) { r.Networks = nil },
		"host bits":     func(r *HostPortRequirement) { r.Networks = []string{"198.51.100.7/24"} },
		"subnet first":  func(r *HostPortRequirement) { r.Networks = []string{"198.51.100.0/24", firewallVIPCIDR} },
		"v6 subnet":     func(r *HostPortRequirement) { r.Networks = []string{"2001:db8::/64"} },
		"no admission":  func(r *HostPortRequirement) { r.Ports, r.Protocols = nil, nil },
		"bad transport": func(r *HostPortRequirement) { r.Ports = []HostPort{{Number: 443, Transport: "sctp"}} },
		"port zero":     func(r *HostPortRequirement) { r.Ports = []HostPort{{Number: 0, Transport: "tcp"}} },
		"bad protocol":  func(r *HostPortRequirement) { r.Protocols = []string{"VRRP"} },
		"no publisher":  func(r *HostPortRequirement) { r.Publisher = "" },
	} {
		requirement := ingressRequirement(firewallMachine)
		change(&requirement)
		if _, err := New(nil).WithHostPorts(staticPorts(requirement)).Plan(context.Background(), firewallInput(catalog, reconciliation.Apply)); err == nil {
			t.Errorf("%s: planned", name)
		}
	}
	if _, err := New(nil).WithHostPorts(staticPorts(ingressRequirement(firewallMachine), ingressRequirement(firewallMachine))).Plan(context.Background(), firewallInput(catalog, reconciliation.Apply)); err == nil {
		t.Error("a repeated publisher planned")
	}
	for networks, admitted := range map[string]bool{
		firewallVIPCIDR: true, firewallVIPCIDR + " 198.51.100.0/24": true, "2001:db8::60/128 2001:db8::/64": true,
		"198.51.100.0/24": false, "198.51.100.0/24 " + firewallVIPCIDR: false, "2001:db8::/64": false,
	} {
		service := FirewallService{Name: "bootwright-lab-p", Networks: strings.Fields(networks), Protocols: []string{"vrrp"}, Publisher: "p"}
		if err := validService(service); (err == nil) != admitted {
			t.Errorf("%s: admitted = %v", networks, err == nil)
		}
	}
}

func TestTheFirewallClaimsEachMachineItPlansABlockFor(t *testing.T) {
	catalog := labCatalog(firewallProfile(firewallEnabled))
	if claimed := New(nil).Claimed(catalog); claimed != nil {
		t.Fatalf("unbound claims = %v", claimed)
	}
	capability := New(nil).WithHostPorts(staticPorts(ingressRequirement(firewallMachine), ingressRequirement("metal-09")))
	if claimed := capability.Claimed(catalog); !slices.Equal(claimed, []string{"Machine/" + firewallMachine}) {
		t.Fatalf("claims = %v", claimed)
	}
	if claimed := capability.Claimed(labCatalog(firewallProfile(firewallDisabled))); len(claimed) != 0 {
		t.Fatalf("a disabled firewall claimed %v", claimed)
	}
}

func firewallBlock(t *testing.T) reconciliation.Block {
	t.Helper()
	plan := firewallPlan(t, labCatalog(firewallProfile(firewallEnabled)), staticPorts(ingressRequirement(firewallMachine)))
	if _, err := reconciliation.NewPlan(reconciliation.Apply, plan.Definitions[:1:1]); err == nil {
		t.Fatal("a firewall block without its installation was accepted")
	}
	definition := plan.Definitions[0]
	definition.Requires = nil
	frozen, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{definition})
	if err != nil {
		t.Fatal(err)
	}
	return frozen.Blocks[0]
}

func installationProof(t *testing.T) lifecycle.BlockEvidence {
	t.Helper()
	request := pinnedRequest(t, labCatalog(firewallProfile(firewallEnabled)))
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("1", 64)
	marker, err := installation.MarkerFor(request, digest)
	if err != nil {
		t.Fatal(err)
	}
	evidence, _ := json.Marshal(installation.Evidence{Address: installation.NewAddressText(request.Address), HostKey: installation.NewGuestText(firewallHostKey), Image: true, Marker: installation.NewGuestText(string(marker)), Postcondition: true, Power: "On", Reachable: true,
		Request: installation.Digest(digest), Tree: true, TreeContent: true, TreeIdentity: installation.Digest(dvdDigest), Network: true, NetworkReading: installation.NetworkCompared, NetworkReboot: true, NetworkDifferences: []installation.NetworkDifference{}, Update: installation.UpdateEvidence{State: updateNone}, SELinux: request.Requires.SELinux, OS: installation.OSEvidence{ID: "rhel", VersionID: installation.OSToken(request.ExpectedRelease)}})
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: firewallInstall, Kind: installation.Kind, Object: firewallMachine, Implementation: installation.Implementation, Request: canonical}, RequestDigest: digest}
	return lifecycle.BlockEvidence{Block: block, Kind: installation.Kind, Object: firewallMachine, Implementation: installation.Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidence}
}

func firewallExecution(t *testing.T, block reconciliation.Block) lifecycle.Execution {
	t.Helper()
	return lifecycle.Execution{Context: testContext, Operation: firewallApplyOp, ApplyOperation: firewallApplyOp, Attempt: 1, Block: block,
		ApplyProved: []lifecycle.BlockEvidence{installationProof(t)}}
}

func firewallServiceEvidence(t *testing.T, block reconciliation.Block, state string) FirewallEvidence {
	t.Helper()
	request, err := DecodeFirewallRequest(block.Request)
	if err != nil {
		t.Fatal(err)
	}
	_, digests, err := firewallContents(request, FirewallMark(testContext, block.ID, firewallApplyOp))
	if err != nil {
		t.Fatal(err)
	}
	evidence := FirewallEvidence{Ready: true, Request: block.RequestDigest, Version: FirewallEvidenceVersion}
	for _, service := range request.Services {
		entry := FirewallServiceEvidence{Name: service.Name, State: firewallAbsent, Memberships: []FirewallMembership{}}
		switch state {
		case "complete":
			entry = FirewallServiceEvidence{Name: service.Name, State: firewallOwned, Digest: digests[service.Name], Covered: true, Memberships: []FirewallMembership{{Interface: "enp1s0", Zone: "public"}}}
		case "written":
			entry = FirewallServiceEvidence{Name: service.Name, State: firewallOwned, Digest: digests[service.Name], Memberships: []FirewallMembership{}}
		case "drifted":
			entry = FirewallServiceEvidence{Name: service.Name, State: firewallOwned, Digest: strings.Repeat("e", 64), Covered: true, Memberships: []FirewallMembership{{Interface: "enp1s0", Zone: "public"}}}
		case "foreign":
			entry = FirewallServiceEvidence{Name: service.Name, State: "foreign", Digest: strings.Repeat("e", 64), Memberships: []FirewallMembership{}}
		case "orphaned":
			entry.Memberships = []FirewallMembership{{Zone: "public"}}
		}
		evidence.Services = append(evidence.Services, entry)
	}
	return evidence
}

func TestFirewallEvidenceReadsEachObservationForItsVerb(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	_, digests, _ := firewallContents(request, FirewallMark(testContext, block.ID, firewallApplyOp))
	for state, want := range map[string][2]reconciliation.EffectState{
		"complete": {reconciliation.EffectCompleted, reconciliation.EffectNoEffect},
		"absent":   {reconciliation.EffectNoEffect, reconciliation.EffectCompleted},
		"written":  {reconciliation.EffectPartial, reconciliation.EffectPartial},
		"drifted":  {reconciliation.EffectPartial, reconciliation.EffectPartial},
		"foreign":  {reconciliation.EffectUnknown, reconciliation.EffectUnknown},
		"orphaned": {reconciliation.EffectUnknown, reconciliation.EffectUnknown},
	} {
		evidence := firewallServiceEvidence(t, block, state)
		if got := firewallEffect(evidence, request, digests, false); got != want[0] {
			t.Errorf("%s apply: %s", state, got)
		}
		if got := firewallEffect(evidence, request, digests, true); got != want[1] {
			t.Errorf("%s removal: %s", state, got)
		}
	}
	other := firewallServiceEvidence(t, block, "complete")
	if _, err := decodeFirewallEvidence(mustJSON(t, other), strings.Repeat("9", 64)); err == nil {
		t.Error("evidence of another request was read")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAFirewallApplyHandsTheGuestItsServicesAndProvesThem(t *testing.T) {
	block := firewallBlock(t)
	complete := firewallServiceEvidence(t, block, "complete")
	complete.Postcondition = true
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, complete)}}
	result, err := New(runner).Apply(context.Background(), firewallExecution(t, block))
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("result = %+v, %v", result, diagnostics.Of(err))
	}
	sent := runner.requests[0]
	if sent.Implementation != FirewallImplementation || sent.Operation != "apply" || sent.Variable != firewallVariable {
		t.Fatalf("request = %+v", sent)
	}
	mark := FirewallMark(testContext, block.ID, firewallApplyOp)
	if sent.MaterialValues["mark"] != mark || sent.MaterialValues["hostKey"] != firewallHostKey {
		t.Fatalf("values = %v", sent.MaterialValues)
	}
	var services []struct {
		Content  string   `json:"content"`
		Name     string   `json:"name"`
		Networks []string `json:"networks"`
	}
	if err := json.Unmarshal([]byte(sent.MaterialValues["services"]), &services); err != nil || len(services) != 1 {
		t.Fatalf("services = %s", sent.MaterialValues["services"])
	}
	want := "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<service>\n  <short>bootwright-lab-ceph-ingress-rgw</short>\n  <description>" + mark +
		"</description>\n  <port protocol=\"tcp\" port=\"443\"/>\n  <port protocol=\"tcp\" port=\"29443\"/>\n  <protocol value=\"vrrp\"/>\n</service>\n"
	if services[0].Content != want || !slices.Equal(services[0].Networks, []string{firewallVIPCIDR}) {
		t.Fatalf("content = %q", services[0].Content)
	}
	for _, reason := range []string{"host-firewall-foreign", "host-firewall-no-interface", "host-firewall-inactive", "host-firewall-failed"} {
		if sent.Refusals[reason] == nil {
			t.Errorf("no refusal for %s", reason)
		}
	}
	for state := range map[string]bool{"written": true, "drifted": true, "absent": true} {
		evidence := firewallServiceEvidence(t, block, state)
		evidence.Postcondition = true
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, evidence)}}
		if result, err := New(runner).Apply(context.Background(), firewallExecution(t, block)); err == nil || result.Outcome != reconciliation.OutcomeUnknown {
			t.Errorf("%s: apply accepted %+v", state, result)
		}
	}
}

func TestAFirewallRefusesWithoutTheInstallationsProvedHostKey(t *testing.T) {
	block := firewallBlock(t)
	execution := firewallExecution(t, block)
	execution.ApplyProved = nil
	runner := &fakeRunner{}
	if _, err := New(runner).Apply(context.Background(), execution); err == nil || len(runner.requests) != 0 {
		t.Fatalf("applied without the installation proof: %v", err)
	}
	execution = firewallExecution(t, block)
	execution.ApplyOperation = ""
	if _, err := New(runner).Apply(context.Background(), execution); err == nil || len(runner.requests) != 0 {
		t.Fatal("applied without an apply operation to mark the services with")
	}
}

func TestAFirewallObservationAndRemovalReadTheGuest(t *testing.T) {
	block := firewallBlock(t)
	for state, want := range map[string]reconciliation.EffectState{"complete": reconciliation.EffectCompleted, "written": reconciliation.EffectPartial, "absent": reconciliation.EffectNoEffect} {
		runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mustJSON(t, firewallServiceEvidence(t, block, state))}}
		observation, err := New(runner).Observe(context.Background(), firewallExecution(t, block))
		if err != nil || observation.Effect != want || runner.requests[0].Operation != "observe" {
			t.Errorf("%s: observation = %+v, %v", state, observation, err)
		}
	}
	removed := firewallServiceEvidence(t, block, "absent")
	removed.Absent, removed.Postcondition = true, true
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, removed)}}
	execution := firewallExecution(t, block)
	var receipt json.RawMessage
	execution.PrepareRemoval = func(_ context.Context, saved json.RawMessage) error {
		receipt = slices.Clone(saved)
		return nil
	}
	result, err := New(runner).Destroy(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || runner.requests[0].Operation != "destroy" {
		t.Fatalf("destroy = %+v, %v", result, diagnostics.Of(err))
	}
	if len(receipt) == 0 || string(result.Evidence) != string(receipt) {
		t.Fatalf("receipt %s, evidence %s", receipt, result.Evidence)
	}
	execution.RemovalPreparations = []json.RawMessage{receipt}
	if _, err := New(runner).Destroy(context.Background(), execution); err != nil || len(runner.requests) != 1 {
		t.Fatalf("retry repeated guest cleanup: runs %d, %v", len(runner.requests), err)
	}
	execution.RemovalPreparations = nil
	left := firewallServiceEvidence(t, block, "written")
	left.Absent, left.Postcondition = true, true
	runner = &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, left)}}
	if result, err := New(runner).Destroy(context.Background(), execution); err == nil || result.Outcome != reconciliation.OutcomeUnknown {
		t.Fatalf("a destroy that left an owned service completed: %+v", result)
	}
}

func TestAFirewallRetiredWithItsMachineContactsNoGuest(t *testing.T) {
	block := firewallBlock(t)
	execution := firewallExecution(t, block)
	execution.RetiredWithHosts = true
	runner := &fakeRunner{}
	capability := New(runner)
	result, err := capability.Destroy(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("retire = %+v, %v", result, err)
	}
	observation, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil || observation.Effect != reconciliation.EffectCompleted || len(runner.requests) != 0 {
		t.Fatalf("observation = %+v, %v, runs %d", observation, err, len(runner.requests))
	}
	quiescence, err := capability.Quiescent(context.Background(), lifecycle.Probe{Block: block, RetiredWithHosts: true})
	if err != nil || !quiescence.Settled() {
		t.Fatalf("quiescence = %+v", quiescence)
	}
	facts, err := capability.Facts(block)
	if hosts := facts.Machines(lifecycle.RunsOn); err != nil || !slices.Equal(hosts, []string{firewallMachine}) || !facts.Bound || !facts.OnlineRemoval {
		t.Fatalf("hosts = %v, %v", hosts, err)
	}
}

func TestAFirewallRefusalNamesTheServiceItsDetailNames(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	refusals := firewallRefusals(testContext, request, false)
	type detailed interface{ WithDetail(string) error }
	for reason, want := range map[string]string{
		"host-firewall-foreign":      "holds a firewalld service bootwright-lab-ceph-ingress-rgw this context did not write",
		"host-firewall-no-interface": "has no interface whose network holds " + firewallVIPCIDR,
	} {
		message := diagnostics.Of(refusals[reason].(detailed).WithDetail("bootwright-lab-ceph-ingress-rgw"))[0].Message
		if !strings.Contains(message, want) {
			t.Errorf("%s: %s", reason, message)
		}
		if unknown := diagnostics.Of(refusals[reason].(detailed).WithDetail("other"))[0].Message; strings.Contains(unknown, "bootwright-lab") {
			t.Errorf("%s: an unknown detail named a service: %s", reason, unknown)
		}
	}
	if message := diagnostics.Of(refusals["host-firewall-failed"].(detailed).WithDetail("$(rm)"))[0].Message; !strings.HasSuffix(message, ": unknown") {
		t.Errorf("failed: %s", message)
	}
}

func TestTheSSHPolicyStateDecidesTheEffectOfAnSSHOnlyBlock(t *testing.T) {
	request := FirewallRequest{SSHSources: []string{"192.0.2.0/24"}}
	for _, tc := range []struct {
		policy  string
		removal bool
		want    reconciliation.EffectState
	}{
		{"ready", false, reconciliation.EffectCompleted},
		{"absent", false, reconciliation.EffectNoEffect},
		{"drifted", false, reconciliation.EffectPartial},
		{"", false, reconciliation.EffectUnknown},
		{"ready", true, reconciliation.EffectNoEffect},
		{"absent", true, reconciliation.EffectCompleted},
		{"drifted", true, reconciliation.EffectPartial},
		{"", true, reconciliation.EffectUnknown},
	} {
		evidence := FirewallEvidence{Ready: true, SSHPolicy: tc.policy}
		if got := firewallEffect(evidence, request, nil, tc.removal); got != tc.want {
			t.Errorf("sshPolicy %q, removal %v: %v, want %v", tc.policy, tc.removal, got, tc.want)
		}
	}
	if got := firewallEffect(FirewallEvidence{Ready: true, SSHPolicy: "ready"}, FirewallRequest{}, nil, false); got != reconciliation.EffectUnknown {
		t.Errorf("a policy state with no frozen sources: %v, want unknown", got)
	}
}

func TestAFirewallRefusalReasonRaisesItsStopCode(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	refusals := firewallRefusals(testContext, request, false)
	type detailed interface{ WithDetail(string) error }
	for reason, code := range map[string]string{
		"host-firewall-foreign":      "firewall.foreign-service",
		"host-firewall-no-interface": "firewall.no-interface",
		"host-firewall-inactive":     "firewall.inactive",
		"host-firewall-failed":       "firewall.change-refused",
	} {
		refused := refusals[reason]
		if with, ok := refused.(detailed); ok {
			refused = with.WithDetail("bootwright-lab-ceph-ingress-rgw")
		}
		if got := diagnostics.Of(refused)[0].Code; got != code {
			t.Errorf("%s raises %s, want %s", reason, got, code)
		}
	}
}

func TestAFirewallRemovalRefusalNamesDestroyAsItsRemedy(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	type detailed interface{ WithDetail(string) error }
	for removal, verb := range map[bool]string{false: "bootwright apply --context ", true: "bootwright destroy --context "} {
		refusals := firewallRefusals(testContext, request, removal)
		for _, reason := range []string{"host-firewall-foreign", "host-firewall-inactive", "host-firewall-failed"} {
			refused := refusals[reason]
			if with, ok := refused.(detailed); ok {
				refused = with.WithDetail("bootwright-lab-ceph-ingress-rgw")
			}
			if remedy := diagnostics.Of(refused)[0].Remediation; !strings.HasSuffix(remedy, "then run "+verb+testContext+" again") {
				t.Errorf("removal %v %s: %s", removal, reason, remedy)
			}
		}
	}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "unchanged", Evidence: mustJSON(t, firewallServiceEvidence(t, block, "absent"))}}
	if _, err := New(runner).ObserveRemoval(context.Background(), firewallExecution(t, block)); err != nil {
		t.Fatal(err)
	}
	if remedy := diagnostics.Of(runner.requests[0].Refusals["host-firewall-inactive"])[0].Remediation; !strings.Contains(remedy, "bootwright destroy") {
		t.Errorf("observing a removal names %s", remedy)
	}
}

func TestTheFirewallMarkSpellsItsContextBlockAndApplyOperation(t *testing.T) {
	if mark := FirewallMark("context", FirewallBlockID("machine"), "operation"); mark != "bootwright-host-firewall context=context block=os-firewall-machine apply=operation" {
		t.Fatalf("mark = %q", mark)
	}
}

func TestExplicitProvidedFirewallPlansWithoutAnInstallationAndRequiresDaemonReadiness(t *testing.T) {
	objects := labCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "controller" {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.StringValue("managed"), "firewall", "management"))
		}
	}
	catalog := api.NewCatalog(objects)
	plan := firewallPlan(t, catalog, staticPorts())
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %+v", plan.Definitions)
	}
	definition := plan.Definitions[0]
	request, err := DecodeFirewallRequest(definition.Request)
	if err != nil || !request.Direct || !request.Placement.Local() || definition.Stage != reconciliation.StageInfrastructureServices || len(definition.Requires) != 0 || len(request.Services) != 0 || len(plan.Secrets) != 0 {
		t.Fatalf("provided host: %+v, %+v, %v", definition, request, err)
	}
	block := reconciliation.Block{BlockDefinition: definition, RequestDigest: strings.Repeat("1", 64)}
	if loci := New(nil).Loci(block); len(loci) != 0 {
		t.Fatalf("the controller's own firewall offers %+v", loci)
	}
	if loci := New(nil).Loci(firewallBlock(t)); len(loci) != 0 {
		t.Fatalf("an installed Machine's firewall offers %+v", loci)
	}
	evidence := FirewallEvidence{Ready: true, Request: block.RequestDigest, Version: FirewallEvidenceVersion, Postcondition: true,
		Services: []FirewallServiceEvidence{}, Packages: provedPackages()}
	runner := &fakeRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: mustJSON(t, evidence)}}
	execution := lifecycle.Execution{Context: testContext, OwnershipID: preparationOwnership, ApplyOperation: firewallApplyOp, Block: block}
	result, err := New(runner).Apply(context.Background(), execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged || len(runner.requests) != 1 {
		t.Fatalf("apply = %+v, %v", result, diagnostics.Of(err))
	}
	if runner.requests[0].MaterialValues["hostKey"] != "" || runner.requests[0].MaterialValues["ledgerOwnership"] != preparationOwnership {
		t.Fatalf("the provided firewall preparation asked %v", runner.requests[0].MaterialValues)
	}
	evidence.Ready = false
	runner.result.Evidence = mustJSON(t, evidence)
	if _, err := New(runner).Apply(context.Background(), execution); err == nil {
		t.Fatal("accepted an unready daemon")
	}
	evidence.Ready = true
	evidence.Packages[1].Signer = "unknown"
	runner.result.Evidence = mustJSON(t, evidence)
	if _, err := New(runner).Apply(context.Background(), execution); err == nil {
		t.Fatal("accepted a ready daemon with an unproved package signer")
	}
}

func provedPackages() []FirewallPackageEvidence {
	return []FirewallPackageEvidence{
		{Name: "firewalld", Version: "0:1.2.3-1.noarch", Signer: "abcdef0123456789"},
		{Name: "nftables", Version: "1:2.3.4-2.x86_64", Signer: "abcdef0123456789"},
	}
}

func TestAFirewallRequestFreezesItsWorkerSession(t *testing.T) {
	plan := firewallPlan(t, labCatalog(firewallProfile(firewallEnabled)), staticPorts(ingressRequirement(firewallMachine)))
	request, err := DecodeFirewallRequest(plan.Definitions[0].Request)
	if err != nil || request.Budgets.Session != 300 {
		t.Fatalf("budgets %+v (%v)", request.Budgets, diagnostics.Of(err))
	}
	request.Budgets.Session = 900
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeFirewallRequest(canonical); err == nil {
		t.Fatal("a firewall request freezing another session decoded")
	}
}

func TestTheFirewallSessionAndDeadlineAreFrozen(t *testing.T) {
	if firewallDeadline != 10*time.Minute || firewallSession != 300*time.Second {
		t.Fatalf("bounds %s for a %s firewall session", firewallDeadline, firewallSession)
	}
}

func TestSSHSourcesPlanAFilterWithoutListenerGrants(t *testing.T) {
	policy := func(ref string) api.FieldValue {
		return field("firewall", api.MapValue(field("ssh", api.MapValue(field("allowedSources", api.ListValue(
			api.MapValue(field("machine", api.MapValue(text("machineRef", ref), text("addressRef", "egress")))),
			api.MapValue(text("cidr", "2001:db8:4::/64")),
		))))))
	}
	controller, _ := labCatalog().Find(api.Machine, "controller")
	addresses := controller.Spec().Get("network", "addresses").Items()
	addresses = append(addresses, api.MapValue(text("name", "egress"), text("address", "192.0.2.12")))
	controller = controller.WithSpec(controller.Spec().WithPath(api.ListValue(addresses...), "network", "addresses"))
	provided := controller.WithSpec(controller.Spec().WithPath(api.StringValue("managed"), "firewall", "management").
		WithPath(policy("controller").Value.Get("ssh"), "firewall", "ssh"))
	for _, tc := range []struct {
		catalog api.Catalog
		blocks  int
		direct  bool
	}{
		{labCatalog(firewallProfile(firewallDisabled), controller, guest(policy("controller"))), 1, false},
		{api.NewCatalog([]api.Object{provided}), 2, true},
	} {
		blocks := firewallPlan(t, tc.catalog, staticPorts()).Definitions
		if len(blocks) != tc.blocks {
			t.Fatalf("planned %d blocks, want %d", len(blocks), tc.blocks)
		}
		request, err := DecodeFirewallRequest(blocks[len(blocks)-1].Request)
		if err != nil || request.Direct != tc.direct || request.Preparation || len(request.Services) != 0 ||
			!slices.Equal(request.SSHSources, []string{"192.0.2.12/32", "2001:db8:4::/64"}) {
			t.Fatalf("request %+v, error %v", request, err)
		}
	}
}

func TestAnUnprovedSSHSourceAdmissionNamesItsOwnMessageAndRemedy(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	type detailed interface{ WithDetail(string) error }
	request.SSHSources = []string{"192.0.2.0/24"}
	reported := diagnostics.Of(firewallRefusals(testContext, request, false)["host-firewall-failed"].(detailed).WithDetail("ssh-admission"))[0]
	machine := "Machine/" + request.Identity.Object
	if reported.Message != "SSH source admission on "+machine+" could not be proved" ||
		reported.Remediation != "verify the connected peer is in spec.firewall.ssh.allowedSources and check the system sshd listeners and the SSH ingress unit journal on "+machine+", then run bootwright apply --context "+testContext+" again" {
		t.Fatalf("ssh-admission = %#v", reported)
	}
	request.SSHSources = nil
	if message := diagnostics.Of(firewallRefusals(testContext, request, false)["host-firewall-failed"].(detailed).WithDetail("ssh-admission"))[0].Message; message != "firewalld refused a change on "+machine+": ssh-admission" {
		t.Fatalf("ssh-admission without SSH sources = %s", message)
	}
}

// An abandoned direct firewall takes back nothing: the rules its removal would
// remove are left for the engine to name kept for the abandonment, and a
// remote preparation step, which releases its record, offers its Machine.
func TestAnAbandonedFirewallLeavesItsRulesAndAPreparationOffersItsMachine(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	request.Direct = true
	request.Address, request.User, request.FleetKeyRef = "", "", ""
	request.Placement = machineref.Placement{Connection: machineref.ConnectionSSH, Machine: request.Identity.Object, Address: "192.0.2.20", Port: 22, User: "root", PrivateKeyRef: "fleet-key", KnownHostsRef: "rhel-known-hosts"}
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	block.Request = canonical
	removal, err := New(nil).Relax(context.Background(), block, lifecycle.Abandon, request.Identity.Object)
	if err != nil || len(removal.Effects) == 0 || !removal.Reads {
		t.Fatalf("abandoned removal %+v (%v)", removal, diagnostics.Of(err))
	}
	for _, effect := range removal.Effects {
		if effect.Disposition.Kind == reconciliation.DispositionRemoved {
			t.Errorf("the abandoned firewall claims %s removed", effect.Line())
		}
	}
	request.Preparation, request.Services, request.SSHSources = true, []FirewallService{}, nil
	request.Identity.Block = FirewallPreparationBlockID(request.Identity.Object)
	if canonical, err = request.Canonical(); err != nil {
		t.Fatal(err)
	}
	block.Request = canonical
	if _, err := DecodeFirewallRequest(block.Request); err != nil {
		t.Fatal(err)
	}
	if loci := New(nil).Loci(block); len(loci) != 1 || loci[0].Machine != request.Identity.Object {
		t.Fatalf("a remote preparation firewall offers %+v", loci)
	}
}

func TestAnAbandonedFirewallNamesTheSSHSourceRulesItLeaves(t *testing.T) {
	block := firewallBlock(t)
	request, _ := DecodeFirewallRequest(block.Request)
	request.Direct, request.SSHSources = true, []string{"192.0.2.0/24"}
	request.Address, request.User, request.FleetKeyRef = "", "", ""
	request.Placement = machineref.Placement{Connection: machineref.ConnectionSSH, Machine: request.Identity.Object, Address: "192.0.2.20", Port: 22, User: "root", PrivateKeyRef: "fleet-key", KnownHostsRef: "rhel-known-hosts"}
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	block.Request = canonical
	removal, err := New(nil).Relax(context.Background(), block, lifecycle.Abandon, request.Identity.Object)
	if err != nil || !slices.Contains(removal.Impacts, "abandon the SSH source admission rules on "+request.Identity.Object+" (192.0.2.0/24), which keep admitting only those sources") {
		t.Fatalf("abandon impacts %q (%v)", removal.Impacts, diagnostics.Of(err))
	}
}

func TestAnSSHSourceFilterReservesTheHostsSSHIngress(t *testing.T) {
	policy := field("firewall", api.MapValue(field("ssh", api.MapValue(field("allowedSources", api.ListValue(
		api.MapValue(text("cidr", "2001:db8:4::/64"))))))))
	controller, _ := labCatalog().Find(api.Machine, "controller")
	provided := controller.WithSpec(controller.Spec().WithPath(api.StringValue("managed"), "firewall", "management").
		WithPath(policy.Value.Get("ssh"), "firewall", "ssh"))
	plan := firewallPlan(t, api.NewCatalog([]api.Object{provided}), staticPorts())
	want := infrastructureservices.SSHIngressReservationKey().String()
	var held []infrastructureservices.HostReservation
	for _, claim := range plan.Reservations {
		if slices.Contains(claim.Keys, want) {
			held = append(held, claim)
		}
	}
	for _, claim := range plan.SSHReservations {
		if slices.Contains(claim.Reservation.Keys, want) {
			held = append(held, claim.Reservation)
		}
	}
	if len(held) != 1 || held[0].Context != testContext || held[0].Service != "controller" {
		t.Fatalf("ssh-ingress claims = %+v in %+v and %+v", held, plan.Reservations, plan.SSHReservations)
	}
	other := held[0]
	other.Context = "other"
	conflicts := infrastructureservices.Conflicts([]infrastructureservices.HostReservation{other}, held)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want the other context's SSH source filter to refuse this one", conflicts)
	}
	reported := infrastructureservices.ConflictDiagnostic(conflicts[0])
	if reported.Code != "controller.conflict" || !strings.Contains(reported.Message, "context other holds") ||
		!strings.Contains(reported.Remediation, "bootwright destroy --context other") || !strings.Contains(reported.Remediation, "spec.firewall.ssh") {
		t.Fatalf("diagnostic = %+v", reported)
	}
}

func TestAFirewallWithoutSSHSourcesReservesNoSSHIngress(t *testing.T) {
	plan := firewallPlan(t, labCatalog(firewallProfile(firewallEnabled)), staticPorts(ingressRequirement("controller")))
	want := infrastructureservices.SSHIngressReservationKey().String()
	for _, claim := range plan.Reservations {
		if slices.Contains(claim.Keys, want) {
			t.Fatalf("reservations = %+v", plan.Reservations)
		}
	}
	for _, claim := range plan.SSHReservations {
		if slices.Contains(claim.Reservation.Keys, want) {
			t.Fatalf("ssh reservations = %+v", plan.SSHReservations)
		}
	}
}

func TestAnInstalledFirewallReservesItsGuestSSHIngress(t *testing.T) {
	plan := lifecycle.CapabilityPlan{}
	reserveSSHIngress(&plan, testContext, FirewallRequest{
		Address: "192.0.2.12", Identity: FirewallIdentity{Object: firewallMachine},
		Placement:  machineref.Placement{Connection: machineref.ConnectionLocal, Machine: "controller"},
		SSHSources: []string{"192.0.2.0/24"},
	})
	want := infrastructureservices.SSHIngressReservationKey().String()
	if len(plan.Reservations) != 0 || len(plan.SSHReservations) != 1 {
		t.Fatalf("reservations = %+v and %+v", plan.Reservations, plan.SSHReservations)
	}
	claim := plan.SSHReservations[0]
	if !claim.Installed || claim.Machine != firewallMachine || claim.Address != "192.0.2.12" || claim.Port != 22 ||
		!slices.Equal(claim.Reservation.Keys, []string{want}) {
		t.Fatalf("installed firewall reservation = %+v", claim)
	}
}
