//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/capability"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// contractDestructiveBindings are the bindings that destroy or take back a
// host's state: physical erase, disk discovery, host firewall, physical
// retirement and the Ceph host.
func contractDestructiveBindings() []string {
	return []string{physicalerase.EraseImplementation, diskdiscovery.DiscoveryImplementation, hostfirewall.FirewallImplementation,
		ceph.PhysicalRetirementImplementation, ceph.HostImplementation}
}

func contractNamesASpec(reason string) bool { return strings.Contains(reason, ".md, ") }

func contractDestructiveRows(t *testing.T) []contractRow {
	t.Helper()
	var found []contractRow
	for _, implementation := range contractDestructiveBindings() {
		index := slices.IndexFunc(contractRows(), func(row contractRow) bool { return row.implementation == implementation })
		if index < 0 {
			t.Fatalf("%s has no row in the capability contract suite", implementation)
		}
		found = append(found, contractRows()[index])
	}
	return found
}

// TestEveryDestructiveBindingRunsItsEffectProperties keeps the destructive
// bindings whole in the suite: each runs every effect property its operations
// reach, and an operation it answers without the runner names the spec
// section that says so.
func TestEveryDestructiveBindingRunsItsEffectProperties(t *testing.T) {
	t.Parallel()
	for _, row := range contractDestructiveRows(t) {
		for operation, why := range row.runnerFree {
			if !contractNamesASpec(why) {
				t.Errorf("%s answers %s without the runner and names no spec for it", row.implementation, operation)
			}
		}
		for _, operation := range []string{"apply", "observe", "destroy", "observe-removal"} {
			if contractRuns(row, operation) && !contractApplies(row, operation+"-request") {
				t.Errorf("%s drives the runner for %s but its %s-request property does not apply", row.implementation, operation, operation)
			}
		}
		if !contractRunsAny(row) && len(row.runnerFree) != 4 {
			t.Errorf("%s reaches no runner but does not itemize all four operations", row.implementation)
		}
	}
}

// contractConsumedDependencies names, per destructive or Ceph binding, the
// blocks of its apply's dependency chain whose evidence it reads: the id
// prefixes of the direct ones and of the distant ones. A binding reads no more
// than it needs, so the rest of the chain does not stop it. Every Ceph core
// block reads its cluster's image resolution, and an export or client of a
// subvolume that subvolume's creation; its other steps read the creation
// proof of their cluster, and a sign-on its management gateway's apply proof.
var contractConsumedDependencies = map[string]struct{ direct, distant []string }{
	diskdiscovery.DiscoveryImplementation: {direct: []string{"machine-"}},
	hostfirewall.FirewallImplementation:   {direct: []string{"os-install-"}},
	physicalerase.EraseImplementation:     {direct: []string{"machine-"}},
	ceph.PhysicalRetirementImplementation: {direct: []string{"machine-"}},
	ceph.HostImplementation:               {direct: []string{"ceph-image-", "machine-", "os-install-"}, distant: []string{"os-package-tree-"}},
	ceph.Implementation:                   {direct: []string{"ceph-subvolume-"}, distant: []string{"ceph-image-"}},
	ceph.ReplicationImplementation:        {direct: []string{"ceph-cluster-"}},
	ceph.SMBImplementation:                {direct: []string{"ceph-cluster-"}},
	ceph.SignOnImplementation:             {direct: []string{"ceph-cluster-", "ceph-service-ceph-lab-mgmt-gateway"}},
	ceph.ConsumerImplementation:           {direct: []string{"ceph-cluster-"}},
}

// contractCephRows are the rows of every Ceph binding whose apply completes
// its request from its dependencies' evidence.
func contractCephRows() []contractRow {
	var rows []contractRow
	for _, row := range contractRows() {
		switch row.implementation {
		case ceph.Implementation, ceph.ReplicationImplementation, ceph.SMBImplementation, ceph.SignOnImplementation, ceph.ConsumerImplementation:
			rows = append(rows, row)
		}
	}
	return rows
}

// TestADestructiveBindingRefusesWhenADependencysEvidenceIsMissing drops each
// direct and distant block whose evidence a destructive or Ceph binding reads,
// in turn, from the evidence the engine composes, and holds its apply to a
// refusal that proved nothing before any effect reaches the runner. A control
// with every block present is not refused. A prerequisite is composed by the
// engine, which no destructive example binds: the lifecycle package drops one.
func TestADestructiveBindingRefusesWhenADependencysEvidenceIsMissing(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	examples := map[string]contractExample{}
	for _, row := range append(contractDestructiveRows(t), contractCephRows()...) {
		consumed, listed := contractConsumedDependencies[row.implementation]
		if !listed || len(consumed.direct) == 0 {
			t.Fatalf("%s names no direct dependency whose evidence it reads", row.implementation)
		}
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, ok := resolver.Resolve(row.kind, row.implementation)
		if !ok {
			t.Fatalf("%s does not resolve", row.implementation)
		}
		attempt := func(block reconciliation.Block, seed contractSeed) (lifecycle.Result, int, error) {
			execution := contractExecutionOf(t, row, example, block, seed)
			runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: []byte(`{}`)}, nil)
			result, _, err := contractCall(capability, "apply", execution)
			return result, len(runner.sent()), err
		}
		distantSeen := false
		for _, block := range example.frozen(row.binding()) {
			if _, sent, err := attempt(block, newContractSeed(example)); sent == 0 && len(diagnostics.Of(err)) != 0 {
				t.Errorf("%s: %s refused with every dependency's evidence present: %v", row.implementation, block.ID, err)
			}
			direct, distant, chain := contractDependencyChain(example.plan, block)
			for _, dropped := range chain {
				prefixes := consumed.distant
				if slices.Contains(direct, dropped) {
					prefixes = consumed.direct
				}
				if !slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(dropped, prefix) }) {
					continue
				}
				distantSeen = distantSeen || slices.Contains(distant, dropped)
				result, sent, err := attempt(block, newContractSeed(example).without(dropped))
				switch {
				case len(diagnostics.Of(err)) == 0 || result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged:
					t.Errorf("%s: %s applied without the evidence of %s (outcome %q, %v)", row.implementation, block.ID, dropped, result.Outcome, err)
				case sent != 0:
					t.Errorf("%s: %s reached the runner without the evidence of %s", row.implementation, block.ID, dropped)
				}
			}
		}
		if (len(consumed.distant) != 0) != distantSeen {
			t.Errorf("%s/%s: its distant dependencies %v and the distant blocks its plan drops disagree", row.kind, row.implementation, consumed.distant)
		}
	}
}

// contractDependencyChain splits the blocks a block's apply relied on into the
// direct ones, the distant ones and the whole chain, prerequisites included.
func contractDependencyChain(plan reconciliation.Plan, block reconciliation.Block) (direct, distant, chain []string) {
	seen := map[string]bool{}
	var walk func(reconciliation.Block, bool)
	walk = func(current reconciliation.Block, isDirect bool) {
		for _, id := range append(slices.Clone(current.Dependencies), current.Prerequisites...) {
			if seen[id] {
				continue
			}
			seen[id] = true
			chain = append(chain, id)
			if isDirect {
				direct = append(direct, id)
			} else {
				distant = append(distant, id)
			}
			if next, found := plan.Block(id); found {
				walk(next, false)
			}
		}
	}
	walk(block, true)
	slices.Sort(chain)
	return direct, distant, chain
}

// contractReplayBreaker plants a defect in a binding: its apply and its
// destroy answer only their first call from the frozen request and send
// another on every replay.
type contractReplayBreaker struct {
	lifecycle.Capability
	calls, applies int
}

func (b *contractReplayBreaker) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	b.applies++
	if b.applies > 1 {
		execution.Block.RequestDigest = strings.Repeat("0", 64)
	}
	return b.Capability.Apply(ctx, execution)
}

func (b *contractReplayBreaker) SecretReferences(block reconciliation.Block) ([]string, error) {
	return b.Capability.(interface {
		SecretReferences(reconciliation.Block) ([]string, error)
	}).SecretReferences(block)
}

func (b *contractReplayBreaker) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	b.calls++
	if b.calls > 1 {
		execution.Block.RequestDigest = strings.Repeat("0", 64)
	}
	return b.Capability.Destroy(ctx, execution)
}

// TestTheReplayPropertyCatchesAPlantedErasureDefect holds the physical erase
// row's replay property to a capability whose destroy changes on a replay: the
// property names the replay, and the unplanted capability passes it.
func TestTheReplayPropertyCatchesAPlantedErasureDefect(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	index := slices.IndexFunc(contractRows(), func(row contractRow) bool { return row.implementation == physicalerase.EraseImplementation })
	row := contractRows()[index]
	example := contractExampleOf(t, resolver, runner, row.example)
	capability, _ := resolver.Resolve(row.kind, row.implementation)
	block := example.frozen(row.binding())[0]
	execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
	clean := &contractFindings{failures: map[string][]string{}}
	contractReplay(row, block, capability, execution, runner, clean)
	if len(clean.failures) != 0 {
		t.Fatalf("the unplanted erase binding already deviates: %v", clean.failures)
	}
	found := &contractFindings{failures: map[string][]string{}}
	contractReplay(row, block, &contractReplayBreaker{Capability: capability}, execution, runner, found)
	if _, caught := found.failures[physicalerase.EraseImplementation+"/destroy-replay-identical"]; !caught {
		t.Fatalf("the replay property missed a destroy that changes on a replay; it found %v", found.failures)
	}
}

// TestTheReplayPropertyCatchesAPlantedCephDefect holds a Ceph core row's
// replay property, whose request the binding completes from its
// dependencies' evidence, to a capability whose apply changes on a replay
// (its removal retires with its hosts and sends nothing): the property names
// the replay, and the unplanted capability passes it.
func TestTheReplayPropertyCatchesAPlantedCephDefect(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	index := slices.IndexFunc(contractRows(), func(row contractRow) bool {
		return row.implementation == ceph.Implementation && row.kind == string(api.CephPool)
	})
	row := contractRows()[index]
	example := contractExampleOf(t, resolver, runner, row.example)
	capability, _ := resolver.Resolve(row.kind, row.implementation)
	block := example.frozen(row.binding())[0]
	execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
	clean := &contractFindings{failures: map[string][]string{}}
	contractReplay(row, block, capability, execution, runner, clean)
	if len(clean.failures) != 0 {
		t.Fatalf("the unplanted Ceph pool binding already deviates: %v", clean.failures)
	}
	found := &contractFindings{failures: map[string][]string{}}
	contractReplay(row, block, &contractReplayBreaker{Capability: capability}, execution, runner, found)
	if _, caught := found.failures[ceph.Implementation+"/apply-replay-identical"]; !caught {
		t.Fatalf("the replay property missed a Ceph apply that changes on a replay; it found %v", found.failures)
	}
}

// TestKnownDeviationsAreHeldExactly keeps the deviation list exact: a failure
// no entry itemizes, an entry whose property now holds, an entry for a property
// its binding does not run, and an entry naming no backlog item are each a
// complaint, and an itemized, still failing, applicable one is none.
func TestKnownDeviationsAreHeldExactly(t *testing.T) {
	t.Parallel()
	firewall := hostfirewall.FirewallImplementation
	erase := physicalerase.EraseImplementation
	applicable := firewall + "/observe-unknown-explained"
	for _, row := range []struct {
		name     string
		failures map[string][]string
		known    map[string]string
		want     string
	}{
		{"an itemized deviation that still fails", map[string][]string{applicable: {"x"}}, map[string]string{applicable: "B589"}, ""},
		{"a failure nothing itemizes", map[string][]string{applicable: {"x"}}, map[string]string{}, applicable + ": x"},
		{"a stale entry", map[string][]string{}, map[string]string{applicable: "B589"}, applicable + " now holds"},
		{"a property its binding does not run", map[string][]string{erase + "/apply-request": {"x"}}, map[string]string{erase + "/apply-request": "B589"}, "does not apply to its binding"},
		{"a property the suite does not have", map[string][]string{firewall + "/nonsense": {"x"}}, map[string]string{firewall + "/nonsense": "B589"}, "names no binding or property"},
		{"a reason that is no item", map[string][]string{applicable: {"x"}}, map[string]string{applicable: "later"}, "not a backlog item"},
		{"a defect whose item integration allocates", map[string][]string{applicable: {"x"}}, map[string]string{applicable: "new:firewall-unknown"}, ""},
		{"a new defect named by one word", map[string][]string{applicable: {"x"}}, map[string]string{applicable: "new:later"}, "not a backlog item"},
		{"a stale Ceph entry", map[string][]string{}, map[string]string{ceph.Implementation + "/observe-unknown-explained": "B589"}, ceph.Implementation + "/observe-unknown-explained now holds"},
	} {
		t.Run(row.name, func(t *testing.T) {
			complaints := strings.Join(contractComplaints(row.failures, row.known), "\n")
			switch {
			case row.want == "" && complaints != "":
				t.Fatalf("complained: %s", complaints)
			case row.want != "" && !strings.Contains(complaints, row.want):
				t.Fatalf("complaints %q lack %q", complaints, row.want)
			}
		})
	}
}

// TestEveryProductionMachineBindingReadsPowerExactlyInTheManagedFamily holds
// the build's own bindings to the rule the composition guard enforces: a
// capability that reads machine power is bound in the managed machine family,
// and a binding in it reads power.
func TestEveryProductionMachineBindingReadsPowerExactlyInTheManagedFamily(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	managed := 0
	for _, binding := range resolver.Bindings() {
		capability, resolved := resolver.Resolve(binding.Kind, binding.Implementation)
		if !resolved {
			t.Fatalf("%s/%s does not resolve", binding.Kind, binding.Implementation)
		}
		_, reads := capability.(lifecycle.MachineStartPower)
		inFamily := binding.Family == reconciliation.ManagedMachineFamily
		if reads != inFamily {
			t.Errorf("%s/%s reads machine power %t but is bound in the managed family %t", binding.Kind, binding.Implementation, reads, inFamily)
		}
		if inFamily {
			managed++
		}
	}
	if managed == 0 {
		t.Fatal("the build binds no managed machine")
	}
}

// contractPlanted is one binding's row, example, capability, first frozen
// block and the execution its dependencies' evidence gives it, for a test that
// holds the suite to a defect planted in that binding.
func contractPlanted(t *testing.T, implementation, example string) (contractRow, lifecycle.Capability, reconciliation.Block, lifecycle.Execution, *contractRunner) {
	t.Helper()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	index := slices.IndexFunc(append(contractRows(), contractRowVariants()...), func(row contractRow) bool {
		return row.implementation == implementation && (example == "" || row.example == example)
	})
	row := append(contractRows(), contractRowVariants()...)[index]
	planned := contractExampleOf(t, resolver, runner, row.example)
	capability, _ := resolver.Resolve(row.kind, row.implementation)
	block := planned.frozen(row.binding())[0]
	return row, capability, block, contractExecutionOf(t, row, planned, block, newContractSeed(planned)), runner
}

type contractAlwaysChanged struct{ lifecycle.Capability }

func (c contractAlwaysChanged) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, err := c.Capability.Apply(ctx, execution)
	if err == nil {
		result.Outcome = reconciliation.OutcomeChanged
	}
	return result, err
}

// TestTheEvidenceControlsCatchAnApplyThatAlwaysReportsChanged holds the host
// firewall row's controls to an apply that reports changed over evidence it
// recorded unchanged.
func TestTheEvidenceControlsCatchAnApplyThatAlwaysReportsChanged(t *testing.T) {
	t.Parallel()
	row, capability, block, execution, runner := contractPlanted(t, hostfirewall.FirewallImplementation, "")
	if clean := contractEvidenceControls(t, row, block, capability, execution, runner); len(clean) != 0 {
		t.Fatalf("the unplanted firewall binding already fails its controls: %v", clean)
	}
	found := contractEvidenceControls(t, row, block, contractAlwaysChanged{capability}, execution, runner)
	if len(found) == 0 || !strings.Contains(found[0], `want "unchanged"`) {
		t.Fatalf("the controls missed an apply that reports changed over unchanged evidence: %v", found)
	}
}

type contractOtherOwner struct{ lifecycle.Capability }

func (c contractOtherOwner) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	execution.ApplyOperation = "op-ffffffffffffffffffffffffffffffff"
	return c.Capability.Apply(ctx, execution)
}

// TestTheRequestPropertyHoldsACompletedRequestToItsEvidence holds the Ceph
// host row to an apply that completes its request with another operation's
// owner than the one its evidence names.
func TestTheRequestPropertyHoldsACompletedRequestToItsEvidence(t *testing.T) {
	t.Parallel()
	row, capability, block, execution, runner := contractPlanted(t, ceph.HostImplementation, "libvirt-3-nodes-ceph")
	clean := &contractFindings{failures: map[string][]string{}}
	contractRequests(t, row, block, capability, execution, runner, clean)
	if len(clean.failures) != 0 {
		t.Fatalf("the unplanted Ceph host binding already deviates: %v", clean.failures)
	}
	found := &contractFindings{failures: map[string][]string{}}
	contractRequests(t, row, block, contractOtherOwner{capability}, execution, runner, found)
	if got := found.failures[ceph.HostImplementation+"/apply-request"]; len(got) == 0 || !strings.Contains(strings.Join(got, ";"), "owner") {
		t.Fatalf("the request property missed a request completed with another owner; it found %v", found.failures)
	}
}

type contractUnboundedDeadline struct {
	lifecycle.Capability
	runner *contractRunner
}

func (c contractUnboundedDeadline) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	var request map[string]any
	if err := json.Unmarshal(execution.Block.Request, &request); err != nil {
		return lifecycle.Result{}, err
	}
	request["cluster"].(map[string]any)["fsid"] = ceph.FSIDFor(execution.ApplyOperation, "contract")
	canonical, err := json.Marshal(request)
	if err != nil {
		return lifecycle.Result{}, err
	}
	_, err = c.runner.Run(ctx, lifecycle.RunRequest{Implementation: execution.Block.Implementation, Operation: "apply", Digest: execution.Block.RequestDigest,
		Canonical: canonical, Deadline: lifecycle.MaxDeadline + 1})
	return lifecycle.Result{}, err
}

// TestTheRequestPropertyBoundsTheDeadlineOfACompletedRequest holds the Ceph
// host row to an apply that sends a request completed from evidence under an
// unbounded deadline: the deadline is held whatever bytes the request carries.
func TestTheRequestPropertyBoundsTheDeadlineOfACompletedRequest(t *testing.T) {
	t.Parallel()
	row, capability, block, execution, runner := contractPlanted(t, ceph.HostImplementation, "libvirt-3-nodes-ceph")
	if bytes.Equal(block.Request, nil) {
		t.Fatal("the block froze no request")
	}
	found := &contractFindings{failures: map[string][]string{}}
	contractRequests(t, row, block, contractUnboundedDeadline{capability, runner}, execution, runner, found)
	if got := found.failures[ceph.HostImplementation+"/apply-request"]; !strings.Contains(strings.Join(got, ";"), "deadline") {
		t.Fatalf("the request property missed an unbounded deadline on a completed request; it found %v", found.failures)
	}
}

type contractUnerasedRelease struct{ lifecycle.Capability }

func (c contractUnerasedRelease) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	if !slices.ContainsFunc(execution.RemovalProved, func(pair lifecycle.RemovalEvidence) bool {
		return pair.Applied.Implementation == physicalerase.EraseImplementation
	}) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged}, nil
	}
	return c.Capability.Destroy(ctx, execution)
}

// TestTheRunnerFreePropertyRefusesAPhysicalRetirementWithoutItsEraseReceipt
// holds the physical retirement row to a destroy that releases claims when the
// completed apply is proved but the removal carries no erase receipt.
func TestTheRunnerFreePropertyRefusesAPhysicalRetirementWithoutItsEraseReceipt(t *testing.T) {
	t.Parallel()
	row, capability, block, execution, runner := contractPlanted(t, ceph.PhysicalRetirementImplementation, "")
	if len(execution.RemovalProved) == 0 || len(execution.ApplyProved) == 0 {
		t.Fatalf("the retirement row hands its removal %d removal and %d apply proofs", len(execution.RemovalProved), len(execution.ApplyProved))
	}
	clean := &contractFindings{failures: map[string][]string{}}
	contractRunnerFree(row, block, capability, execution, runner, clean)
	if len(clean.failures) != 0 {
		t.Fatalf("the unplanted retirement binding already deviates: %v", clean.failures)
	}
	found := &contractFindings{failures: map[string][]string{}}
	contractRunnerFree(row, block, contractUnerasedRelease{capability}, execution, runner, found)
	if got := found.failures[ceph.PhysicalRetirementImplementation+"/runner-free-refuses-without-evidence"]; len(got) == 0 {
		t.Fatalf("the runner-free property missed a release without an erase receipt; it found %v", found.failures)
	}
}

type contractRunnerReacher struct {
	lifecycle.Capability
	runner *contractRunner
}

func (c contractRunnerReacher) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	_, err := c.runner.Run(ctx, lifecycle.RunRequest{Implementation: execution.Block.Implementation, Operation: "destroy"})
	return lifecycle.Result{}, err
}

// TestTheRunnerFreePropertyRecordsAnOperationThatReachesTheRunner holds the
// physical retirement row to a destroy its row says needs no runner and that
// reaches it.
func TestTheRunnerFreePropertyRecordsAnOperationThatReachesTheRunner(t *testing.T) {
	t.Parallel()
	row, capability, block, execution, runner := contractPlanted(t, ceph.PhysicalRetirementImplementation, "")
	found := &contractFindings{failures: map[string][]string{}}
	contractRunnerFree(row, block, contractRunnerReacher{capability, runner}, execution, runner, found)
	if _, caught := found.failures[ceph.PhysicalRetirementImplementation+"/runner-free-never-reaches-the-runner"]; !caught {
		t.Fatalf("the runner-free property missed a destroy that reached the runner; it found %v", found.failures)
	}
}

// TestAPhysicalCephRetirementRefusesWithoutItsPolicy holds every Ceph core
// block of a physical cluster retired with its hosts to the runner-free
// properties, and to refusing its removal and its observation when only the
// physical retirement policy's evidence is missing (specs/ceph.md, Physical
// host retirement). The virtual retirement's known deviation (B2234) shares
// the suite's key, so the suite alone would not see a physical retirement
// recorded without it.
func TestAPhysicalCephRetirementRefusesWithoutItsPolicy(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	planned := contractExampleOf(t, resolver, runner, "physical-3-nodes-ceph")
	var policies []string
	for _, block := range planned.plan.Blocks {
		if block.Implementation == ceph.PhysicalRetirementImplementation {
			policies = append(policies, block.ID)
		}
	}
	if len(policies) == 0 {
		t.Fatal("physical-3-nodes-ceph plans no physical retirement policy")
	}
	held := 0
	for _, row := range contractRowVariants() {
		if row.implementation != ceph.Implementation || row.example != "physical-3-nodes-ceph" {
			continue
		}
		capability, _ := resolver.Resolve(row.kind, row.implementation)
		for _, block := range planned.frozen(row.binding()) {
			execution := contractExecutionOf(t, row, planned, block, newContractSeed(planned))
			found := &contractFindings{failures: map[string][]string{}}
			contractRunnerFree(row, block, capability, execution, runner, found)
			for key, messages := range found.failures {
				t.Errorf("%s: %s", key, strings.Join(messages, "; "))
			}
			unauthorized := contractExecutionOf(t, row, planned, block, newContractSeed(planned).without(policies...))
			for _, operation := range []string{"destroy", "observe-removal"} {
				result, observation, err := contractCall(capability, operation, unauthorized)
				proved := result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged || observation.Effect != "" && observation.Effect != reconciliation.EffectUnknown
				if len(diagnostics.Of(err)) == 0 || proved {
					t.Errorf("%s: %s without the physical retirement policy proved %t (%v)", block.ID, operation, proved, err)
				}
			}
			held++
		}
	}
	if held == 0 {
		t.Fatal("no physical Ceph core block is retired with its hosts")
	}
}

type contractDeclaresNone struct{ lifecycle.Capability }

func (c contractDeclaresNone) Contract() capability.Contract {
	contract := c.Capability.Contract()
	contract.RecordsNoUnknownEvidence = "a planted declaration (specs/state-reconciliation.md#resolving-an-unknown-outcome)"
	return contract
}

type contractConstantReason struct{ lifecycle.Capability }

func (contractConstantReason) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{Cause: lifecycle.UnknownForeign, Subject: "the target", Reason: "the target is foreign", Remedy: "remove it"}, true
}

// TestTheUnresolvedPropertyCatchesPlantedPlaceholders holds the host firewall
// and disk discovery rows to a capability that declares it records no evidence
// that can stay unknown and to one that gives one reason for every evidence:
// the property names both, and the unplanted capabilities pass it.
func TestTheUnresolvedPropertyCatchesPlantedPlaceholders(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	for _, implementation := range []string{hostfirewall.FirewallImplementation, diskdiscovery.DiscoveryImplementation} {
		index := slices.IndexFunc(contractRows(), func(row contractRow) bool { return row.implementation == implementation })
		row := contractRows()[index]
		example := contractExampleOf(t, resolver, runner, row.example)
		capability, _ := resolver.Resolve(row.kind, row.implementation)
		block := example.frozen(row.binding())[0]
		for name, planted := range map[string]lifecycle.Capability{"none": capability, "declares none": contractDeclaresNone{capability}, "one reason": contractConstantReason{capability}} {
			found := &contractFindings{failures: map[string][]string{}}
			contractUnresolved(t, row, example, block, planted, runner, found)
			failures := strings.Join(found.failures[implementation+"/observe-unknown-explained"], "\n")
			switch {
			case name == "none" && failures != "":
				t.Errorf("the unplanted %s already deviates: %s", implementation, failures)
			case name == "declares none" && !strings.Contains(failures, "yet its drift reads as unknown"):
				t.Errorf("%s with a planted declaration passed: %q", implementation, failures)
			case name == "one reason" && !strings.Contains(failures, "share the reason"):
				t.Errorf("%s with one planted reason passed: %q", implementation, failures)
			}
		}
	}
}
