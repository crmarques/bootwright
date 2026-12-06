//go:build linux && amd64

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/capability"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// lifecycleFacets is every interface the lifecycle package declares beyond
// the Capability port, by name, with its method names; an interface with an
// unexported method is one no binding outside the package can have.
func lifecycleFacets(t *testing.T) map[string][]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "internal", "reconciliation", "lifecycle", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	port := reflect.TypeFor[lifecycle.Capability]()
	facets := map[string][]string{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			spec, isType := node.(*ast.TypeSpec)
			if !isType {
				return true
			}
			declared, isInterface := spec.Type.(*ast.InterfaceType)
			if !isInterface || spec.Name.Name == "Capability" {
				return false
			}
			var methods []string
			beyondPort := false
			for _, field := range declared.Methods.List {
				for _, name := range field.Names {
					methods = append(methods, name.Name)
					if _, inPort := port.MethodByName(name.Name); !inPort {
						beyondPort = true
					}
				}
			}
			if len(methods) != 0 && beyondPort && !slices.ContainsFunc(methods, func(name string) bool { return !ast.IsExported(name) }) {
				facets[spec.Name.Name] = methods
			}
			return false
		})
	}
	return facets
}

// bindingFacets names each facet a capability's method set has, then each
// constant a constant-valued facet answers.
func bindingFacets(facets map[string][]string, capability lifecycle.Capability) []string {
	value := reflect.TypeOf(capability)
	var held []string
	for _, name := range slices.Sorted(maps.Keys(facets)) {
		if !slices.ContainsFunc(facets[name], func(method string) bool { _, found := value.MethodByName(method); return !found }) {
			held = append(held, name)
		}
	}
	contract := capability.Contract()
	for _, constant := range []struct {
		name  string
		value string
		held  bool
	}{
		{"probes-quiescence", "true", contract.ProbesQuiescence},
		{"carries-removal-preparation", "true", contract.CarriesRemovalPreparation},
		{"retires-offline", "true", contract.RetiresOffline != ""},
		{"retirement-need", contract.RetirementNeed, contract.RetirementNeed != ""},
		{"decided-at-run", "true", contract.DecidedAtRun},
		{"kept-hosts-contract", contract.KeptHosts.Implementation, contract.KeptHosts.Implementation != ""},
		{"root-reset-contract", contract.RootReset.Implementation, contract.RootReset.Implementation != ""},
		{"serves-dependants", "true", contract.ServesDependants},
	} {
		if constant.held {
			held = append(held, constant.name+"="+constant.value)
		}
	}
	return held
}

func facetsGolden(facets map[string][]string, resolver lifecycle.CapabilityResolver) string {
	var out strings.Builder
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		fmt.Fprintf(&out, "binding %s %s %s\n", binding.Kind, binding.Implementation, binding.Family)
		for _, facet := range bindingFacets(facets, capability) {
			fmt.Fprintf(&out, "  %s\n", facet)
		}
	}
	return out.String()
}

// TestEveryBindingFacetMatchesItsGolden pins, for every binding this build
// offers, each optional lifecycle interface its capability has and each
// constant such an interface answers, in testdata/facets/bindings.golden.
func TestEveryBindingFacetMatchesItsGolden(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	matchesTextGolden(t, filepath.Join("facets", "bindings"), []byte(facetsGolden(lifecycleFacets(t), resolver)))
}

// WP7.3: every capability this build offers states whether its block may
// join a completed apply, and which added objects and fields that block
// claims, so the engine names no kind an addition may bring.
func TestEveryCapabilityAnswersAddition(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		if _, answers := capability.(lifecycle.AdditionAnswerer); !answers {
			t.Errorf("the capability of %s %s gives no addition answer", binding.Kind, binding.Implementation)
		}
	}
}

type plantedDeletion struct{ lifecycle.Capability }

func (plantedDeletion) DeletesMachine(reconciliation.Block) bool { return true }

// A binding that gains a facet adds its line to the golden.
func TestTheFacetsGoldenShowsAPlantedFacet(t *testing.T) {
	t.Parallel()
	facets := lifecycleFacets(t)
	for _, facet := range []string{"MachineDeletion", "KeptHostRemoval", "ProducedOutputProvider", "bindingProver"} {
		if _, found := facets[facet]; !found && facet != "bindingProver" {
			t.Errorf("the facet list lacks %s", facet)
		}
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	base := facetsGolden(facets, resolver)
	planted := slices.Clone(resolver)
	index := slices.IndexFunc(planted, func(bound boundCapability) bool {
		_, deletes := bound.capability.(lifecycle.MachineDeletion)
		return !deletes
	})
	planted[index].capability = plantedDeletion{planted[index].capability}
	count := func(text string) int { return strings.Count(text, "\n  MachineDeletion\n") }
	if got := facetsGolden(facets, planted); count(got) != count(base)+1 {
		t.Errorf("a planted MachineDeletion moves the golden from %d to %d such lines", count(base), count(got))
	}
}

// unexportedFacets names, in the contract's words, each facet whose port the
// lifecycle package keeps unexported.
var unexportedFacets = map[string]string{
	"bindingProver": "the binding proof", "startChecker": "the start checks and prompts", "startAccountNamer": "the start checks and prompts",
	"applyStartPrompter": "the start checks and prompts", "applyStartDescriber": "the start checks and prompts", "destroyStartPrompter": "the start checks and prompts",
}

// contractRowNames is the set of ports the Capability contract table names.
func contractRowNames(t *testing.T) (string, []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "state-reconciliation.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n## Capability contract\n")
	if !found {
		t.Fatal("specs/state-reconciliation.md has no Capability contract section")
	}
	section, _, _ = strings.Cut(section, "\n### ")
	var names []string
	for _, line := range strings.Split(section, "\n") {
		if cells := strings.Split(line, " | "); strings.HasPrefix(line, "| ") && len(cells) == 4 {
			for index, field := range strings.Split(cells[1], "`") {
				if index%2 == 1 {
					names = append(names, field)
				}
			}
		}
	}
	return section, names
}

// TestEveryBindingFacetIsAContractRow fails on a port a binding holds that no
// row of the Capability contract names, and on a named port the lifecycle
// package does not declare.
func TestEveryBindingFacetIsAContractRow(t *testing.T) {
	t.Parallel()
	facets := lifecycleFacets(t)
	section, named := contractRowNames(t)
	for _, name := range named {
		if _, declared := facets[name]; !declared {
			t.Errorf("the Capability contract names %s, which the lifecycle package does not declare as a port", name)
		}
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		for _, facet := range bindingFacets(facets, capability) {
			if strings.Contains(facet, "=") {
				continue
			}
			if words, unexported := unexportedFacets[facet]; unexported && strings.Contains(section, words) {
				continue
			}
			if !slices.Contains(named, facet) {
				t.Errorf("%s/%s holds %s, which no row of the Capability contract names", binding.Kind, binding.Implementation, facet)
			}
		}
	}
}

// undeclaredNeeds names every binding with a corpus block whose facts bind
// it to its hosts and that declares no retirement need the engine knows, so
// its removal never retires with its hosts by accident of a missing answer.
func undeclaredNeeds(resolver lifecycle.CapabilityResolver, blocks []reconciliation.Block) []string {
	var undeclared []string
	for _, block := range blocks {
		capability, ok := resolver.Resolve(block.Kind, block.Implementation)
		if !ok {
			continue
		}
		if facts, _ := capability.Facts(block); !facts.Bound {
			continue
		}
		named := block.Kind + "/" + block.Implementation
		if !reconciliation.KnownNeed(capability.Contract().RetirementNeed) && !slices.Contains(undeclared, named) {
			undeclared = append(undeclared, named)
		}
	}
	return undeclared
}

func corpusBlocks(t *testing.T) []reconciliation.Block {
	t.Helper()
	var blocks []reconciliation.Block
	for _, planned := range plannedCorpus(t) {
		blocks = append(blocks, planned.plan.Plan.Blocks...)
	}
	return blocks
}

type plantedHostBound struct{ lifecycle.Capability }

func (p plantedHostBound) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts, err := p.Capability.Facts(block)
	facts.Bound = true
	return facts, err
}

type plantedUnknownNeed struct{ plantedHostBound }

func (p plantedUnknownNeed) Contract() capability.Contract {
	contract := p.Capability.Contract()
	contract.RetirementNeed = "host-gone"
	return contract
}

// TestEveryHostBoundCapabilityDeclaresItsRetirementNeed holds every binding
// that names its hosts to a known retirement need, and fails a planted one
// that declares none or one outside the closed set.
func TestEveryHostBoundCapabilityDeclaresItsRetirementNeed(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	blocks := corpusBlocks(t)
	if undeclared := undeclaredNeeds(resolver, blocks); len(undeclared) != 0 {
		t.Fatalf("host-bound bindings declare no known retirement need: %v", undeclared)
	}
	for name, planted := range map[string]lifecycle.Capability{"no need": plantedHostBound{resolver[0].capability}, "an unknown need": plantedUnknownNeed{plantedHostBound{resolver[0].capability}}} {
		with := slices.Clone(resolver)
		with[0].capability = planted
		if undeclared := undeclaredNeeds(with, blocks); !slices.Equal(undeclared, []string{resolver[0].kind + "/" + resolver[0].implementation}) {
			t.Errorf("a planted HostBound capability with %s is reported as %v", name, undeclared)
		}
	}
}

func unansweredHosts(resolver lifecycle.CapabilityResolver) []string {
	var unanswered []string
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		if _, answers := capability.(lifecycle.Hosts); !answers {
			unanswered = append(unanswered, binding.Kind+"/"+binding.Implementation)
		}
	}
	return unanswered
}

// TestEveryCapabilityAnswersItsHosts holds every binding to the mandatory
// Hosts answer the engine derives each host's role from, and fails a
// planted capability that gives none.
func TestEveryCapabilityAnswersItsHosts(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	if unanswered := unansweredHosts(resolver); len(unanswered) != 0 {
		t.Fatalf("bindings give no Hosts answer: %v", unanswered)
	}
	with := slices.Clone(resolver)
	with[0].capability = plantedHostBound{resolver[0].capability}
	if unanswered := unansweredHosts(with); !slices.Equal(unanswered, []string{resolver[0].kind + "/" + resolver[0].implementation}) {
		t.Fatalf("a planted capability with no Hosts answer is reported as %v", unanswered)
	}
}
