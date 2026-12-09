//go:build linux && amd64

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

const externalDNS = "apiVersion: bootwright.io/v1alpha1\nkind: DNSServer\nmetadata:\n  name: site-dns\n\nspec:\n  management: external\n  address: 198.51.100.53\n"

func TestTheConsumerNeedsOnlyThePublishingDNSServers(t *testing.T) {
	t.Parallel()
	sources := patchedSources(t, exampleDirectory(t, "lab-compact-df"), "", "", "",
		map[string]string{"infra/components/site-dns.yaml": externalDNS})
	state, _ := compileAcceptance(t, sources)
	definitions := productionDefinitions(t, state, "lab-compact-df")
	consumer := ceph.ConsumerBlockID("compact-storage")
	index := slices.IndexFunc(definitions, func(block reconciliation.BlockDefinition) bool { return block.ID == consumer })
	if index < 0 {
		t.Fatalf("the plan holds no %s", consumer)
	}
	request, err := ceph.DecodeConsumerRequest(definitions[index].Request)
	if err != nil || request.Gateway == nil {
		t.Fatalf("the consumer has no frozen gateway: %v", err)
	}
	var dnsNeeds []reconciliation.ObjectRef
	for _, need := range definitions[index].Requires {
		if need.Kind == "DNSServer" {
			dnsNeeds = append(dnsNeeds, need)
		}
	}
	want := []reconciliation.ObjectRef{{Kind: "DNSServer", Object: "lab-dns", Family: "gateway-name/" + request.Gateway.FQDN, Field: "spec.dataFoundation.objectGatewayRef"}}
	if !slices.Equal(dnsNeeds, want) {
		t.Fatalf("the consumer's DNS needs are %v, want %v", dnsNeeds, want)
	}
	resolved, outside, err := reconciliation.ResolveRequirementsBeside(definitions, lifecycle.ExternalTargets(state.Effective()))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(outside) != 0 {
		t.Fatalf("the plan shows %v as external", outside)
	}
	ordered, err := lifecycle.DependOnController(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}), resolved)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	block, found := plan.Block(consumer)
	if !found {
		t.Fatalf("the plan holds no %s", consumer)
	}
	managed := false
	for _, dependency := range block.Dependencies {
		if strings.Contains(dependency, "site-dns") {
			t.Fatalf("the consumer waits for the external DNSServer through %s", dependency)
		}
		if dependency, ok := plan.Block(dependency); ok && dependency.Kind == "DNSServer" && dependency.Object == "lab-dns" {
			managed = true
		}
	}
	if !managed {
		t.Fatalf("the consumer no longer waits for the managed DNSServer: %v", block.Dependencies)
	}
	if !slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.Kind == "CephObjectGateway" }) {
		t.Fatal("the fixture plans no object gateway")
	}
}

func TestTheConsumerWithoutAPublisherFreezesItsGatewayResolutionCheck(t *testing.T) {
	t.Parallel()
	sources := patchedSources(t, exampleDirectory(t, "lab-compact-df"), "infra/networkconfigs/lab-guests.yaml",
		"    - serverRef: lab-dns\n      endpointRef: ip\n", "    - serverRef: lab-dns\n", nil)
	for index, file := range sources.Files {
		if strings.HasSuffix(file.Path(), "infra/components/dns.yaml") {
			sources.Files[index] = desiredstate.NewSourceFile(file.Path(), []byte(strings.Replace(externalDNS, "site-dns", "lab-dns", 1)))
		}
	}
	state, _ := compileAcceptance(t, sources)
	for _, definition := range productionDefinitions(t, state, "lab-compact-df") {
		if definition.ID != ceph.ConsumerBlockID("compact-storage") {
			continue
		}
		if slices.ContainsFunc(definition.Requires, func(need reconciliation.ObjectRef) bool { return need.Kind == "DNSServer" }) {
			t.Fatalf("an external DNS server became a consumer need: %v", definition.Requires)
		}
		request, err := ceph.DecodeConsumerRequest(definition.Request)
		if err != nil || request.Gateway == nil || request.Gateway.FQDN == "" || len(request.Gateway.Addresses) == 0 {
			t.Fatalf("the consumer did not freeze its DNS proof input: %+v (%v)", request.Gateway, err)
		}
		return
	}
	t.Fatal("the consumer has no plan")
}
