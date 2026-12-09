package lifecycle

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

// lendingDouble names, per block, the Secrets it references and their classes.
type lendingDouble struct {
	Capability
	references map[string][]string
	classes    map[string]secrets.Classes
	refuse     bool
	retained   *[]map[string]secrets.Material
}

func (d lendingDouble) SecretReferences(block reconciliation.Block) ([]string, error) {
	if d.refuse {
		return nil, errors.New("undecodable request")
	}
	return d.references[block.ID], nil
}

func (d lendingDouble) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	return d.classes[block.ID], nil
}

func (d lendingDouble) ProveBinding(_ context.Context, _ string, _ reconciliation.Block, material map[string]secrets.Material) error {
	*d.retained = append(*d.retained, material)
	if len(material) == 0 {
		return errors.New("lent nothing")
	}
	return nil
}

type resettingDouble struct {
	lendingDouble
	reset []string
}

// resetStore is the one apply a root reset's Machine block belongs to.
type resetStore struct {
	OperationStore
	block reconciliation.Block
}

func (r resetStore) ReadOperation(context.Context, string) (operationstore.Operation, error) {
	return operationstore.Operation{ID: "apply-1", Verb: reconciliation.Apply}, nil
}

func (r resetStore) ReadPlan(context.Context, string) (reconciliation.Plan, error) {
	return reconciliation.Plan{Verb: reconciliation.Apply, Blocks: []reconciliation.Block{r.block}}, nil
}

func (r resetStore) Block(context.Context, string, string) (operationstore.BlockRecord, error) {
	return operationstore.BlockRecord{}, nil
}

func (resettingDouble) RootResetContract() (string, string) { return "reset", "digest" }
func (r resettingDouble) RootResetSecrets(reconciliation.Block) ([]string, error) {
	return r.reset, nil
}
func (resettingDouble) RootResetRefusal(reconciliation.Block) string { return "" }
func (r resettingDouble) ResetRootDisk(_ context.Context, reset RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	*r.retained = append(*r.retained, reset.Material)
	return reconciliation.OutcomeChanged, reconciliation.EffectCompleted, nil
}
func (resettingDouble) ObserveRootDisk(context.Context, RootReset) (reconciliation.EffectState, error) {
	return "", nil
}

type lendResolver struct{ capability Capability }

func (lendResolver) Bindings() []CapabilityBinding { return nil }
func (lendResolver) Agree() error                  { return nil }
func (r lendResolver) Resolve(string, string) (Capability, bool) {
	return r.capability, r.capability != nil
}

func lendBlock(id string) reconciliation.Block {
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Kind: string(api.Machine), Implementation: "machine-v1"}}
}

func servingPair() secrets.Material {
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: []byte("CERT"), secrets.PrivateKeyPart: []byte("KEY")})
}

func lendingMaterial(capability Capability, bound map[string]secrets.Material) stepMaterial {
	return stepMaterial{opened: map[string]map[string]secrets.Material{"bind-1": bound}, base: "bind-1", capabilities: lendResolver{capability}}
}

// Two blocks presented by one binding each read only the Secrets their own
// capability declares for them, never the other's.
func TestTwoBlocksWithDifferentSecretsNeverSeeEachOthers(t *testing.T) {
	t.Parallel()
	double := lendingDouble{references: map[string][]string{"alpha": {"alpha-key"}, "beta": {"beta-key"}}}
	material := lendingMaterial(double, map[string]secrets.Material{"alpha-key": servingPair(), "beta-key": servingPair()})
	for block, want := range map[string]string{"alpha": "alpha-key", "beta": "beta-key"} {
		for _, consumer := range MaterialConsumers {
			lent, err := material.lendBound(lendBlock(block), consumer)
			if err != nil && consumer != ConsumeRootReset && consumer != ConsumeUpdate && consumer != ConsumeUpdateObserve {
				t.Fatal(err)
			}
			got := slices.Sorted(maps.Keys(lent))
			if consumer == ConsumeRootReset || consumer == ConsumeUpdate || consumer == ConsumeUpdateObserve {
				if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "lend.undeclared" || len(got) != 0 {
					t.Errorf("%s's %s was lent %v (%v) by a capability that declares no such read", block, consumer, got, err)
				}
				continue
			}
			if !slices.Equal(got, []string{want}) {
				t.Errorf("%s's %s was lent %v, want only %s", block, consumer, got, want)
			}
		}
	}
}

// A Secret a block holds as a trust anchor lends its certificate, never its
// private key, while the block that serves with it is lent both parts.
func TestATrustAnchorLendsItsCertificateOnly(t *testing.T) {
	t.Parallel()
	double := lendingDouble{
		references: map[string][]string{"server": {"serving"}, "client": {"serving"}},
		classes:    map[string]secrets.Classes{"server": secrets.Classes{}.Add(secrets.EffectMaterial, "serving"), "client": secrets.Classes{}.Add(secrets.TrustAnchor, "serving")},
	}
	material := lendingMaterial(double, map[string]secrets.Material{"serving": servingPair()})
	for block, want := range map[string][]secrets.Part{"server": {secrets.CertificatePart, secrets.PrivateKeyPart}, "client": {secrets.CertificatePart}} {
		lent, err := material.lendBound(lendBlock(block), ConsumeAttempt)
		if err != nil {
			t.Fatal(err)
		}
		if got := lent["serving"].Parts(); !slices.Equal(got, want) {
			t.Errorf("%s was lent the parts %v, want %v", block, got, want)
		}
	}
}

// A root reset is lent only the Secrets its reset names.
func TestARootResetIsLentOnlyWhatItsResetNames(t *testing.T) {
	t.Parallel()
	double := resettingDouble{lendingDouble: lendingDouble{references: map[string][]string{"node": {"bmc", "pull"}}}, reset: []string{"bmc"}}
	material := lendingMaterial(double, map[string]secrets.Material{"bmc": servingPair(), "pull": servingPair()})
	lent, err := material.lendBound(lendBlock("node"), ConsumeRootReset)
	if err != nil || !slices.Equal(slices.Sorted(maps.Keys(lent)), []string{"bmc"}) {
		t.Fatalf("the root reset was lent %v (%v), want only bmc", slices.Sorted(maps.Keys(lent)), err)
	}
}

// A block whose capability cannot name what it reads is lent nothing and
// refuses as a defect.
func TestALendTheCapabilityCannotDeclareRefusesUndeclared(t *testing.T) {
	t.Parallel()
	material := lendingMaterial(lendingDouble{refuse: true}, map[string]secrets.Material{"alpha-key": servingPair()})
	lent, err := material.lendBound(lendBlock("alpha"), ConsumeAttempt)
	reported := diagnostics.Of(err)
	if lent != nil || len(reported) != 1 || reported[0].Code != "lend.undeclared" {
		t.Fatalf("lent %v with %+v", lent, reported)
	}
	if exits := lendUndeclared.Exits; len(exits) != 1 || exits[0].Kind != diagnostics.ExitDefect {
		t.Fatalf("lend.undeclared names the exits %+v, want the defect report", exits)
	}
	if _, err := material.lendBound(lendBlock("alpha"), MaterialConsumer("unknown")); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != "lend.undeclared" {
		t.Fatalf("an unknown consumer was lent material: %v", err)
	}
	for name, unresolved := range map[string]stepMaterial{
		"no resolver":         {opened: material.opened, base: "bind-1"},
		"no capability":       lendingMaterial(nil, material.opened["bind-1"]),
		"no named references": lendingMaterial(struct{ Capability }{}, material.opened["bind-1"]),
	} {
		lent, err := unresolved.lendBound(lendBlock("alpha"), ConsumeAttempt)
		if reported := diagnostics.Of(err); lent != nil || len(reported) != 1 || reported[0].Code != "lend.undeclared" {
			t.Errorf("a block with %s was lent %v with %+v", name, lent, reported)
		}
	}
}

// The binding proof is lent a map the engine empties once the proof returns,
// so a capability that keeps it holds nothing afterwards.
func TestTheLentMapIsClearedWhenTheCallReturns(t *testing.T) {
	t.Parallel()
	var retained []map[string]secrets.Material
	double := lendingDouble{references: map[string][]string{"alpha": {"alpha-key"}}, retained: &retained}
	h := newHarness(t)
	h.reconfigure(func(c *TestConfig) { c.Capabilities = lendResolver{double} })
	material := lendingMaterial(double, map[string]secrets.Material{"alpha-key": servingPair()})
	if err := h.service.prove(context.Background(), testContextName, lendBlock("alpha"), material); err != nil {
		t.Fatal(err)
	}
	if len(retained) != 1 || len(retained[0]) != 0 {
		t.Fatalf("the proof kept %v after it returned", retained)
	}
	if value, _ := material.opened["bind-1"]["alpha-key"].Part(secrets.CertificatePart); string(value) != "CERT" {
		t.Fatal("clearing the lent map cleared the binding's own material")
	}
	node := lendBlock("node")
	resetter := resettingDouble{lendingDouble: lendingDouble{references: map[string][]string{"node": {"bmc"}}, retained: &retained}, reset: []string{"bmc"}}
	material = lendingMaterial(resetter, map[string]secrets.Material{"bmc": servingPair()})
	target := resetTarget{machine: "node", member: lineageMember{operation: operationstore.Operation{ID: "apply-1"}}, original: node, port: resetter}
	run := invocation{material: material, store: resetStore{block: node}}
	if _, err := h.service.rootDisks(context.Background(), run, Execution{}, []resetTarget{target}, true); err != nil {
		t.Fatal(err)
	}
	if len(retained) != 2 || len(retained[1]) != 0 {
		t.Fatalf("the root reset kept %v after it returned", retained[1:])
	}
	var qualified map[string]secrets.Material
	claim := hostKeyedClaim{machine: "services", knownHostsRef: "pin"}
	_, _ = hostKeyedReservations(capabilityBinding{hostKeyed: []hostKeyedClaim{claim}, reservations: []infrastructureservices.HostReservation{{}}}, func(hostKeyedClaim) map[string]secrets.Material {
		qualified = map[string]secrets.Material{"pin": servingPair()}
		return qualified
	}, nil)
	if len(qualified) != 0 {
		t.Fatalf("the host-key qualifier kept %v after it returned", qualified)
	}
}

// The host-key qualifier reads only the value of the known_hosts Secret its
// claim names, from the binding that presents the Machine block pinning it.
func TestTheHostKeyQualifierReadsOnlyThePinnedKnownHostsValue(t *testing.T) {
	t.Parallel()
	pin := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("pinned"), secrets.PrivateKeyPart: []byte("KEY")})
	material := stepMaterial{
		opened: map[string]map[string]secrets.Material{
			"own":  {"services-known-hosts": servingPair(), "services-key": servingPair()},
			"kept": {"services-known-hosts": pin, "services-key": servingPair()},
		},
		base: "own", steps: map[string]string{"machine-services": "kept"},
	}
	machine := lendBlock("machine-services")
	machine.Object = "services"
	read := hostKeysOf(reconciliation.Plan{Blocks: []reconciliation.Block{machine}}, reconciliation.Plan{}, material)(hostKeyedClaim{machine: "services", knownHostsRef: "services-known-hosts"})
	if got := slices.Sorted(maps.Keys(read)); !slices.Equal(got, []string{"services-known-hosts"}) {
		t.Fatalf("the qualifier read %v", got)
	}
	if parts := read["services-known-hosts"].Parts(); !slices.Equal(parts, []secrets.Part{secrets.ValuePart}) {
		t.Fatalf("the qualifier read the parts %v of the pinned Machine's known_hosts", parts)
	}
}

// lendReaders are the only methods, by receiver and name, that read the reopened bindings.
var lendReaders = map[string][]string{"stepMaterial": {"lendFrom", "lendHostKey", "lendMachinePins", "clear"}, "Service": {"reopenEach"}}

// No engine code reads the reopened bindings but the lend methods: every
// other consumer takes what a narrow loan declares, and no reflection but
// reflect.DeepEqual reaches around them.
func TestOnlyTheLendFunctionsReadTheReopenedBindings(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		for _, read := range openedReads(t, path) {
			t.Errorf("%s reads the reopened bindings outside a lender", read)
		}
		for _, use := range reflection(t, path) {
			t.Errorf("%s reflects beyond reflect.DeepEqual", use)
		}
	}
}

func openedReads(t *testing.T, path string) []string {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var reads []string
	for _, declaration := range file.Decls {
		if function, isFunction := declaration.(*ast.FuncDecl); isFunction && slices.Contains(lendReaders[receiverOf(function)], function.Name.Name) {
			continue
		}
		ast.Inspect(declaration, func(node ast.Node) bool {
			if selector, isSelector := node.(*ast.SelectorExpr); isSelector && selector.Sel.Name == "opened" {
				reads = append(reads, set.Position(selector.Pos()).String())
			}
			return true
		})
	}
	return reads
}

// A local placement asks for no SSH material, whatever it carries.
func TestALocalPlacementListsNoSSHMaterial(t *testing.T) {
	t.Parallel()
	local := machineref.Placement{Connection: machineref.ConnectionLocal, Machine: "controller", PrivateKeyRef: "key", KnownHostsRef: "pin"}
	if files := Materials(local); len(files) != 0 {
		t.Fatalf("a local placement lists %+v", files)
	}
}

func receiverOf(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return ""
	}
	receiver := function.Recv.List[0].Type
	if star, pointer := receiver.(*ast.StarExpr); pointer {
		receiver = star.X
	}
	if name, named := receiver.(*ast.Ident); named {
		return name.Name
	}
	return ""
}

func reflection(t *testing.T, path string) []string {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var uses []string
	for _, imported := range file.Imports {
		if imported.Path.Value == `"unsafe"` || imported.Path.Value == `"reflect"` && imported.Name != nil {
			uses = append(uses, set.Position(imported.Pos()).String())
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		if selector, isSelector := node.(*ast.SelectorExpr); isSelector {
			if pkg, named := selector.X.(*ast.Ident); named && pkg.Name == "reflect" && selector.Sel.Name != "DeepEqual" {
				uses = append(uses, set.Position(selector.Pos()).String())
			}
		}
		return true
	})
	return uses
}

// An aliased or dot import of reflect cannot hide a reflective read from the
// fitness test.
func TestTheFitnessTestRefusesAnAliasedReflectImport(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]string{
		"alias": "package lifecycle\n\nimport r \"reflect\"\n\nfunc peek(m stepMaterial) any { return r.ValueOf(m).FieldByName(\"o\" + \"pened\") }\n",
		"dot":   "package lifecycle\n\nimport . \"reflect\"\n\nfunc peek(m stepMaterial) any { return ValueOf(m) }\n",
	} {
		path := filepath.Join(t.TempDir(), name+".go")
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		if uses := reflection(t, path); len(uses) == 0 {
			t.Errorf("the %s import of reflect passed the fitness test", name)
		}
	}
}

// updatingDouble updates one leaf in place and re-proves ownership with an access key.
type updatingDouble struct {
	lendingDouble
	leaves []string
	reads  map[string][]secrets.Part
}

func (d updatingDouble) SecretLeaves(reconciliation.Block) ([]string, error)  { return d.leaves, nil }
func (d updatingDouble) RemovalLeaves(reconciliation.Block) ([]string, error) { return nil, nil }
func (d updatingDouble) Update(context.Context, Execution) (Result, error)    { return Result{}, nil }
func (d updatingDouble) ObserveUpdate(context.Context, Execution) (Observation, error) {
	return Observation{}, nil
}
func (d updatingDouble) UpdateReads(reconciliation.Block, bool) (map[string][]secrets.Part, error) {
	return d.reads, nil
}

// An update is lent its leaves whole and only the declared parts of what its
// re-proof reads, while the pinned version it compares lends the leaves alone.
func TestAnUpdateIsLentItsReproofReadsButPinsOnlyItsLeaves(t *testing.T) {
	t.Parallel()
	double := updatingDouble{lendingDouble: lendingDouble{references: map[string][]string{"node": {"bind", "access", "other"}}},
		leaves: []string{"bind"}, reads: map[string][]secrets.Part{"access": {secrets.PrivateKeyPart}}}
	bound := map[string]secrets.Material{"bind": servingPair(), "access": servingPair(), "other": servingPair()}
	material := lendingMaterial(double, bound)
	lent, err := material.lendBound(lendBlock("node"), ConsumeUpdate)
	if err != nil || !slices.Equal(slices.Sorted(maps.Keys(lent)), []string{"access", "bind"}) {
		t.Fatalf("the update was lent %v (%v), want only access and bind", slices.Sorted(maps.Keys(lent)), err)
	}
	if got := lent["access"].Parts(); !slices.Equal(got, []secrets.Part{secrets.PrivateKeyPart}) {
		t.Fatalf("the re-proof read was lent the parts %v, want only its private key", got)
	}
	material.pinned = map[string]string{"node": "bind-1"}
	pinned, err := material.lendPinned(lendBlock("node"), reconciliation.Update)
	if err != nil || !slices.Equal(slices.Sorted(maps.Keys(pinned)), []string{"bind"}) {
		t.Fatalf("the pinned version lent %v (%v), want only the leaf", slices.Sorted(maps.Keys(pinned)), err)
	}
}
