package lifecycle

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// waivingDisks offers retain on the provider's and the artifact's parts of
// the artifact step, parts that guard no one, as the physical Ceph retirement
// offers it for each host with a selected disk no declared erase covers; the
// relaxed removal names each disk that keeps its Ceph data.
type waivingDisks struct{ *testCapability }

func (c *waivingDisks) Loci(block reconciliation.Block) []Locus {
	if block.ID != "artifact" {
		return nil
	}
	return []Locus{{Machine: "provider", Methods: []string{EraseRetain}}, {Machine: "artifact", Methods: []string{EraseRetain}}}
}

func (c *waivingDisks) Relax(ctx context.Context, block reconciliation.Block, _, machine string) (Removal, error) {
	removal, err := c.testCapability.Removal(ctx, block)
	removal.Impacts = append(removal.Impacts, KeepsCephDataImpact+" "+machine+" /dev/disk/by-id/wwn-0x5000000000000001")
	return removal, err
}

func diskWaiverHarness(t *testing.T) *harness {
	t.Helper()
	h := scheduled(t, 1, definition("provider"), definition("artifact"))
	waiving := &waivingDisks{testCapability: h.capability}
	h.reconfigure(func(c *TestConfig) { c.Capabilities = testResolver{capability: waiving} })
	if _, err := apply(h); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	return h
}

func waiving(machines ...string) map[string]string {
	relaxations := map[string]string{}
	for _, machine := range machines {
		relaxations[machine] = EraseRetain
	}
	return relaxations
}

// OD37: a waiver that leaves Ceph data on disks is attended. The terminal
// question lists every such disk before the digest; an unattended run
// refuses before registration; several Machines waive one step together.
func TestTheCephDiskWaiverAsksAtTheTerminalAndListsEachDisk(t *testing.T) {
	t.Parallel()
	h := diskWaiverHarness(t)
	one, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: waiving("provider")}})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	_, err = h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, SkipConfirmation: true, Unattended: true, Authorizations: one.Authorizations, Command: Command{Relaxations: waiving("provider")}})
	if firstCode(err) != authorizeRelaxationUnattended.Code || !strings.Contains(diagnostics.Of(err)[0].Message, "keep the Ceph data on the disks of Machine/provider") || len(h.capability.destroys) != 0 {
		t.Fatalf("an unattended waiver = %v, effects %v", diagnostics.Of(err), h.capability.destroys)
	}
	both, err := h.service.Plan(t.Context(), PlanRequest{ContextName: testContextName, Verb: reconciliation.Destroy, Command: Command{Relaxations: waiving("artifact", "provider")}})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if _, err := h.service.Destroy(t.Context(), DestroyRequest{ContextName: testContextName, Authorizations: both.Authorizations, Command: Command{Relaxations: waiving("artifact", "provider")}}); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	asked := h.confirmer.questions[len(h.confirmer.questions)-1]
	want := []string{"Machine/artifact /dev/disk/by-id/wwn-0x5000000000000001", "Machine/provider /dev/disk/by-id/wwn-0x5000000000000001"}
	if asked.Plan == nil || !asked.Plan.Attended || !slices.Equal(asked.Plan.Retained, want) {
		t.Fatalf("the question binds %+v, want it attended and listing %v", asked.Plan, want)
	}
	artifact, _ := currentPlan(t, h).Block("artifact")
	if artifact.Inverse == nil || !slices.Equal(artifact.Inverse.Relaxed, []reconciliation.RelaxedLocus{{Machine: "artifact", Method: EraseRetain}, {Machine: "provider", Method: EraseRetain}}) {
		t.Fatalf("the step froze %+v", artifact.Inverse)
	}
}

// OD36 and OD21: the waiver never combines with abandon= or powered-off= on
// one Machine; each pair is a usage error before any plan.
func TestTheCephDiskWaiverNeverCombinesWithAbandonOrPoweredOff(t *testing.T) {
	t.Parallel()
	for _, tokens := range [][]string{{"erase=m:retain", "abandon=m"}, {"abandon=m", "erase=m:retain"}, {"erase=m:retain", "powered-off=m"}, {"powered-off=m", "erase=m:retain"}} {
		if relaxations, err := ParseRelaxations(tokens); err == nil {
			t.Fatalf("%v parsed as %v", tokens, relaxations)
		}
	}
	if relaxations, err := ParseRelaxations([]string{"erase=m:retain", "abandon=n", "powered-off=o"}); err != nil || relaxations["m"] != EraseRetain {
		t.Fatalf("a waiver beside other Machines' relaxations = %v, %v", relaxations, err)
	}
}
