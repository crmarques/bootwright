package lifecycle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
)

// deletedContractPorts are the constant-valued ports the Contract record
// replaced; no engine code may declare or assert them again.
var deletedContractPorts = []string{"QuiescenceProber", "RemovalPreparationCarrier", "OfflineRetirement", "RetirementNeed",
	"KeptHostsContract", "MaterialRuleExemption", "EntryPowerDeclarer", "RecordsNoUnknownEvidence"}

// deletedFactsPorts are the per-block ports a block's Facts replaced.
var deletedFactsPorts = []string{"HostBound", "NodeBound", "OnlineRemoval", "OnlineRetirement", "PreStopRemoval", "OnlineKeptHosts"}

// deletedPortMethods are the methods of the deleted ports; no production
// interface, named or anonymous, may ask for one again.
var deletedPortMethods = []string{"ProbesQuiescence", "DecidedAtRun", "RootResetContract", "HostMachines", "NodeMachines",
	"RequiresOnlineRemoval", "RequiresPreStopRemoval", "OnlineRetirementHosts", "OnlineKeptHosts"}

// productionInterfaces names, over every production package, each declared
// interface, each method an interface type asks for, named or anonymous, and
// each interface asserted by name.
func productionInterfaces(t *testing.T) (names, methods []string) {
	t.Helper()
	for _, root := range []string{filepath.Join("..", ".."), filepath.Join("..", "..", "..", "cmd")} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				switch typed := node.(type) {
				case *ast.TypeSpec:
					if _, isInterface := typed.Type.(*ast.InterfaceType); isInterface {
						names = append(names, typed.Name.Name)
					}
				case *ast.InterfaceType:
					for _, field := range typed.Methods.List {
						for _, name := range field.Names {
							methods = append(methods, name.Name)
						}
					}
				case *ast.TypeAssertExpr:
					switch asserted := typed.Type.(type) {
					case *ast.Ident:
						names = append(names, asserted.Name)
					case *ast.SelectorExpr:
						names = append(names, asserted.Sel.Name)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return names, methods
}

// engineAssertions names every interface the non-test lifecycle code
// declares or asserts by name, outside the composition guard.
func engineAssertions(t *testing.T) (declared, asserted []string) {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") || path == "contract_guard.go" {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.TypeSpec:
				if _, isInterface := typed.Type.(*ast.InterfaceType); isInterface {
					declared = append(declared, typed.Name.Name)
				}
			case *ast.TypeAssertExpr:
				if name, named := typed.Type.(*ast.Ident); named {
					asserted = append(asserted, name.Name)
				}
			}
			return true
		})
	}
	return declared, asserted
}

func unreadFaces(faces []ContractFace, asserted []string) []capability.Face {
	var unread []capability.Face
	for _, face := range faces {
		if !slices.Contains(asserted, face.Port) {
			unread = append(unread, face.Face)
		}
	}
	return unread
}

// TestEveryContractFaceHasAnEngineReader holds every face of the record to a
// port the engine reads by assertion, so a face with no reader fails.
func TestEveryContractFaceHasAnEngineReader(t *testing.T) {
	t.Parallel()
	_, asserted := engineAssertions(t)
	faces := ContractFaces()
	if unread := unreadFaces(faces, asserted); len(unread) != 0 {
		t.Fatalf("faces no engine code reads: %v", unread)
	}
	if len(faces) != len(capability.Faces()) {
		t.Fatalf("the guard ties %d faces to ports, the record names %d", len(faces), len(capability.Faces()))
	}
	for _, face := range capability.Faces() {
		if !slices.ContainsFunc(faces, func(tied ContractFace) bool { return tied.Face == face }) {
			t.Errorf("the guard ties no port to the face %s", face)
		}
	}
	planted := append(slices.Clone(faces), ContractFace{Face: "planted", Port: "PlantedFace", Has: func(Capability) bool { return false }})
	if unread := unreadFaces(planted, asserted); !slices.Equal(unread, []capability.Face{"planted"}) {
		t.Fatalf("a planted face with no reader is reported as %v", unread)
	}
}

// TestNoEngineCodeAssertsADeletedContractPort fails when engine code declares
// or asserts a constant-valued port the Contract record replaced.
func TestNoEngineCodeAssertsADeletedContractPort(t *testing.T) {
	t.Parallel()
	declared, asserted := engineAssertions(t)
	for _, port := range deletedContractPorts {
		if slices.Contains(declared, port) || slices.Contains(asserted, port) {
			t.Errorf("engine code declares or asserts %s, which the Contract record replaced", port)
		}
	}
	for _, port := range deletedFactsPorts {
		if slices.Contains(declared, port) || slices.Contains(asserted, port) {
			t.Errorf("engine code declares or asserts %s, which a block's Facts replaced", port)
		}
	}
	names, methods := productionInterfaces(t)
	for _, port := range append(slices.Clone(deletedContractPorts), deletedFactsPorts...) {
		if slices.Contains(names, port) {
			t.Errorf("production code declares or asserts %s, which the Contract record or a block's Facts replaced", port)
		}
	}
	for _, method := range deletedPortMethods {
		if slices.Contains(methods, method) {
			t.Errorf("a production interface asks for %s, which the Contract record or a block's Facts replaced", method)
		}
	}
}

// familyMachine reads machine power and declares the role its test names,
// with every face its methods hold.
type familyMachine struct {
	machineCapability
	role capability.Role
}

func (m familyMachine) Contract() capability.Contract {
	contract := capability.Contract{Role: m.role}
	for _, face := range ContractFaces() {
		if face.Has(m) {
			contract.Faces = append(contract.Faces, face.Face)
		}
	}
	return contract
}

// With the engine reading power targets from Facts alone, the guard is what
// ties the realizing role to the family other domains address a Machine by.
func TestTheGuardTiesTheRealizingRoleToItsFamily(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		role   capability.Role
		family string
	}{
		"a realizing binding in no family":      {capability.RealizesMachine, ""},
		"a realizing binding in another family": {capability.RealizesMachine, "os-install"},
		"a service bound in the machine family": {capability.Service, "substrate-machine"},
	} {
		err := CheckContract(CapabilityBinding{Kind: "Machine", Implementation: "machine-v1", Family: row.family}, familyMachine{machineCapability{&testCapability{}}, row.role})
		if reported := diagnostics.Of(err); len(reported) != 1 || !strings.Contains(reported[0].Message, "Machine binding machine-v1 realizes a Machine exactly when it is bound in the substrate-machine family") {
			t.Errorf("%s: the guard returned %v", name, diagnostics.Of(err))
		}
	}
}

// A need names the family it waits for, so a binding that names none could
// not be waited for by any need: the guard refuses it.
func TestTheContractGuardRefusesABindingThatNamesNoFamily(t *testing.T) {
	t.Parallel()
	bound := servingContract{&testCapability{}, capability.RunsOnHost}
	if err := CheckContract(CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-v1", Family: "managed-service"}, bound); err != nil {
		t.Fatalf("a binding with a family = %+v", diagnostics.Of(err))
	}
	reported := diagnostics.Of(CheckContract(CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-v1"}, bound))
	if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, "ArtifactServer binding artifact-server-v1 names no family") {
		t.Errorf("a binding with no family: the guard returned %+v", reported)
	}
}

type servingContract struct {
	Capability
	role capability.Role
}

func (s servingContract) Contract() capability.Contract {
	contract := capability.Contract{Role: s.role, EntryPower: capability.EntryRunning, ServesDependants: true}
	for _, face := range ContractFaces() {
		if face.Has(s) {
			contract.Faces = append(contract.Faces, face.Face)
		}
	}
	return contract
}

type servingRecord struct{ *recordOnly }

func (s servingRecord) Contract() capability.Contract {
	contract := capability.Contract{Role: capability.Service, EntryPower: capability.EntryRunning, ServesDependants: true}
	for _, face := range ContractFaces() {
		if face.Has(s) {
			contract.Faces = append(contract.Faces, face.Face)
		}
	}
	return contract
}

func TestTheContractGuardRefusesAServingBindingWithNothingLive(t *testing.T) {
	t.Parallel()
	binding := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-v1", Family: "managed-service"}
	if err := CheckContract(binding, servingContract{&testCapability{}, capability.RunsOnHost}); err != nil {
		t.Fatalf("a runs-on-host binding that serves dependants = %+v", diagnostics.Of(err))
	}
	for name, bound := range map[string]Capability{
		"with the record-proves face": servingRecord{&recordOnly{testCapability: &testCapability{}}},
		"claiming a Machine":          servingContract{&testCapability{}, capability.ClaimsMachine},
	} {
		reported := diagnostics.Of(CheckContract(binding, bound))
		if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, "serves dependants only from a live service") {
			t.Errorf("a serving binding %s: the guard returned %+v", name, reported)
		}
	}
}

type receiptCarrier struct {
	Capability
	preparation string
}

func (r receiptCarrier) Contract() capability.Contract {
	contract := capability.Contract{Role: capability.RunsOnHost, EntryPower: capability.EntryRunning, CarriesRemovalPreparation: true, Preparation: r.preparation}
	for _, face := range ContractFaces() {
		if face.Has(r) {
			contract.Faces = append(contract.Faces, face.Face)
		}
	}
	return contract
}

func TestTheContractGuardRefusesAReceiptReaderThatStatesNoPreparation(t *testing.T) {
	t.Parallel()
	binding := CapabilityBinding{Kind: "ArtifactServer", Implementation: "artifact-server-v1", Family: "managed-service"}
	if err := CheckContract(binding, receiptCarrier{&testCapability{}, "it records its receipt first (specs/state-reconciliation.md#operation-records)"}); err != nil {
		t.Fatalf("a receipt reader that states its preparation = %+v", diagnostics.Of(err))
	}
	reported := diagnostics.Of(CheckContract(binding, receiptCarrier{Capability: &testCapability{}}))
	if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, "reads its removal receipts only where it states why it publishes them") {
		t.Errorf("a receipt reader with no preparation: the guard returned %+v", reported)
	}
}
