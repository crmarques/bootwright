package main

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

// ownRelations is the host link each lifecycle role gives the Machine its
// blocks are steps of; every other role links none.
var ownRelations = map[capability.Role]lifecycle.HostRelation{
	capability.RealizesMachine: lifecycle.Realizes,
	capability.ClaimsMachine:   lifecycle.Claims,
	capability.PreparesHost:    lifecycle.Prepares,
}

// misLinked names each corpus block whose Facts link the Machine it is a step
// of other than once, by its binding's role, to its own object.
func misLinked(resolver lifecycle.CapabilityResolver, blocks []reconciliation.Block) (wrong []string, roles map[capability.Role]bool) {
	roles = map[capability.Role]bool{}
	for _, block := range blocks {
		bound, ok := resolver.Resolve(block.Kind, block.Implementation)
		if !ok {
			wrong = append(wrong, block.ID+" resolves no binding")
			continue
		}
		facts, _ := bound.Facts(block)
		var own []lifecycle.HostLink
		for _, link := range facts.Hosts {
			if link.Relation.Own() {
				own = append(own, link)
			}
		}
		role := bound.Contract().Role
		want, links := ownRelations[role]
		roles[role] = roles[role] || links
		switch {
		case !links && len(own) != 0, links && (len(own) != 1 || own[0] != lifecycle.HostLink{Machine: block.Object, Relation: want}):
			wrong = append(wrong, block.ID)
		}
	}
	slices.Sort(wrong)
	return slices.Compact(wrong), roles
}

type plantedLinks struct {
	lifecycle.Capability
	edit func(lifecycle.Facts) lifecycle.Facts
}

func (p plantedLinks) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts, err := p.Capability.Facts(block)
	return p.edit(facts), err
}

// TestEveryCorpusBlockLinksItsMachineByItsRole holds every corpus block to the
// one host link its binding's role gives it, the one the engine reads power
// targets, kept hosts, fleets and host roles from, and fails a Machine whose
// realizes link is dropped and a claim linked to another Machine.
func TestEveryCorpusBlockLinksItsMachineByItsRole(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	blocks := corpusBlocks(t)
	wrong, roles := misLinked(resolver, blocks)
	if len(wrong) != 0 {
		t.Fatalf("corpus blocks linked off their role: %v", wrong)
	}
	for role := range ownRelations {
		if !roles[role] {
			t.Errorf("no corpus block holds the role %s", role)
		}
	}
	if unplanned := unplannedLinkers(resolver, blocks); len(unplanned) != 0 {
		t.Errorf("bindings that link a Machine with no corpus block: %v", unplanned)
	}
	for name, test := range map[string]struct {
		implementation string
		edit           func(lifecycle.Facts) lifecycle.Facts
	}{
		"a dropped realizes link": {libvirt.MachineImplementation, func(facts lifecycle.Facts) lifecycle.Facts {
			facts.Hosts = slices.DeleteFunc(facts.Hosts, func(link lifecycle.HostLink) bool { return link.Relation == lifecycle.Realizes })
			return facts
		}},
		"a claim on another Machine": {hardware.Implementation, func(facts lifecycle.Facts) lifecycle.Facts {
			for index := range facts.Hosts {
				facts.Hosts[index].Machine = "elsewhere"
			}
			return facts
		}},
	} {
		planted := slices.Clone(resolver)
		for index := range planted {
			if planted[index].implementation == test.implementation {
				planted[index].capability = plantedLinks{planted[index].capability, test.edit}
			}
		}
		if wrong, _ := misLinked(planted, blocks); len(wrong) == 0 {
			t.Errorf("%s is not reported", name)
		}
	}
}

// unlinkedInCorpus are the linking bindings no corpus example plans:
// discovery runs only through machine discover, whose own test pins its facts.
var unlinkedInCorpus = []string{diskdiscovery.DiscoveryImplementation}

// unplannedLinkers names each binding whose role links a Machine and that
// no corpus block exercises, so a new arm cannot escape the link check.
func unplannedLinkers(resolver lifecycle.CapabilityResolver, blocks []reconciliation.Block) []string {
	var unplanned []string
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		if _, links := ownRelations[bound.Contract().Role]; !links || slices.Contains(unlinkedInCorpus, binding.Implementation) {
			continue
		}
		if !slices.ContainsFunc(blocks, func(block reconciliation.Block) bool {
			return block.Kind == binding.Kind && block.Implementation == binding.Implementation
		}) {
			unplanned = append(unplanned, binding.Kind+"/"+binding.Implementation)
		}
	}
	return unplanned
}
