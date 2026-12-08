//go:build linux && amd64

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// contractReasons are the Contract fields that hold a reason given to a
// reader. Only whether one is stated enters an execution contract, so a
// wording fix strands no operation; a reason appearing or going does.
var contractReasons = map[string]bool{"NoRootReset": true, "RetiresOffline": true, "NoMaterialRule": true, "RecordsNoUnknownEvidence": true, "Preparation": true}

// contractVerbatimStrings are the plain string Contract fields that hold an
// enumerated value, rendered as it is.
var contractVerbatimStrings = map[string]bool{"RetirementNeed": true}

func contractFieldName(name string) string {
	var out strings.Builder
	for index, letter := range name {
		if unicode.IsUpper(letter) && index != 0 {
			out.WriteByte('-')
		}
		out.WriteRune(unicode.ToLower(letter))
	}
	return out.String()
}

func contractFieldValues(t *testing.T, name string, value reflect.Value) []string {
	t.Helper()
	switch {
	case value.Type() == reflect.TypeFor[capability.Identity]():
		identity := value.Interface().(capability.Identity)
		if identity.Implementation == "" {
			return nil
		}
		return []string{identity.Implementation + "@" + identity.ContentDigest}
	case value.Type() == reflect.TypeFor[[]capability.Convergible]():
		var lines []string
		for _, convergible := range value.Interface().([]capability.Convergible) {
			line := strings.Join(convergible.Fields, ",")
			if convergible.Reason != "" {
				line += " reason=stated"
			}
			lines = append(lines, line)
		}
		return lines
	case value.Type() == reflect.TypeFor[[]capability.Output]():
		outputs := value.Interface().([]capability.Output)
		lines := make([]string, 0, len(outputs))
		for _, output := range outputs {
			lines = append(lines, fmt.Sprintf("%s identity=%s borrowable=%t reveal=%q reveal-flag=%q",
				output.Name, output.Identity, output.Borrowable, output.Reveal, output.RevealFlag))
		}
		slices.Sort(lines)
		return lines
	case value.Kind() == reflect.Bool:
		if value.Bool() {
			return []string{"true"}
		}
		return nil
	case value.Kind() == reflect.String && value.Type() == reflect.TypeFor[string]() && contractReasons[name]:
		if value.String() != "" {
			return []string{"stated"}
		}
		return nil
	case value.Kind() == reflect.String && (value.Type() != reflect.TypeFor[string]() || contractVerbatimStrings[name]):
		if value.String() != "" {
			return []string{value.String()}
		}
		return nil
	case value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.String:
		if value.Len() == 0 {
			return nil
		}
		parts := make([]string, value.Len())
		for index := range value.Len() {
			parts[index] = value.Index(index).String()
		}
		return []string{strings.Join(parts, ",")}
	}
	t.Errorf("the capability contract field %s has a type the execution contract does not render: classify it", name)
	return nil
}

// contractRecordLines renders every field of a binding's capability contract,
// one line per value, each prefixed with the binding's kind.
func contractRecordLines(t *testing.T, kind string, contract capability.Contract) []string {
	t.Helper()
	value := reflect.ValueOf(contract)
	var lines []string
	for index := range value.NumField() {
		field := value.Type().Field(index)
		for _, rendered := range contractFieldValues(t, field.Name, value.Field(index)) {
			lines = append(lines, kind+" "+contractFieldName(field.Name)+"="+rendered)
		}
	}
	return lines
}

// contractRecordSections renders, per implementation, the capability
// contract of every binding offering it, sorted by kind, and for an operation
// contract the implementations whose contract names it.
func contractRecordSections(t *testing.T, resolver lifecycle.CapabilityResolver, operations []contractVersion) map[string][]string {
	t.Helper()
	bindings := resolver.Bindings()
	slices.SortStableFunc(bindings, func(x, y lifecycle.CapabilityBinding) int { return strings.Compare(x.Kind, y.Kind) })
	sections, owners := map[string][]string{}, map[string][]string{}
	for _, binding := range bindings {
		bound, ok := resolver.Resolve(binding.Kind, binding.Implementation)
		if !ok {
			t.Errorf("binding %s %s resolves no capability", binding.Kind, binding.Implementation)
			continue
		}
		contract := bound.Contract()
		sections[binding.Implementation] = append(sections[binding.Implementation], contractRecordLines(t, binding.Kind, contract)...)
		for _, named := range []string{contract.KeptHosts.Implementation, contract.RootReset.Implementation} {
			if named != "" && !slices.Contains(owners[named], binding.Implementation) {
				owners[named] = append(owners[named], binding.Implementation)
			}
		}
	}
	for _, operation := range operations {
		named := owners[operation.implementation]
		if len(named) == 0 {
			t.Errorf("no binding's capability contract names the operation contract %s", operation.implementation)
			continue
		}
		slices.Sort(named)
		sections[operation.implementation] = []string{"operation contract of " + strings.Join(named, ", ")}
	}
	return sections
}

type plantedContract struct {
	lifecycle.Capability
	contract capability.Contract
}

func (p plantedContract) Contract() capability.Contract { return p.contract }

// A changed fact of a binding's capability contract moves its
// implementation's execution fingerprint; a reworded reason does not.
func TestAPlantedContractFactMovesTheFingerprint(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	index := slices.IndexFunc(resolver, func(bound boundCapability) bool {
		return bound.implementation == providedtime.Implementation
	})
	if index < 0 {
		t.Fatalf("the composition root offers no %s", providedtime.Implementation)
	}
	version := contractVersion{implementation: providedtime.Implementation, digest: strings.Repeat("a", 64)}
	fingerprint := func(planted capabilityResolver) [32]byte {
		lines := contractRecordSections(t, planted, nil)[providedtime.Implementation]
		return sha256.Sum256([]byte(contractText(version, "fixture-v1", map[string][]string{"capability-contract": lines})))
	}
	base := resolver[index].capability.Contract()
	plant := func(change func(*capability.Contract)) [32]byte {
		contract := base
		contract.Faces, contract.Convergible = slices.Clone(base.Faces), slices.Clone(base.Convergible)
		change(&contract)
		planted := slices.Clone(resolver)
		planted[index].capability = plantedContract{resolver[index].capability, contract}
		return fingerprint(planted)
	}
	baseline := fingerprint(resolver)
	first := plant(func(c *capability.Contract) {
		c.Preparation, c.Convergible = "first wording", []capability.Convergible{{Fields: []string{"f"}, Reason: "first"}}
	})
	second := plant(func(c *capability.Contract) {
		c.Preparation, c.Convergible = "second wording", []capability.Convergible{{Fields: []string{"f"}, Reason: "second"}}
	})
	if first != second {
		t.Error("a reworded reason moved the execution fingerprint")
	}
	for name, change := range map[string]func(*capability.Contract){
		"probes quiescence": func(c *capability.Contract) { c.ProbesQuiescence = !c.ProbesQuiescence },
		"a face":            func(c *capability.Contract) { c.Faces = append(c.Faces, capability.Carries) },
		"a convergible field": func(c *capability.Contract) {
			c.Convergible = append(c.Convergible, capability.Convergible{Fields: []string{"planted"}})
		},
		"a preparation": func(c *capability.Contract) {
			c.Preparation = map[bool]string{true: "", false: "planted"}[c.Preparation != ""]
		},
		"the role": func(c *capability.Contract) { c.Role = capability.InputCarrier },
	} {
		if plant(change) == baseline {
			t.Errorf("a planted change of %s kept the execution fingerprint", name)
		}
	}
}

// Every binding's capability contract is in its implementation's golden.
func TestEveryBindingContractIsInItsImplementationManifest(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		golden, err := os.ReadFile(filepath.Join("testdata", "contracts", binding.Implementation+".golden"))
		if err != nil {
			t.Error(err)
			continue
		}
		_, section, found := strings.Cut(string(golden), "\ncapability-contract:\n")
		if !found || !strings.Contains(section, "  "+binding.Kind+" role=") {
			t.Errorf("the contract golden of %s lacks the capability contract of its %s binding", binding.Implementation, binding.Kind)
		}
	}
	for _, operation := range operationContractVersions() {
		golden, err := os.ReadFile(filepath.Join("testdata", "contracts", operation.implementation+".golden"))
		if err != nil || !strings.Contains(string(golden), "\ncapability-contract:\n  operation contract of ") {
			t.Errorf("the contract golden of the operation contract %s names no owner", operation.implementation)
		}
	}
}

// A capability whose removal is settled by declaration runs no adapter, so
// no destroy entry point is bound for it.
func TestNoDeclaredRemovalHasADestroyPlaybook(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	bindings, declared := operationPlaybook(), 0
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "probe", Kind: binding.Kind, Implementation: binding.Implementation}}
		_, err := bound.Destroy(context.Background(), lifecycle.Execution{Block: block})
		got, want := diagnostics.Of(err), diagnostics.Of(lifecycle.DeclaredRemovalDefect(block))
		if len(got) != 1 || got[0].Message != want[0].Message {
			continue
		}
		declared++
		if playbook, bound := bindings[binding.Implementation+"/destroy"]; bound {
			t.Errorf("%s settles its removal by declaration, yet binds the destroy entry point %s", binding.Implementation, playbook)
		}
	}
	if declared == 0 {
		t.Fatal("no capability settles its removal by declaration, so the guard proves nothing")
	}
}
