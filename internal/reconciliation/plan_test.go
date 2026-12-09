package reconciliation

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func definition(id string, dependencies ...string) BlockDefinition {
	slices.Sort(dependencies)
	return BlockDefinition{
		ID:             id,
		Description:    "serve artifacts for " + id,
		Stage:          StageInfrastructureServices,
		Dependencies:   dependencies,
		Impacts:        []string{"create-container-unit"},
		Groups:         []Group{{ID: "start-service", Description: "start the service", Machines: []string{"controller"}}},
		Kind:           "ArtifactServer",
		Object:         id,
		Implementation: "artifact-server-nginx-v1",
		ContentDigest:  strings.Repeat("a", 64),
		Request:        json.RawMessage(`{"name":"` + id + `"}`),
	}
}

func TestLongOwnedPublicationImpactsKeepTheirExactPath(t *testing.T) {
	target := "/var/lib/bootwright-hosted/" + strings.Repeat("c", 63) + "/services/artifact-server/" +
		strings.Repeat("a", 63) + "/public/private/os/machines/" + strings.Repeat("m", 63) +
		"/ctx-" + strings.Repeat("1", 32) + "/install.iso"
	block := definition("artifacts")
	block.Impacts = []string{"publish-content " + target}
	plan, err := NewPlan(Apply, []BlockDefinition{block})
	if len(block.Impacts[0]) <= maxDescription || err != nil || !slices.Equal(plan.Blocks[0].Impacts, block.Impacts) {
		t.Fatalf("long publication impact was lost: %+v, %v", plan, err)
	}
	for _, impact := range []string{
		"publish-content " + target + "\n",
		"publish-content " + target + "/../other",
		"publish-content " + target + strings.Repeat("a", maxPublicationImpact),
		"unclassified-action " + target,
	} {
		block.Impacts = []string{impact}
		if _, err := NewPlan(Apply, []BlockDefinition{block}); err == nil {
			t.Fatalf("the plan accepted a disallowed long impact %q", impact)
		}
	}
}

func TestPlanOrderAndDigestIgnoreInputOrder(t *testing.T) {
	forward := []BlockDefinition{definition("alpha"), definition("bravo", "alpha"), definition("charlie", "alpha")}
	reversed := []BlockDefinition{definition("charlie", "alpha"), definition("bravo", "alpha"), definition("alpha")}
	first, err := NewPlan(Apply, forward)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewPlan(Apply, reversed)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alpha", "bravo", "charlie"}
	for _, plan := range []Plan{first, second} {
		var got []string
		for _, block := range plan.Blocks {
			got = append(got, block.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("plan order = %v, want %v", got, want)
		}
	}
	firstDigest, err := first.Digest()
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, err := second.Digest()
	if err != nil || firstDigest != secondDigest {
		t.Fatalf("plan digest depends on input order: %s vs %s (%v)", firstDigest, secondDigest, err)
	}
	if len(firstDigest) != 64 {
		t.Fatalf("plan digest = %q", firstDigest)
	}
}

func TestOneClusterCanHoldEightBMCOrigins(t *testing.T) {
	block := definition("cluster")
	for index := range 8 {
		block.Exclusive = append(block.Exclusive, "bmc-media:bmc-"+string(rune('a'+index))+".example.test:443")
	}
	slices.Sort(block.Exclusive)
	if _, err := NewPlan(Apply, []BlockDefinition{block}); err != nil {
		t.Fatalf("the existing eight-node topology cannot hold its media scope: %v", err)
	}
}

func TestPlanDigestChangesWithEveryFrozenField(t *testing.T) {
	base, err := NewPlan(Apply, []BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := base.Digest()
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(BlockDefinition) BlockDefinition{
		"description":    func(d BlockDefinition) BlockDefinition { d.Description = "other"; return d },
		"impacts":        func(d BlockDefinition) BlockDefinition { d.Impacts = []string{"open-listener 1"}; return d },
		"groups":         func(d BlockDefinition) BlockDefinition { d.Groups[0].Machines = []string{"other"}; return d },
		"implementation": func(d BlockDefinition) BlockDefinition { d.Implementation = "other-v1"; return d },
		"contentDigest":  func(d BlockDefinition) BlockDefinition { d.ContentDigest = strings.Repeat("b", 64); return d },
		"request":        func(d BlockDefinition) BlockDefinition { d.Request = json.RawMessage(`{"name":"other"}`); return d },
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := NewPlan(Apply, []BlockDefinition{mutate(definition("alpha"))})
			if err != nil {
				t.Fatal(err)
			}
			digest, err := plan.Digest()
			if err != nil || digest == baseline {
				t.Fatalf("%s does not participate in the plan digest", name)
			}
		})
	}
	destroy, err := NewPlan(Destroy, []BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	if digest, err := destroy.Digest(); err != nil || digest == baseline {
		t.Fatal("the verb does not participate in the plan digest")
	}
}

// A relaxation is frozen only on a removal, enters its digest only when set,
// and an unrelaxed removal encodes exactly as it did before the member existed.
func TestOnlyARemovalFreezesARelaxationAndOnlyASetOneEncodes(t *testing.T) {
	relaxed := definition("alpha")
	relaxed.Relaxation = "metadataClear"
	if _, err := NewPlan(Apply, []BlockDefinition{relaxed}); err == nil {
		t.Fatal("an apply froze a relaxation")
	}
	for _, method := range []string{"metadata-clear", "retain ", strings.Repeat("a", 64)} {
		invalid := definition("alpha")
		invalid.Relaxation = method
		if _, err := NewPlan(Destroy, []BlockDefinition{invalid}); err == nil {
			t.Fatalf("a removal froze the relaxation %q", method)
		}
	}
	plain, err := NewPlan(Destroy, []BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := NewPlan(Destroy, []BlockDefinition{relaxed})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(plain)
	if err != nil || strings.Contains(string(encoded), "relaxation") {
		t.Fatalf("an unrelaxed removal encodes %s (%v)", encoded, err)
	}
	if encoded, err = json.Marshal(frozen); err != nil || !strings.Contains(string(encoded), `"relaxation":"metadataClear"`) {
		t.Fatalf("a relaxed removal encodes %s (%v)", encoded, err)
	}
	var read Plan
	if err := json.Unmarshal(encoded, &read); err != nil || read.Blocks[0].Relaxation != "metadataClear" {
		t.Fatalf("a relaxed removal reads back %+v (%v)", read, err)
	}
	first, err := plain.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if second, err := frozen.Digest(); err != nil || second == first {
		t.Fatal("the relaxation does not participate in the plan digest")
	}
}

// An inverse is frozen only on a removal, names only blocks of its own plan,
// states nothing to take back only beside no effect and kept hosts only beside
// one, is cloned with its block
// and enters the plan digest, never the request digest.
func TestOnlyARemovalFreezesAnInverseAndTheDigestCoversIt(t *testing.T) {
	stated := func(inverse Inverse, impacts ...string) []BlockDefinition {
		alpha, bravo := definition("alpha"), definition("bravo", "alpha")
		alpha.Impacts, alpha.Inverse = append([]string{}, impacts...), &inverse
		return []BlockDefinition{alpha, bravo}
	}
	valid := stated(Inverse{LeavesWith: []string{"bravo"}})
	if _, err := NewPlan(Apply, valid); err == nil {
		t.Fatal("an apply froze an inverse")
	}
	for name, definitions := range map[string][]BlockDefinition{
		"empty":                  stated(Inverse{}),
		"outside the plan":       stated(Inverse{LeavesWith: []string{"charlie"}}),
		"itself":                 stated(Inverse{LeavesWith: []string{"alpha"}}),
		"unordered":              stated(Inverse{LeavesWith: []string{"bravo", "alpha"}}),
		"repeated":               stated(Inverse{LeavesWith: []string{"bravo", "bravo"}}),
		"unordered kept hosts":   stated(Inverse{KeptHosts: []string{"node-2", "node-1"}}, "remove-unit alpha"),
		"unsafe kept host":       stated(Inverse{KeptHosts: []string{"node/1"}}, "remove-unit alpha"),
		"kept with no impacts":   stated(Inverse{KeptHosts: []string{"node-1"}}),
		"blanks a host it drops": stated(Inverse{KeptHosts: []string{"node-1"}, Blanks: []string{"node-2"}}, "remove-unit alpha"),
		"blanks without loss":    stated(Inverse{KeptHosts: []string{"node-1"}, Blanks: []string{"node-1"}}, "remove-unit alpha"),
		"unread and declared":    stated(Inverse{Unread: true, Basis: BasisDeclared}),
	} {
		if _, err := NewPlan(Destroy, definitions); err == nil {
			t.Errorf("a removal froze the %s inverse", name)
		}
	}
	frozen, err := NewPlan(Destroy, valid)
	if err != nil {
		t.Fatalf("a removal refused a valid inverse: %v", diagnostics.Of(err))
	}
	unread, err := NewPlan(Destroy, stated(Inverse{Unread: true}, "remove-unit alpha"))
	if encoded, _ := json.Marshal(unread); err != nil || !strings.Contains(string(encoded), `"inverse":{"unread":true}`) {
		t.Fatalf("a removal whose check reads nothing encodes %s (%v)", encoded, diagnostics.Of(err))
	}
	kept, err := NewPlan(Destroy, stated(Inverse{KeptHosts: []string{"node-1", "node-2"}}, "remove-unit alpha"))
	if encoded, _ := json.Marshal(kept); err != nil || !strings.Contains(string(encoded), `"inverse":{"keptHosts":["node-1","node-2"]}`) {
		t.Fatalf("a removal complete on kept hosts encodes %s (%v)", encoded, diagnostics.Of(err))
	}
	blanked := stated(Inverse{KeptHosts: []string{"node-1", "node-2"}, Blanks: []string{"node-1", "node-2"}, Effects: []LocatedEffect{BlankedRoot("node-1"), BlankedRoot("node-2")}}, "remove-unit alpha")
	blanked[0].Consumes = []string{AuthorizationDataLoss}
	if blanks, err := NewPlan(Destroy, blanked); err != nil || !slices.Equal(blanks.Blocks[0].Inverse.Blanks, []string{"node-1", "node-2"}) {
		t.Fatalf("a removal that blanks its kept hosts' root disks froze %+v (%v)", blanks, diagnostics.Of(err))
	}
	plain, err := NewPlan(Destroy, []BlockDefinition{definition("alpha"), definition("bravo", "alpha")})
	if err != nil {
		t.Fatal(err)
	}
	if encoded, err := json.Marshal(plain); err != nil || strings.Contains(string(encoded), "inverse") {
		t.Fatalf("a removal stating no inverse encodes %s (%v)", encoded, err)
	}
	encoded, err := json.Marshal(frozen)
	if err != nil || !strings.Contains(string(encoded), `"inverse":{"leavesWith":["bravo"]}`) {
		t.Fatalf("a removal stating its inverse encodes %s (%v)", encoded, err)
	}
	block, _ := frozen.Block("alpha")
	block.Inverse.LeavesWith[0] = "changed"
	if again, _ := frozen.Block("alpha"); again.Inverse.LeavesWith[0] != "bravo" {
		t.Fatal("a block's inverse aliases the frozen plan")
	}
	first, _ := plain.Digest()
	if second, err := frozen.Digest(); err != nil || second == first {
		t.Fatal("the inverse does not participate in the plan digest")
	}
	for index := range plain.Blocks {
		if plain.Blocks[index].RequestDigest != frozen.Blocks[index].RequestDigest {
			t.Fatal("the inverse moves a request digest")
		}
	}
	located := func(effects []LocatedEffect, basis string) Inverse {
		return Inverse{LeavesWith: []string{"bravo"}, Effects: effects, Basis: basis}
	}
	leaves := LocatedEffect{Class: EffectConfiguration, Location: "machine/node-1/root", Object: "the unit of alpha", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"bravo"}}}
	setting := LocatedEffect{Class: EffectHostSetting, Location: "machine/node-1/root", Object: "the clock source", Disposition: Disposition{Kind: DispositionRetained, Reason: RetainedOperatorHost}}
	removed := LocatedEffect{Class: EffectData, Location: "service/CephCluster/ceph", Object: "the pool", Disposition: Disposition{Kind: DispositionRemoved}}
	taken := func(block, reason string) LocatedEffect {
		return LocatedEffect{Class: EffectRegenerable, Location: "service/ArtifactServer/registry", Object: "the images", Disposition: Disposition{Kind: DispositionTakenBackBy, Blocks: []string{block}, Reason: reason}}
	}
	if _, err := NewPlan(Destroy, stated(located([]LocatedEffect{taken("bravo", "")}, ""))); err != nil {
		t.Fatalf("a removal refused an effect another step takes back: %v", diagnostics.Of(err))
	}
	effective, err := NewPlan(Destroy, stated(located([]LocatedEffect{leaves, setting}, BasisDeclared)))
	if err != nil {
		t.Fatalf("a removal refused located effects: %v", diagnostics.Of(err))
	}
	if encoded, _ := json.Marshal(effective); !strings.Contains(string(encoded), `"effects":[{"class":"configuration","location":"machine/node-1/root","object":"the unit of alpha","disposition":{"kind":"leaves-with","blocks":["bravo"]}},{"class":"host-setting","location":"machine/node-1/root","object":"the clock source","disposition":{"kind":"retained","reason":"operator-owned-host"}}],"basis":"declared"`) {
		t.Fatalf("located effects encode %s", encoded)
	}
	copied := clone(effective.Blocks[0].BlockDefinition)
	copied.Inverse.Effects[0].Disposition.Blocks[0] = "charlie"
	if effective.Blocks[0].Inverse.Effects[0].Disposition.Blocks[0] != "bravo" {
		t.Fatal("a cloned definition shares the steps its effect leaves with")
	}
	for name, inverse := range map[string]Inverse{
		"unknown class":            located([]LocatedEffect{{Class: "residue", Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionRemoved}}}, ""),
		"outside the grammar":      located([]LocatedEffect{{Class: EffectData, Location: "machine/node-1/attic", Object: "x", Disposition: Disposition{Kind: DispositionRemoved}}}, ""),
		"no disposition":           located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x"}}, ""),
		"unknown reason":           located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionRetained, Reason: "forgotten"}}}, ""),
		"leaves with another":      located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"alpha"}}}}, ""),
		"leaves outside the plan":  {Effects: []LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"charlie"}}}}},
		"leaves with no step":      located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionLeavesWith}}}, ""),
		"leaves with a step twice": located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"bravo", "bravo"}}}}, ""),
		"removed naming a step":    located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionRemoved, Blocks: []string{"bravo"}}}}, ""),
		"unordered":                located([]LocatedEffect{setting, leaves}, ""),
		"repeated":                 located([]LocatedEffect{setting, setting}, ""),
		"unknown basis":            located(nil, "observed"),
		"declared beside removal":  located([]LocatedEffect{removed}, BasisDeclared),
		"taken back outside":       located([]LocatedEffect{taken("charlie", "")}, ""),
		"taken back by itself":     located([]LocatedEffect{taken("alpha", "")}, ""),
		"taken back on a machine":  located([]LocatedEffect{{Class: EffectData, Location: "machine/node-1/root", Object: "x", Disposition: Disposition{Kind: DispositionTakenBackBy, Blocks: []string{"bravo"}}}}, ""),
		"taken back on controller": located([]LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionTakenBackBy, Blocks: []string{"bravo"}}}}, ""),
		"taken back with reason":   located([]LocatedEffect{taken("bravo", RetainedOperatorHost)}, ""),
		"taken back by two steps":  located([]LocatedEffect{{Class: EffectRegenerable, Location: "service/ArtifactServer/registry", Object: "the images", Disposition: Disposition{Kind: DispositionTakenBackBy, Blocks: []string{"bravo", "alpha"}}}}, ""),
		"taken back with an exit":  located([]LocatedEffect{{Class: EffectRegenerable, Location: "service/ArtifactServer/registry", Object: "the images", Disposition: Disposition{Kind: DispositionTakenBackBy, Blocks: []string{"bravo"}, Exit: "x"}}}, ""),
	} {
		if _, err := NewPlan(Destroy, stated(inverse)); err == nil {
			t.Errorf("a removal froze the %s effects", name)
		}
	}
	if _, err := NewPlan(Destroy, stated(located(nil, BasisDeclared), "remove-unit alpha")); err == nil {
		t.Error("a removal settled by declaration performs an effect")
	}
	baseline, _ := effective.Digest()
	for name, change := range map[string]func(*Inverse){
		"class":       func(inverse *Inverse) { inverse.Effects[1].Class = EffectData },
		"object":      func(inverse *Inverse) { inverse.Effects[1].Object = "the clock" },
		"disposition": func(inverse *Inverse) { inverse.Effects[1].Disposition.Reason = RetainedSetOnly },
		"basis":       func(inverse *Inverse) { inverse.Basis = "" },
	} {
		moved, _ := effective.Block("alpha")
		change(moved.Inverse)
		other, _ := effective.Block("bravo")
		definitions := []BlockDefinition{moved.BlockDefinition, other.BlockDefinition}
		replanned, err := NewPlan(Destroy, definitions)
		if digest, _ := replanned.Digest(); err != nil || digest == baseline {
			t.Errorf("a moved effect %s keeps the plan digest (%v)", name, diagnostics.Of(err))
		}
	}
	relaxed := func(loci ...RelaxedLocus) Inverse { return Inverse{LeavesWith: []string{"bravo"}, Relaxed: loci} }
	part := RelaxedLocus{Machine: "tie", Method: RelaxAbandon}
	partly, err := NewPlan(Destroy, stated(relaxed(part)))
	if err != nil {
		t.Fatalf("a removal refused a relaxed part: %v", diagnostics.Of(err))
	}
	if encoded, _ := json.Marshal(partly); !strings.Contains(string(encoded), `"relaxed":[{"machine":"tie","method":"abandon"}]`) {
		t.Fatalf("a relaxed part encodes %s", encoded)
	}
	elsewhere := stated(relaxed(part))
	elsewhere[0].Relaxation = RelaxAbandon
	if _, err := NewPlan(Destroy, elsewhere); err != nil {
		t.Fatalf("a removal refused a whole relaxation held by another Machine: %v", diagnostics.Of(err))
	}
	whole := stated(relaxed(RelaxedLocus{Machine: "arbiter", Method: RelaxAbandon}, part))
	whole[0].Relaxation = RelaxAbandon
	for name, definitions := range map[string][]BlockDefinition{
		"unknown method":        stated(relaxed(RelaxedLocus{Machine: "tie", Method: "forget"})),
		"unsafe Machine":        stated(relaxed(RelaxedLocus{Machine: "Tie/1", Method: RelaxAbandon})),
		"unordered":             stated(relaxed(part, RelaxedLocus{Machine: "arbiter", Method: RelaxAbandon})),
		"repeated":              stated(relaxed(part, part)),
		"on a whole relaxation": whole,
	} {
		if _, err := NewPlan(Destroy, definitions); err == nil {
			t.Errorf("a removal froze the %s relaxed part", name)
		}
	}
	if digest, _ := partly.Digest(); digest == baseline {
		t.Error("a relaxed part keeps the plan digest")
	}
	aliased, _ := effective.Block("alpha")
	aliased.Inverse.Effects[0].Object = "changed"
	if again, _ := effective.Block("alpha"); again.Inverse.Effects[0].Object != "the unit of alpha" {
		t.Fatal("a block's effects alias the frozen plan")
	}
}

// A custody effect is the engine's: no capability claims the custody object,
// a frozen one names its own step's entry as a silent credential or a removed
// loss of data, and every withdraw-access impact names such a loss of its step.
func TestACustodyEffectAndItsWithdrawalBindToTheirOwnStep(t *testing.T) {
	t.Parallel()
	stated := func(effects []LocatedEffect, impacts ...string) []BlockDefinition {
		alpha, bravo := definition("alpha"), definition("bravo", "alpha")
		alpha.Impacts = append([]string{}, impacts...)
		alpha.Consumes = ConsumedBy(effects)
		alpha.Inverse = &Inverse{LeavesWith: []string{"bravo"}, Effects: effects}
		return []BlockDefinition{alpha, bravo}
	}
	silent := LocatedEffect{Class: EffectCredential, Location: "cluster/lab", Object: CustodyObject("alpha", "kubeconfig"), Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: []string{"bravo"}}}
	lost := RemovedEffect(EffectData, "cluster/lab", CustodyObject("alpha", "kubeconfig"))
	withdraws := WithdrawsAccessImpact + " alpha/kubeconfig (export it first with bootwright cluster kubeconfig --context lab --name lab)"
	for name, definitions := range map[string][]BlockDefinition{
		"silent":    stated([]LocatedEffect{silent}),
		"withdrawn": stated([]LocatedEffect{lost}, withdraws),
	} {
		if _, err := NewPlan(Destroy, definitions); err != nil {
			t.Errorf("a removal refused the %s custody effect: %v", name, diagnostics.Of(err))
		}
	}
	for name, definitions := range map[string][]BlockDefinition{
		"another step's entry":           stated([]LocatedEffect{RemovedEffect(EffectData, "cluster/lab", CustodyObject("bravo", "kubeconfig"))}, WithdrawsAccessImpact+" bravo/kubeconfig"),
		"an unknown class":               stated([]LocatedEffect{RemovedEffect(EffectConfiguration, "cluster/lab", CustodyObject("alpha", "kubeconfig"))}),
		"a retained entry":               stated([]LocatedEffect{RetainedEffect(EffectData, "cluster/lab", CustodyObject("alpha", "kubeconfig"), RetainedOperatorWaiver)}),
		"a loss with no withdrawal":      stated([]LocatedEffect{lost}),
		"a withdrawal of no effect":      stated(nil, withdraws),
		"a withdrawal of a silent entry": stated([]LocatedEffect{silent}, withdraws),
		"a withdrawal of another entry":  stated([]LocatedEffect{lost}, withdraws, WithdrawsAccessImpact+" alpha/console-password"),
	} {
		if _, err := NewPlan(Destroy, definitions); err == nil {
			t.Errorf("a removal froze %s", name)
		}
	}
	for _, object := range []string{CustodyObject("alpha", "kubeconfig"), "custody of the console"} {
		if (LocatedEffect{Class: EffectCredential, Location: "cluster/lab", Object: object}).ValidClaim() {
			t.Errorf("a capability claimed the custody object %q", object)
		}
	}
}

// Each row isolates one check of a leaves-with list: otherwise valid, inside
// the step's leavesWith where it states one, and accepted once that check is
// met.
func TestALeavesWithListIsSortedAndNeverNamesItsOwnStep(t *testing.T) {
	build := func(leavesWith, blocks []string) []BlockDefinition {
		alpha, bravo, charlie := definition("alpha"), definition("bravo", "alpha"), definition("charlie", "alpha")
		alpha.Impacts = []string{}
		alpha.Inverse = &Inverse{LeavesWith: leavesWith, Effects: []LocatedEffect{{Class: EffectData, Location: "controller", Object: "x", Disposition: Disposition{Kind: DispositionLeavesWith, Blocks: blocks}}}}
		return []BlockDefinition{alpha, bravo, charlie}
	}
	for name, test := range map[string]struct{ refused, accepted []BlockDefinition }{
		"unsorted":        {build([]string{"bravo", "charlie"}, []string{"charlie", "bravo"}), build([]string{"bravo", "charlie"}, []string{"bravo", "charlie"})},
		"naming its step": {build(nil, []string{"alpha"}), build(nil, []string{"bravo"})},
	} {
		if _, err := NewPlan(Destroy, test.refused); err == nil {
			t.Errorf("a removal froze a leaves-with list %s", name)
		}
		if _, err := NewPlan(Destroy, test.accepted); err != nil {
			t.Errorf("the %s row's valid list is refused: %v", name, diagnostics.Of(err))
		}
	}
}

// A removal freezes each step's power need per Machine and its influence:
// rows ordered by Machine, off before on, each power off or on, safe bounded
// names; only a removal freezes them, a clone owns them and the digest covers them.
func TestARemovalFreezesItsHostColumnOrderedAndBounded(t *testing.T) {
	stated := func(inverse Inverse) []BlockDefinition {
		alpha, bravo := definition("alpha"), definition("bravo", "alpha")
		alpha.Impacts, alpha.Inverse = []string{"remove-unit alpha"}, &inverse
		return []BlockDefinition{alpha, bravo}
	}
	many, both := make([]HostNeed, 0, MaxMachines+1), make([]HostNeed, 0, 2*MaxMachines)
	for index := range MaxMachines + 1 {
		many = append(many, HostNeed{Machine: fmt.Sprintf("node-%04d", index), Power: PowerOff})
	}
	for index := range MaxMachines {
		both = append(both, HostNeed{Machine: fmt.Sprintf("node-%04d", index), Power: PowerOff}, HostNeed{Machine: fmt.Sprintf("node-%04d", index), Power: PowerOn})
	}
	if _, err := NewPlan(Destroy, stated(Inverse{Hosts: both})); err != nil {
		t.Fatalf("a removal needing every one of %d Machines both off and on refused: %v", MaxMachines, diagnostics.Of(err))
	}
	for name, definitions := range map[string][]BlockDefinition{
		"unordered rows":      stated(Inverse{Hosts: []HostNeed{{Machine: "node-2", Power: PowerOff}, {Machine: "node-1", Power: PowerOff}}}),
		"on before off":       stated(Inverse{Hosts: []HostNeed{{Machine: "node-1", Power: PowerOn}, {Machine: "node-1", Power: PowerOff}}}),
		"duplicate row":       stated(Inverse{Hosts: []HostNeed{{Machine: "node-1", Power: PowerOff}, {Machine: "node-1", Power: PowerOff}}}),
		"reachable":           stated(Inverse{Hosts: []HostNeed{{Machine: "node-1", Power: "reachable"}}}),
		"no power":            stated(Inverse{Hosts: []HostNeed{{Machine: "node-1"}}}),
		"unsafe machine":      stated(Inverse{Hosts: []HostNeed{{Machine: "node/1", Power: PowerOff}}}),
		"too many rows":       stated(Inverse{Hosts: many}),
		"unordered influence": stated(Inverse{Influence: []string{"node-2", "node-1"}}),
		"repeated influence":  stated(Inverse{Influence: []string{"node-1", "node-1"}}),
		"unsafe influence":    stated(Inverse{Influence: []string{"Node-1"}}),
	} {
		if _, err := NewPlan(Destroy, definitions); err == nil {
			t.Errorf("a removal froze the %s host column", name)
		}
	}
	column := Inverse{Hosts: []HostNeed{{Machine: "node-1", Power: PowerOff}, {Machine: "node-1", Power: PowerOn}, {Machine: "node-2", Power: PowerOn}}, Influence: []string{"node-1", "node-2"}}
	if _, err := NewPlan(Apply, stated(column)); err == nil {
		t.Fatal("an apply froze a host column")
	}
	frozen, err := NewPlan(Destroy, stated(column))
	if err != nil {
		t.Fatalf("a removal refused a valid host column: %v", diagnostics.Of(err))
	}
	encoded, err := json.Marshal(frozen)
	if err != nil || !strings.Contains(string(encoded), `"inverse":{"hosts":[{"machine":"node-1","power":"off"},{"machine":"node-1","power":"on"},{"machine":"node-2","power":"on"}],"influence":["node-1","node-2"]}`) {
		t.Fatalf("a removal stating its host column encodes %s (%v)", encoded, err)
	}
	block, _ := frozen.Block("alpha")
	block.Inverse.Hosts[0].Power, block.Inverse.Influence[0] = PowerOn, "changed"
	if again, _ := frozen.Block("alpha"); again.Inverse.Hosts[0].Power != PowerOff || again.Inverse.Influence[0] != "node-1" {
		t.Fatal("a block's host column aliases the frozen plan")
	}
	survived, err := NewPlan(Destroy, stated(Inverse{Survivors: []Survivor{{Machine: "node-1"}}}))
	if err != nil {
		t.Fatal(err)
	}
	block, _ = survived.Block("alpha")
	block.Inverse.Survivors[0].Machine = "changed"
	if again, _ := survived.Block("alpha"); again.Inverse.Survivors[0].Machine != "node-1" {
		t.Fatal("a block's survivors alias the frozen plan")
	}
	plain, err := NewPlan(Destroy, stated(Inverse{Influence: []string{"node-1", "node-2"}}))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := plain.Digest()
	if second, err := frozen.Digest(); err != nil || second == first {
		t.Fatal("the host column does not participate in the plan digest")
	}
}

func TestPlanRefusesInvalidGraphs(t *testing.T) {
	cyclic := []BlockDefinition{definition("alpha", "bravo"), definition("bravo", "alpha")}
	duplicate := []BlockDefinition{definition("alpha"), definition("alpha")}
	unknown := []BlockDefinition{definition("alpha", "missing")}
	selfish := []BlockDefinition{definition("alpha", "alpha")}
	for name, definitions := range map[string][]BlockDefinition{
		"cycle": cyclic, "duplicate": duplicate, "unknown dependency": unknown, "self dependency": selfish,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewPlan(Apply, definitions); err == nil {
				t.Fatal("invalid graph produced a plan")
			}
		})
	}
}

// A cycle refuses naming its blocks, so a nested provider whose host waits
// on its own child is told which references close the loop.
func TestPlanRefusesACycleByNamingItsBlocks(t *testing.T) {
	_, err := NewPlan(Apply, []BlockDefinition{definition("addon-gitops-host", "machine-child-0"), definition("cluster-install-host"),
		definition("machine-child-0", "substrate-host-child"), definition("substrate-host-child", "addon-gitops-host", "cluster-install-host")})
	want := "addon-gitops-host -> machine-child-0 -> substrate-host-child -> addon-gitops-host"
	if found := diagnostics.Of(err); len(found) != 1 || !strings.Contains(found[0].Message, want) {
		t.Fatalf("the cycle was refused as %v, want it named %q", found, want)
	}
}

func TestPlanRefusesUnsafeBlockContent(t *testing.T) {
	for name, mutate := range map[string]func(BlockDefinition) BlockDefinition{
		"empty identity":        func(d BlockDefinition) BlockDefinition { d.ID = ""; return d },
		"uppercase identity":    func(d BlockDefinition) BlockDefinition { d.ID = "Alpha"; return d },
		"trailing dash":         func(d BlockDefinition) BlockDefinition { d.ID = "alpha-"; return d },
		"control description":   func(d BlockDefinition) BlockDefinition { d.Description = "a\nb"; return d },
		"escape description":    func(d BlockDefinition) BlockDefinition { d.Description = "a\x1b[31mb"; return d },
		"empty description":     func(d BlockDefinition) BlockDefinition { d.Description = ""; return d },
		"short digest":          func(d BlockDefinition) BlockDefinition { d.ContentDigest = "abc"; return d },
		"uppercase digest":      func(d BlockDefinition) BlockDefinition { d.ContentDigest = strings.Repeat("A", 64); return d },
		"missing kind":          func(d BlockDefinition) BlockDefinition { d.Kind = ""; return d },
		"empty group machines":  func(d BlockDefinition) BlockDefinition { d.Groups[0].Machines = nil; return d },
		"unsorted machines":     func(d BlockDefinition) BlockDefinition { d.Groups[0].Machines = []string{"b", "a"}; return d },
		"duplicate group":       func(d BlockDefinition) BlockDefinition { d.Groups = append(d.Groups, d.Groups[0]); return d },
		"unsorted dependencies": func(d BlockDefinition) BlockDefinition { d.Dependencies = []string{"b", "a"}; return d },
		"request array":         func(d BlockDefinition) BlockDefinition { d.Request = json.RawMessage(`[]`); return d },
		"request trailing":      func(d BlockDefinition) BlockDefinition { d.Request = json.RawMessage(`{} {}`); return d },
		"request spaced":        func(d BlockDefinition) BlockDefinition { d.Request = json.RawMessage(`{ "a": 1 }`); return d },
		"request unordered":     func(d BlockDefinition) BlockDefinition { d.Request = json.RawMessage(`{"b":1,"a":2}`); return d },
		"request empty":         func(d BlockDefinition) BlockDefinition { d.Request = nil; return d },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewPlan(Apply, []BlockDefinition{mutate(definition("alpha"))}); err == nil {
				t.Fatal("unsafe block content produced a plan")
			}
		})
	}
}

func TestPlanRefusesUnknownVerbAndOversizedGraph(t *testing.T) {
	if _, err := NewPlan("reconcile", []BlockDefinition{definition("alpha")}); err == nil {
		t.Fatal("an unknown verb produced a plan")
	}
	definitions := make([]BlockDefinition, 0, MaxBlocks+1)
	for index := range MaxBlocks + 1 {
		definitions = append(definitions, definition("block-"+ordinal(index)))
	}
	if _, err := NewPlan(Apply, definitions); err == nil {
		t.Fatal("an oversized graph produced a plan")
	}
}

func TestPlanTooLargeNamesItsCountLimitAndLargestFamilies(t *testing.T) {
	definitions := make([]BlockDefinition, 0, MaxBlocks+1)
	for index := range MaxBlocks + 1 {
		d := definition("block-" + ordinal(index))
		switch {
		case index < MaxBlocks/2:
			d.Family = "ceph-host"
		case index < MaxBlocks*3/4:
			d.Family = "substrate-machine"
		case index < MaxBlocks*9/10:
			d.Family = "physical-erase"
		default:
			d.Family = ""
		}
		definitions = append(definitions, d)
	}
	_, err := NewPlan(Apply, definitions)
	issues := diagnostics.Of(err)
	if len(issues) != 1 || issues[0].Code != "records.plan-too-large" ||
		issues[0].Message != fmt.Sprintf("lifecycle plan has %d blocks, over its limit of %d; its largest families are ceph-host %d, substrate-machine %d, physical-erase %d",
			MaxBlocks+1, MaxBlocks, MaxBlocks/2, MaxBlocks*3/4-MaxBlocks/2, MaxBlocks*9/10-MaxBlocks*3/4) ||
		!strings.Contains(issues[0].Remediation, "the Ceph hosts of one context are bounded by the supported context size in ceph.md") {
		t.Fatalf("refusal = %+v", issues)
	}
	if _, err := NewPlan(Apply, definitions[:MaxBlocks]); err != nil {
		t.Fatalf("a plan at its limit refuses: %v", diagnostics.Of(err))
	}
}

func TestRetainClosedRefusesAnOrderGap(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{definition("a", "b"), definition("b", "c"), definition("c"), definition("d")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = plan.RetainClosed([]string{"a", "c"})
	issues := diagnostics.Of(err)
	if len(issues) != 1 || issues[0].Code != "records.plan-invalid" || issues[0].Message != "lifecycle narrowing keeps block a and block c but drops block b, which orders them" {
		t.Fatalf("refusal = %+v", issues)
	}
	for _, kept := range [][]string{{"a", "b"}, {"a", "b", "c"}, {"a", "d"}, {"c", "d"}} {
		narrowed, err := plan.RetainClosed(kept)
		if err != nil {
			t.Fatalf("%v refuses: %v", kept, diagnostics.Of(err))
		}
		retained, err := plan.Retain(kept)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(narrowed, retained) {
			t.Fatalf("%v narrows to %+v, not %+v", kept, narrowed, retained)
		}
	}
}

func ordinal(value int) string {
	digits := "0123456789"
	if value == 0 {
		return "0"
	}
	var out []byte
	for value > 0 {
		out = append([]byte{digits[value%10]}, out...)
		value /= 10
	}
	return string(out)
}

func TestInverseReversesOrderAndPreservesBlocks(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{definition("alpha"), definition("bravo", "alpha")})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	if inverse.Verb != Destroy || len(inverse.Blocks) != 2 || inverse.Blocks[0].ID != "bravo" || inverse.Blocks[1].ID != "alpha" {
		t.Fatalf("inverse = %+v", inverse)
	}
	if inverse.Blocks[0].RequestDigest != plan.Blocks[1].RequestDigest {
		t.Fatal("inverse changed a frozen request digest")
	}
}

// Order alone does not remove dependents first: the executor starts the blocks
// whose dependencies are done, so the edges have to turn around with it.
func TestInverseTurnsEveryDependencyIntoItsDependent(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"), definition("bravo", "alpha"), definition("charlie", "alpha"),
	})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	alpha, _ := inverse.Block("alpha")
	if !slices.Equal(alpha.Dependencies, []string{"bravo", "charlie"}) {
		t.Fatalf("alpha waits on %v", alpha.Dependencies)
	}
	bravo, _ := inverse.Block("bravo")
	if len(bravo.Dependencies) != 0 {
		t.Fatalf("bravo waits on %v", bravo.Dependencies)
	}
	if got := ids(Ready(inverse, map[string]BlockState{})); !slices.Equal(got, []string{"bravo", "charlie"}) {
		t.Fatalf("a removal started %v before every dependent was gone", got)
	}
	if got := ids(inverse.Blocks); !slices.Equal(got, []string{"bravo", "charlie", "alpha"}) {
		t.Fatalf("removal order = %v", got)
	}
}

func TestPlanValuesAreCopiedAtTheBoundary(t *testing.T) {
	source := definition("alpha")
	plan, err := NewPlan(Apply, []BlockDefinition{source})
	if err != nil {
		t.Fatal(err)
	}
	source.Impacts[0] = "mutated"
	source.Groups[0].Machines[0] = "mutated"
	source.Request[2] = 'X'
	if plan.Blocks[0].Impacts[0] == "mutated" || plan.Blocks[0].Groups[0].Machines[0] == "mutated" {
		t.Fatal("the plan aliases its caller's mutable collections")
	}
	block, _ := plan.Block("alpha")
	block.Impacts[0] = "mutated"
	if plan.Blocks[0].Impacts[0] == "mutated" {
		t.Fatal("Block returns an alias of the frozen plan")
	}
}

// The plan is written wave by wave, keeping step numbers stable independently
// of ready-work priority. A block that waits for nothing sits
// with every other block that waits for nothing, however deep its own
// dependents go, and one arbitrary sequential walk of the graph no longer
// decides where it is printed.
func TestPlanOrderGroupsBlocksByTheWaveTheyCanStartIn(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"),
		definition("bravo", "alpha"),
		definition("zulu"),
		definition("charlie", "bravo"),
		definition("yankee", "zulu"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, block := range plan.Blocks {
		got = append(got, block.ID)
	}
	want := []string{"alpha", "zulu", "bravo", "yankee", "charlie"}
	if !slices.Equal(got, want) {
		t.Fatalf("plan order = %v, want %v", got, want)
	}
	schedule := ScheduleOf(plan, nil)
	if schedule.Count != 3 || schedule.Widest != 2 {
		t.Fatalf("schedule = %d waves, widest %d", schedule.Count, schedule.Widest)
	}
	if schedule.Waves["alpha"] != 0 || schedule.Waves["bravo"] != 1 || schedule.Waves["charlie"] != 2 {
		t.Fatalf("waves = %v", schedule.Waves)
	}
	// The first wave counts too: a schedule that measured only the blocks with
	// dependencies would report a plan of four roots as one step at a time.
	wide, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"), definition("bravo"), definition("charlie"),
		definition("delta", "alpha"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if schedule := ScheduleOf(wide, nil); schedule.Count != 2 || schedule.Widest != 3 {
		t.Fatalf("schedule = %d waves, widest %d, want 2 and 3", schedule.Count, schedule.Widest)
	}
	// A block sits one wave past the deepest block it waits for, never past
	// the first, so a long chain never overlaps what follows it.
	deep, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"),
		definition("bravo", "alpha"),
		definition("charlie", "alpha", "bravo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if wave := ScheduleOf(deep, nil).Waves["charlie"]; wave != 2 {
		t.Fatalf("deepest dependency wave = %d, want 2", wave)
	}
}

func TestScheduleWidthCountsOnlyWhatClaimsAndThrottlesAdmitTogether(t *testing.T) {
	var shared, throttled, mixed []BlockDefinition
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet", "kilo", "lima"} {
		one := definition(name)
		one.Exclusive = []string{"ceph-orchestrator/example"}
		shared = append(shared, one)
		two := definition(name)
		two.Throttle = "ceph-orchestrator/example"
		throttled = append(throttled, two)
		three := definition(name)
		three.Throttle = "ceph-orchestrator/example"
		if name < "d" {
			three.Exclusive = []string{"ceph-orchestrator/example"}
		}
		mixed = append(mixed, three)
	}
	for _, test := range []struct {
		name        string
		definitions []BlockDefinition
		throttle    int
		widest      int
	}{
		{"one shared claim", shared, 4, 1},
		{"one throttle", throttled, 4, 4},
		{"an unbounded throttle", throttled, 0, 12},
		{"claims inside a throttle", mixed, 8, 8},
		{"claims inside a narrow throttle", mixed, 2, 2},
	} {
		plan, err := NewPlan(Apply, test.definitions)
		if err != nil {
			t.Fatal(err)
		}
		if schedule := ScheduleOf(plan, bounded(test.throttle)); schedule.Count != 1 || schedule.Widest != test.widest {
			t.Errorf("%s: %d waves, widest %d, want 1 and %d", test.name, schedule.Count, schedule.Widest, test.widest)
		}
	}
}

// Every block sits after each block it waits for, whatever else the order
// groups together, because the order is what continuation and removal replay.
func TestPlanOrderNeverPrecedesADependency(t *testing.T) {
	plan, err := NewPlan(Apply, []BlockDefinition{
		definition("alpha"), definition("bravo", "alpha"), definition("charlie", "bravo"),
		definition("delta"), definition("echo", "delta", "charlie"),
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for index, block := range plan.Blocks {
		for _, dependency := range block.Dependencies {
			position, ordered := seen[dependency]
			if !ordered || position >= index {
				t.Fatalf("%s precedes its dependency %s", block.ID, dependency)
			}
		}
		seen[block.ID] = index
	}
}

// A block may name host resources it does not share while it runs. The plan
// freezes them with everything else it froze, so what a removal must not run
// beside is the same set its apply declared.
func TestExclusiveResourcesAreFrozenAndBounded(t *testing.T) {
	block := definition("alpha")
	block.Exclusive = []string{"path:/srv/tree"}
	plan, err := NewPlan(Apply, []BlockDefinition{block, definition("bravo")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Blocks[0].Exclusive, []string{"path:/srv/tree"}) {
		t.Fatalf("exclusive = %v", plan.Blocks[0].Exclusive)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range inverse.Blocks {
		if removed.ID != "alpha" {
			continue
		}
		if !slices.Equal(removed.Exclusive, []string{"path:/srv/tree"}) {
			t.Fatalf("a removal dropped what its apply would not share: %v", removed.Exclusive)
		}
	}
	unordered := definition("charlie")
	unordered.Exclusive = []string{"path:/srv/b", "path:/srv/a"}
	if _, err := NewPlan(Apply, []BlockDefinition{unordered}); err == nil {
		t.Fatal("an unordered exclusive set was frozen")
	}
	repeated := definition("delta")
	repeated.Exclusive = []string{"path:/srv/a", "path:/srv/a"}
	if _, err := NewPlan(Apply, []BlockDefinition{repeated}); err == nil {
		t.Fatal("a repeated exclusive resource was frozen")
	}
	oversized := definition("echo")
	for index := range MaxExclusive + 1 {
		oversized.Exclusive = append(oversized.Exclusive, "path:/srv/"+string(rune('a'+index)))
	}
	if _, err := NewPlan(Apply, []BlockDefinition{oversized}); err == nil {
		t.Fatal("an unbounded exclusive set was frozen")
	}
}

// A list a block always carries has one encoding when it is empty, so a
// frozen plan never reads null for it, however the plan was built.
func TestAPlanEncodesEveryUnsetListAsEmpty(t *testing.T) {
	bare := definition("bare")
	bare.Dependencies, bare.Impacts, bare.Consumes, bare.Groups = nil, nil, nil, nil
	plan, err := NewPlan(Apply, []BlockDefinition{bare})
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := plan.Inverse()
	if err != nil {
		t.Fatal(err)
	}
	retained, err := plan.Retain([]string{"bare"})
	if err != nil {
		t.Fatal(err)
	}
	for name, built := range map[string]Plan{"the plan": plan, "its inverse": inverse, "its retained part": retained} {
		data, err := json.Marshal(built)
		if err != nil {
			t.Fatal(err)
		}
		for _, member := range []string{`"dependencies":[]`, `"impacts":[]`, `"consumes":[]`, `"groups":[]`} {
			if !strings.Contains(string(data), member) {
				t.Errorf("%s does not encode %s: %s", name, member, data)
			}
		}
		if strings.Contains(string(data), "null") {
			t.Errorf("%s encodes null: %s", name, data)
		}
		block, found := built.Block("bare")
		if !found || block.Dependencies == nil || block.Impacts == nil || block.Consumes == nil || block.Groups == nil {
			t.Errorf("%s hands out a nil list: %+v", name, block)
		}
	}
}

func TestAnExternalTargetGivesNoEdgeAndAMissingOneRefuses(t *testing.T) {
	consumer := definition("ceph-consumer-a")
	consumer.Kind, consumer.Object = "CephConsumer", "a"
	consumer.Requires = []ObjectRef{{Kind: "DNSServer", Object: "site", Field: "spec.dataFoundation.objectGatewayRef"}, {Kind: "DNSServer", Object: "lab"}}
	managed := definition("dns-server-lab")
	managed.Kind, managed.Object = "DNSServer", "lab"
	external := func(target ObjectRef) bool { return target == ObjectRef{Kind: "DNSServer", Object: "site"} }
	resolved, outside, err := ResolveRequirementsBeside([]BlockDefinition{consumer, managed}, external)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if !slices.Equal(resolved[0].Dependencies, []string{"dns-server-lab"}) || resolved[0].Requires != nil || !slices.Equal(outside, []ObjectRef{{Kind: "DNSServer", Object: "site"}}) {
		t.Fatalf("the consumer resolves to %+v beside %v", resolved[0], outside)
	}
	for _, besides := range []func(ObjectRef) bool{nil, func(ObjectRef) bool { return false }} {
		_, _, err = ResolveRequirementsBeside([]BlockDefinition{consumer, managed}, besides)
		issues := diagnostics.Of(err)
		if len(issues) != 1 || issues[0].Code != "records.plan-invalid" || issues[0].Message !=
			"lifecycle block ceph-consumer-a of CephConsumer/a requires DNSServer/site through spec.dataFoundation.objectGatewayRef, which no block in this plan realizes" {
			t.Fatalf("a missing target refuses %+v", issues)
		}
	}
	consumer.Requires = []ObjectRef{{Kind: "DNSServer", Object: "lab", Field: "spec.dataFoundation.objectGatewayRef"}}
	resolved, outside, err = ResolveRequirementsBeside([]BlockDefinition{consumer, managed}, func(ObjectRef) bool { return true })
	if err != nil || !slices.Equal(resolved[0].Dependencies, []string{"dns-server-lab"}) || outside != nil {
		t.Fatalf("a realized target resolves to %v beside %v, %v", resolved, outside, diagnostics.Of(err))
	}
}

func TestARecordedAnswerFreezesOnlyAClosedShapeOverDeclaredEffects(t *testing.T) {
	consumer := LocatedEffect{Class: EffectCredential, Location: "external/satellite", Object: "the consumer of alpha", Disposition: Disposition{Kind: DispositionAbsent}}
	media := LocatedEffect{Class: EffectConfiguration, Location: "machine/node-1/bmc", Object: "the media of alpha", Disposition: Disposition{Kind: DispositionRemoved}}
	stated := func(recorded *Recorded, effects ...LocatedEffect) []BlockDefinition {
		alpha := definition("alpha")
		alpha.Impacts, alpha.Inverse = []string{"remove-unit alpha"}, &Inverse{Effects: effects, Recorded: recorded}
		return []BlockDefinition{alpha}
	}
	for name, definitions := range map[string][]BlockDefinition{
		"empty":                   stated(&Recorded{}, media),
		"unknown answer":          stated(&Recorded{Answer: "maybe"}, media),
		"probe without a wait":    stated(&Recorded{Answer: RecordedProbe}, media),
		"probe too short":         stated(&Recorded{Answer: RecordedProbe, WaitSeconds: MinimumProbeWait - 1}, media),
		"probe too long":          stated(&Recorded{Answer: RecordedProbe, WaitSeconds: MaximumProbeWait + 1}, media),
		"wait without a probe":    stated(&Recorded{Answer: RecordedSkip, WaitSeconds: 600}, media),
		"absent naming no effect": stated(&Recorded{Answer: RecordedSkip, Absent: []string{"credential external/other \"x\""}}, media),
		"absent effect unnamed":   stated(&Recorded{Answer: RecordedSkip}, consumer),
		"absent without answer":   stated(nil, consumer),
		"named but not absent":    stated(&Recorded{Answer: RecordedSkip, Absent: []string{media.Key()}}, media),
		"absent repeated":         stated(&Recorded{Answer: RecordedSkip, Absent: []string{consumer.Key(), consumer.Key()}}, consumer),
	} {
		if _, err := NewPlan(Destroy, definitions); err == nil {
			t.Errorf("a removal froze the %s recorded answer", name)
		}
	}
	for _, recorded := range []*Recorded{
		{Answer: RecordedProbe, WaitSeconds: 600},
		{Answer: RecordedSkip, Absent: []string{consumer.Key()}},
	} {
		plan, err := NewPlan(Destroy, stated(recorded, consumer, media))
		if recorded.Answer == RecordedProbe {
			plan, err = NewPlan(Destroy, stated(recorded, media))
		}
		if err != nil {
			t.Fatalf("a removal refused the recorded answer %+v: %v", recorded, diagnostics.Of(err))
		}
		block, _ := plan.Block("alpha")
		block.Inverse.Recorded.Answer = "changed"
		if again, _ := plan.Block("alpha"); again.Inverse.Recorded.Answer != recorded.Answer {
			t.Fatal("a block's recorded answer aliases the frozen plan")
		}
	}
	plan, _ := NewPlan(Destroy, stated(&Recorded{Answer: RecordedProbe, WaitSeconds: 600}, media))
	if encoded, _ := json.Marshal(plan); !strings.Contains(string(encoded), `"recorded":{"answer":"probe","waitSeconds":600}`) {
		t.Fatalf("a recorded answer encodes %s", encoded)
	}
}

// Only a removal freezes the custodied entries it withdraws without their
// producer, sorted, unique and of the entry grammar, and the digest covers
// them.
func TestOnlyARemovalFreezesWithdrawsAndTheDigestCoversThem(t *testing.T) {
	applied, err := NewPlan(Apply, []BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applied.WithWithdraws([]string{"earlier/kubeconfig"}); err == nil {
		t.Fatal("an apply froze a withdrawal")
	}
	removal, err := NewPlan(Destroy, []BlockDefinition{definition("alpha")})
	if err != nil {
		t.Fatal(err)
	}
	for name, entries := range map[string][]string{
		"unordered": {"zulu/kubeconfig", "alpha/kubeconfig"},
		"repeated":  {"alpha/kubeconfig", "alpha/kubeconfig"},
		"no output": {"alpha"},
		"unsafe":    {"alpha/../kubeconfig"},
	} {
		if _, err := removal.WithWithdraws(entries); err == nil {
			t.Errorf("a removal froze %s withdrawals", name)
		}
	}
	withdrawing, err := removal.WithWithdraws([]string{"earlier/kubeconfig"})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := removal.Digest()
	after, err := withdrawing.Digest()
	if err != nil || before == after {
		t.Fatalf("the digest %s does not cover the withdrawal (%v)", after, err)
	}
}

func bounded(capacity int) func(string) int {
	if capacity == 0 {
		return nil
	}
	return func(string) int { return capacity }
}
