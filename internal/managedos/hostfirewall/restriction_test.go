package hostfirewall

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const bypassPublisher = "ceph-signon-restrict-ceph"

func bypassRequirement(machine string) HostPortRequirement {
	return HostPortRequirement{Machine: machine, Publisher: bypassPublisher, Exposure: machineref.ExposureAuthBypass,
		Sources: []string{"192.0.2.0/24", "192.0.2.7/32", "2001:db8::5/128"},
		Ports:   []HostPort{{Number: 9283, Transport: "tcp"}, {Number: 8443, Transport: "tcp"}}}
}

func planned(t *testing.T, requirements ...HostPortRequirement) (FirewallRequest, error) {
	t.Helper()
	plan, err := New(nil).WithHostPorts(staticPorts(requirements...)).Plan(context.Background(), firewallInput(labCatalog(firewallProfile(firewallEnabled)), reconciliation.Apply))
	if err != nil {
		return FirewallRequest{}, err
	}
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %+v", plan.Definitions)
	}
	request, err := DecodeFirewallRequest(plan.Definitions[0].Request)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return request, nil
}

func TestARequirementWithNeitherSourcesNorOpenRefuses(t *testing.T) {
	for name, change := range map[string]func(*HostPortRequirement){
		"neither":          func(r *HostPortRequirement) { r.Open = "" },
		"both":             func(r *HostPortRequirement) { r.Sources = []string{"192.0.2.0/24"} },
		"no exposure":      func(r *HostPortRequirement) { r.Exposure = "" },
		"unknown exposure": func(r *HostPortRequirement) { r.Exposure = "public" },
		"unknown reason":   func(r *HostPortRequirement) { r.Open = "anyone" },
	} {
		requirement := ingressRequirement(firewallMachine)
		change(&requirement)
		if _, err := planned(t, requirement); err == nil {
			t.Errorf("%s: planned", name)
		}
	}
	bypass := bypassRequirement(firewallMachine)
	bypass.Sources = nil
	if _, err := planned(t, bypass); err == nil {
		t.Error("an auth-bypass listener without sources planned")
	}
}

func TestOpenOutsideTheServiceClassRefuses(t *testing.T) {
	for _, exposure := range []machineref.Exposure{machineref.ExposureAuthBypass, machineref.ExposureHostControl, machineref.ExposureBearerToken} {
		requirement := bypassRequirement(firewallMachine)
		requirement.Exposure, requirement.Sources, requirement.Open = exposure, nil, machineref.OpenOperatorAccess
		if _, err := planned(t, requirement); err == nil {
			t.Errorf("%s: an open listener planned", exposure)
		}
	}
	if _, err := planned(t, ingressRequirement(firewallMachine)); err != nil {
		t.Fatalf("an open service listener refused: %v", diagnostics.Of(err))
	}
}

func TestAnAuthBypassListenerBecomesARestrictionAndNoGrant(t *testing.T) {
	request, err := planned(t, bypassRequirement(firewallMachine))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(request.Services) != 0 || len(request.Restrictions) != 1 {
		t.Fatalf("a restriction-only Machine froze %+v", request)
	}
	restriction := request.Restrictions[0]
	want := FirewallRestriction{Name: FirewallRestrictionName(testContext, bypassPublisher), Publisher: bypassPublisher,
		Ports: []FirewallPort{{Number: 8443, Transport: "tcp"}, {Number: 9283, Transport: "tcp"}}, Sources: []string{"192.0.2.0/24", "2001:db8::5/128"}}
	if restriction.Name != want.Name || restriction.Publisher != want.Publisher || !slices.Equal(restriction.Ports, want.Ports) || !slices.Equal(restriction.Sources, want.Sources) {
		t.Fatalf("restriction = %+v, want %+v", restriction, want)
	}
	if len(restriction.Name) != 15 || !strings.HasPrefix(restriction.Name, "bw-") || FirewallRestrictionName("other", bypassPublisher) == restriction.Name {
		t.Fatalf("name = %q", restriction.Name)
	}
	both, err := planned(t, ingressRequirement(firewallMachine), bypassRequirement(firewallMachine))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(both.Services) != 1 || both.Services[0].Publisher != firewallPublish || len(both.Restrictions) != 1 {
		t.Fatalf("services and restrictions = %+v", both)
	}
}

func TestARestrictionOfAnSSHPortOrBeyondItsBoundsRefuses(t *testing.T) {
	for name, change := range map[string]func(*HostPortRequirement){
		"ssh":       func(r *HostPortRequirement) { r.Ports = append(r.Ports, HostPort{Number: 22, Transport: "tcp"}) },
		"zero":      func(r *HostPortRequirement) { r.Sources = []string{"0.0.0.0/0"} },
		"host bits": func(r *HostPortRequirement) { r.Sources = []string{"192.0.2.7/24"} },
		"protocols": func(r *HostPortRequirement) { r.Protocols = []string{"vrrp"} },
		"networks":  func(r *HostPortRequirement) { r.Networks = []string{firewallVIPCIDR} },
		"no ports":  func(r *HostPortRequirement) { r.Ports = nil },
		"many ports": func(r *HostPortRequirement) {
			r.Ports = slices.Repeat([]HostPort{{Number: 8443, Transport: "tcp"}}, 65)
		},
	} {
		requirement := bypassRequirement(firewallMachine)
		change(&requirement)
		if _, err := planned(t, requirement); err == nil {
			t.Errorf("%s: planned", name)
		}
	}
	service := ingressRequirement(firewallMachine)
	service.Exposure, service.Open, service.Sources = machineref.ExposureHostControl, "", []string{"192.0.2.0/24"}
	if _, err := planned(t, service); err == nil {
		t.Error("a host-control listener with an entire network as its source planned")
	}
}

func TestAnAuthBypassListenerOnAnUnmanagedFirewallRefuses(t *testing.T) {
	catalog := labCatalog(firewallProfile(firewallDisabled))
	if _, err := New(nil).WithHostPorts(staticPorts(bypassRequirement(firewallMachine))).Plan(context.Background(), firewallInput(catalog, reconciliation.Apply)); err == nil {
		t.Fatal("an auth-bypass listener on a firewall Bootwright does not manage planned without its restriction")
	}
}

func TestTheRestrictionRendersOnePolicyAndTwoIPSets(t *testing.T) {
	restriction := FirewallRestriction{Name: "bw-0123456789ab", Publisher: bypassPublisher, Ports: []FirewallPort{{Number: 8443, Transport: "tcp"}},
		Sources: []string{"192.0.2.0/24", "2001:db8::5/128"}}
	mark := FirewallMark(testContext, FirewallBlockID(firewallMachine), firewallApplyOp)
	policy := FirewallPolicyContent(restriction, mark)
	want := `<?xml version="1.0" encoding="utf-8"?>
<policy priority="-100" target="CONTINUE">
  <short>bw-0123456789ab</short>
  <description>` + mark + `</description>
  <ingress-zone name="ANY"/>
  <egress-zone name="HOST"/>
  <rule family="ipv4">
    <source ipset="bw-0123456789ab-4" invert="True"/>
    <port port="8443" protocol="tcp"/>
    <drop/>
  </rule>
  <rule family="ipv6">
    <source ipset="bw-0123456789ab-6" invert="True"/>
    <port port="8443" protocol="tcp"/>
    <drop/>
  </rule>
</policy>
`
	if policy != want {
		t.Fatalf("policy =\n%s", policy)
	}
	v4, v6 := FirewallIPSetContent(restriction, 4, mark), FirewallIPSetContent(restriction, 6, mark)
	wantV4 := `<?xml version="1.0" encoding="utf-8"?>
<ipset type="hash:net">
  <short>bw-0123456789ab-4</short>
  <description>` + mark + `</description>
  <option name="family" value="inet"/>
  <entry>192.0.2.0/24</entry>
</ipset>
`
	if v4 != wantV4 || !strings.Contains(v6, `<option name="family" value="inet6"/>`) || !strings.Contains(v6, "<entry>2001:db8::5/128</entry>") || strings.Contains(v6, "192.0.2.0") {
		t.Fatalf("ipsets =\n%s\n%s", v4, v6)
	}
	empty := restriction
	empty.Sources = []string{"192.0.2.0/24"}
	if v6 := FirewallIPSetContent(empty, 6, mark); strings.Contains(v6, "<entry>") {
		t.Fatalf("an empty IPv6 set holds an entry:\n%s", v6)
	}
}

func TestTheWorkerReceivesEachRestrictionsFiles(t *testing.T) {
	request, err := planned(t, bypassRequirement(firewallMachine))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	mark := FirewallMark(request.Identity.Context, request.Identity.Block, firewallApplyOp)
	encoded, err := restrictionContents(request, mark)
	if err != nil {
		t.Fatal(err)
	}
	var sent []map[string]string
	if err := json.Unmarshal([]byte(encoded), &sent); err != nil || len(sent) != 1 {
		t.Fatalf("restrictions = %s", encoded)
	}
	restriction := request.Restrictions[0]
	if sent[0]["name"] != restriction.Name || sent[0]["policy"] != FirewallPolicyContent(restriction, mark) ||
		sent[0]["ipv4"] != FirewallIPSetContent(restriction, 4, mark) || sent[0]["ipv6"] != FirewallIPSetContent(restriction, 6, mark) {
		t.Fatalf("restrictions = %v", sent)
	}
}

func TestARestrictionIsCompleteOnlyWhenTheHostReadsItBackReady(t *testing.T) {
	request, err := planned(t, bypassRequirement(firewallMachine))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	name := request.Restrictions[0].Name
	evidence := func(state string) FirewallEvidence {
		return FirewallEvidence{Ready: true, Postcondition: true, Services: []FirewallServiceEvidence{}, Version: FirewallEvidenceVersion,
			Restrictions: []FirewallRestrictionEvidence{{Name: name, State: state}}}
	}
	for state, want := range map[string]reconciliation.EffectState{"ready": reconciliation.EffectCompleted, "pending": reconciliation.EffectPartial,
		"drifted": reconciliation.EffectPartial, "absent": reconciliation.EffectNoEffect, "loaded": reconciliation.EffectUnknown} {
		if got := firewallEffect(evidence(state), request, nil, false); got != want {
			t.Errorf("apply %s: effect = %s, want %s", state, got, want)
		}
	}
	for state, want := range map[string]reconciliation.EffectState{"absent": reconciliation.EffectCompleted, "ready": reconciliation.EffectNoEffect, "drifted": reconciliation.EffectPartial} {
		if got := firewallEffect(evidence(state), request, nil, true); got != want {
			t.Errorf("removal %s: effect = %s, want %s", state, got, want)
		}
	}
	missing := evidence("ready")
	missing.Restrictions = nil
	if got := firewallEffect(missing, request, nil, false); got != reconciliation.EffectUnknown {
		t.Errorf("unanswered restriction: effect = %s", got)
	}
	if !settledFirewall(evidence("ready"), request, reconciliation.Apply) || settledFirewall(evidence("pending"), request, reconciliation.Apply) {
		t.Error("an apply settles only on a ready restriction")
	}
}

func TestTheListenerProofBindsTheFrozenPortAndSourceSet(t *testing.T) {
	requirement := bypassRequirement(firewallMachine)
	requirement.Ports = []HostPort{{Number: 8443, Transport: "tcp"}}
	request, err := planned(t, requirement)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	raw, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	definition := reconciliation.BlockDefinition{ID: request.Identity.Block, Object: firewallMachine, Kind: installation.Kind,
		Implementation: FirewallImplementation, ContentDigest: FirewallContentDigest(), Request: raw}
	digest, err := reconciliation.RequestDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := json.Marshal(FirewallEvidence{Request: digest, Version: FirewallEvidenceVersion, Ready: true, Postcondition: true,
		Services: []FirewallServiceEvidence{}, Restrictions: []FirewallRestrictionEvidence{{Name: request.Restrictions[0].Name, State: "ready"}}})
	if err != nil {
		t.Fatal(err)
	}
	proof := lifecycle.BlockEvidence{Operation: "original-apply", Kind: definition.Kind, Object: definition.Object,
		Implementation: definition.Implementation, State: reconciliation.BlockDone, Verb: reconciliation.Apply, Evidence: evidence,
		Block: reconciliation.Block{BlockDefinition: definition, RequestDigest: digest}}
	listener := machineref.ListenerRestriction{Machine: firewallMachine, Publisher: requirement.Publisher, Port: 8443,
		Sources: request.Restrictions[0].Sources}
	verifier := ListenerProofs{}
	if !verifier.Ready(proof, listener) {
		t.Fatal("the exact ready firewall was refused")
	}
	wide := listener
	wide.Sources = []string{"192.0.2.0/23"}
	wrongPort := listener
	wrongPort.Port = 9443
	for _, foreign := range []machineref.ListenerRestriction{wide, wrongPort} {
		if verifier.Planned(proof.Block, foreign) || verifier.Ready(proof, foreign) {
			t.Fatalf("the verifier admitted different listener scope: %+v", foreign)
		}
	}
	proof.CarriedRemoval = true
	if verifier.Ready(proof, listener) {
		t.Fatal("the verifier accepted a retired firewall")
	}
}

func TestAHostControlRestrictionAdmitsOnlyItsClientAtItsDestination(t *testing.T) {
	requirement := HostPortRequirement{Machine: firewallMachine, Publisher: "machine-emulated",
		Exposure: machineref.ExposureHostControl, Addresses: []string{"192.0.2.18"}, Sources: []string{"192.0.2.4/32"},
		Ports: []HostPort{{Number: 8443, Transport: "tcp"}}}
	request, err := planned(t, requirement)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(request.Services) != 0 || len(request.Restrictions) != 1 {
		t.Fatalf("host-control request = %+v", request)
	}
	policy := FirewallPolicyContent(request.Restrictions[0], "mark")
	for _, match := range []string{`<destination address="192.0.2.18"/>`, `<port port="8443" protocol="tcp"/>`} {
		if strings.Count(policy, match) != 2 {
			t.Errorf("policy does not scope both actions to %s: %s", match, policy)
		}
	}
	for _, action := range []string{"<drop/>", "<accept/>", `invert="True"`} {
		if strings.Count(policy, action) != 1 {
			t.Errorf("policy does not contain exactly one %s: %s", action, policy)
		}
	}
	if strings.Contains(policy, "ipv6") {
		t.Errorf("IPv4-only endpoint governs IPv6: %s", policy)
	}
}
