package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type consumingTestCapability struct {
	*retiringTestCapability
	inputs   map[string][]ProducedInput
	unread   map[string]bool
	outputs  map[string][]string
	homes    map[string]reconciliation.ObjectRef
	nodes    map[string][]string
	admitted bool
}

func (c *consumingTestCapability) ProducedInputs(block reconciliation.Block) ([]ProducedInput, error) {
	if c.unread[block.ID] {
		return nil, errors.New("unreadable produced inputs")
	}
	return c.inputs[block.ID], nil
}

func (c *consumingTestCapability) ProducedOutputs(block reconciliation.Block) ([]string, error) {
	return c.outputs[block.ID], nil
}

func (c *consumingTestCapability) HostObject(block reconciliation.Block) (reconciliation.ObjectRef, error) {
	return c.homes[block.ID], nil
}

func (c *consumingTestCapability) nodeMachines(block reconciliation.Block) ([]string, error) {
	return c.nodes[block.ID], nil
}

// Quiescent admits every block when admitted is set, so a refusal the test then
// sees is the engine's own, whatever the capability answers.
func (c *consumingTestCapability) Quiescent(ctx context.Context, probe Probe) (Quiescence, error) {
	if c.admitted {
		c.probed = append(c.probed, probe)
		return Quiescence{State: Quiescent}, nil
	}
	return c.retiringTestCapability.Quiescent(ctx, probe)
}

type deletingMachine struct {
	machineBinding
	deletes map[string]bool
}

func (m deletingMachine) DeletesMachine(block reconciliation.Block) bool { return m.deletes[block.ID] }

func consumerDefinitions() []reconciliation.BlockDefinition {
	return []reconciliation.BlockDefinition{
		stagedDefinition("host", reconciliation.StageSubstrates),
		onMachine(stagedDefinition("machine", reconciliation.StageMachines, "host"), "rhel-01"),
		onMachine(stagedDefinition("installation", reconciliation.StageClusters, "machine"), "rhel-01"),
		stagedDefinition("core", reconciliation.StageClusters, "installation"),
		stagedDefinition("storage", reconciliation.StageClusters, "core"),
		onMachine(stagedDefinition("node", reconciliation.StageMachines, "host"), "ocp-01"),
		stagedDefinition("cluster", reconciliation.StageClusters, "node"),
		stagedDefinition("consumer", reconciliation.StageClusters, "cluster", "storage"),
	}
}

func consumerHarness(t *testing.T) (*harness, *consumingTestCapability, deletingMachine) {
	t.Helper()
	h := newPlannedHarness(t, consumerDefinitions())
	c := &consumingTestCapability{
		retiringTestCapability: &retiringTestCapability{
			onlineTestCapability: &onlineTestCapability{testCapability: h.capability, online: map[string]bool{"storage": true}},
			hosts:                map[string][]string{"core": {"rhel-01"}, "storage": {"rhel-01"}},
			removes:              map[string]bool{"machine": true, "node": true},
		},
	}
	machines := deletingMachine{machineBinding{c.retiringTestCapability}, map[string]bool{"machine": true, "node": true}}
	h.reconfigure(func(cfg *TestConfig) {
		cfg.Capabilities = boundResolver{
			{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: c,
			{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        machines,
		}
	})
	return h, c, machines
}

func consumed(c *consumingTestCapability) {
	c.inputs = map[string][]ProducedInput{"consumer": {{Kind: "ArtifactServer", Object: "storage", Output: "details"}}}
	c.outputs = map[string][]string{"storage": {"details"}}
	c.homes = map[string]reconciliation.ObjectRef{"consumer": {Kind: "ArtifactServer", Object: "cluster"}}
	c.nodes = map[string][]string{"cluster": {"ocp-01"}}
}

// arrangedPreview shows the fresh apply's plan with the consumption arranged,
// then applies with none, since the test capability publishes no output. A
// plan whose consumer inputs cannot be read refuses, so it warns of nothing.
func arrangedPreview(t *testing.T, h *harness, c *consumingTestCapability, arrange func(*consumingTestCapability, deletingMachine), machines deletingMachine) ([]diagnostics.Diagnostic, error) {
	t.Helper()
	consumed(c)
	arrange(c, machines)
	preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Apply, ContextName: testContextName})
	if err == nil && preview.Verb != string(reconciliation.Apply) {
		t.Fatalf("apply preview = %+v", preview)
	}
	c.inputs, c.unread = nil, nil
	completeApply(t, h)
	consumed(c)
	arrange(c, machines)
	if err != nil {
		return nil, err
	}
	return preview.Warnings, nil
}

// The specs/ceph-resources.md export refusal row "Removing an export while
// a consuming container cluster survives the removal": virtual storage hosts
// and a consumer that outlives the destroy refuse before registration, though
// the capability admits every block, and the apply plan warns of exactly that
// consumer.
func TestRetirementRefusesBeforeRegistrationWhileAConsumerSurvives(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		arrange  func(*consumingTestCapability, deletingMachine)
		consumer string
	}{
		"a consumer node the removal keeps": {func(c *consumingTestCapability, m deletingMachine) {
			c.removes["node"], m.deletes["node"] = false, false
		}, "ArtifactServer/cluster"},
		"a consumer node the removal erases without deleting": {func(_ *consumingTestCapability, m deletingMachine) { m.deletes["node"] = false }, "ArtifactServer/cluster"},
		"a consumer home without nodes":                       {func(c *consumingTestCapability, _ deletingMachine) { delete(c.nodes, "cluster") }, "ArtifactServer/cluster"},
		"a consumer naming no home":                           {func(c *consumingTestCapability, _ deletingMachine) { delete(c.homes, "consumer") }, "ArtifactServer/consumer"},
		"a consumer whose inputs cannot be read":              {func(c *consumingTestCapability, _ deletingMachine) { c.unread = map[string]bool{"consumer": true} }, "ArtifactServer/consumer"},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability, machines := consumerHarness(t)
			warnings, err := arrangedPreview(t, h, capability, tc.arrange, machines)
			pair := tc.consumer + " consumes ArtifactServer/storage"
			if unread := capability.unread["consumer"]; unread != (err != nil) || !unread && !slices.ContainsFunc(warnings, func(d diagnostics.Diagnostic) bool {
				return d.Severity == "warning" && d.Code == "plan.consumer-outlives-destroy" && strings.Contains(d.Message, pair+" and outlives")
			}) {
				t.Fatalf("apply plan warnings = %+v (%v), want %s", warnings, err, pair)
			}
			before, _ := durableOperation(t, h)
			capability.admitted = true
			_, err = destroy(h)
			after, _ := durableOperation(t, h)
			if firstCode(err) != "destroy.consumer-survives" || len(h.capability.destroys) != 0 || after.ID != before.ID {
				t.Fatalf("surviving consumer admitted retirement: %v (%v)", h.capability.destroys, err)
			}
			reported := diagnostics.Of(err)[0]
			_, retired, _ := strings.Cut(reported.Message, " takes back ")
			for _, id := range []string{"storage", "core"} {
				if !strings.Contains(retired, "ArtifactServer/"+id) {
					t.Fatalf("refusal = %+v, want %s named", reported, id)
				}
			}
			if !strings.Contains(reported.Message, pair+" and survives this destroy, which takes back ") || reported.Remediation != survivingConsumerRemedy {
				t.Fatalf("refusal = %+v, want %s", reported, pair)
			}
			if len(capability.probed) != 0 {
				t.Fatalf("a surviving consumer still probed %d blocks", len(capability.probed))
			}
		})
	}
}

func TestRetirementProceedsWhenTheConsumerLeavesWithItsNodes(t *testing.T) {
	t.Parallel()
	h, capability, machines := consumerHarness(t)
	if warnings, err := arrangedPreview(t, h, capability, func(*consumingTestCapability, deletingMachine) {}, machines); err != nil || len(warnings) != 0 {
		t.Fatalf("a leaving consumer warned: %+v (%v)", warnings, err)
	}
	result, err := destroy(h)
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("virtual consumer removal = %+v (%v)", result, err)
	}
	if flagged := retiredProbes(capability.retiringTestCapability); !flagged["storage"] || !flagged["core"] {
		t.Fatalf("retirement flag = %v, want storage and core retired", flagged)
	}
	if !slices.Contains(h.capability.destroys, "node") || !slices.Contains(h.capability.destroys, "storage") {
		t.Fatalf("removal = %v", h.capability.destroys)
	}
}

// A leaving consumer whose node Machine waits behind an online effect keeps
// its provider online: the hosts' stop proof cannot stand in for a consumer
// still running when the provider is removed.
func TestALeavingConsumerWhoseNodesWaitUnretiresItsProvider(t *testing.T) {
	t.Parallel()
	h, capability, _ := consumerHarness(t)
	completeApply(t, h)
	consumed(capability)
	capability.online["cluster"], capability.runsOn = true, map[string][]string{"cluster": {"ocp-01"}}
	_, err := destroy(h)
	if firstCode(err) != "destroy.in-use" || len(h.capability.destroys) != 0 {
		t.Fatalf("deferred consumer nodes admitted retirement: %v (%v)", h.capability.destroys, err)
	}
	if reported := diagnostics.Of(err)[0]; !strings.Contains(reported.Message, "ArtifactServer/storage (its hosts outlive this removal)") || strings.Contains(reported.Message, "survives this destroy") {
		t.Fatalf("refusal = %+v, want the unretired storage named", reported)
	}
	if flagged := retiredProbes(capability.retiringTestCapability); flagged["storage"] || flagged["core"] {
		t.Fatalf("retirement flag = %v, want storage and core online", flagged)
	}
}

// A consumer whose block started but never completed is still taken back by
// the removal, so it still makes the removal refuse while it survives.
func TestAConsumerThatNeverCompletedStillRefusesRetirement(t *testing.T) {
	t.Parallel()
	h, capability, machines := consumerHarness(t)
	h.capability.outcomeFor = map[string]Result{"consumer": {Outcome: reconciliation.OutcomeFailed}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("the failing consumer completed its apply")
	}
	consumed(capability)
	machines.deletes["node"] = false
	capability.admitted = true
	_, err := destroy(h)
	if firstCode(err) != "destroy.consumer-survives" || !strings.Contains(diagnostics.Of(err)[0].Message, "ArtifactServer/cluster consumes ArtifactServer/storage and survives this destroy") || len(h.capability.destroys) != 0 {
		t.Fatalf("a failed surviving consumer admitted retirement: %v (%v)", h.capability.destroys, diagnostics.Of(err))
	}
}

type releasingMachine struct {
	deletingMachine
	releases map[string]bool
	on       map[string]bool
	mutex    *sync.Mutex
	read     *[]Probe
}

// unreadingMachine releases what releasingMachine does and reads no power, as a
// Machine bound outside the managed family must.
type unreadingMachine struct {
	deletingMachine
	releases map[string]bool
}

func (m unreadingMachine) ReleasesMachine(block reconciliation.Block) bool {
	return m.releases[block.ID]
}

func (m releasingMachine) ReleasesMachine(block reconciliation.Block) bool {
	return m.releases[block.ID]
}
func (releasingMachine) StartPowerSecrets(reconciliation.Block) ([]string, error) {
	return nil, nil
}

func (m releasingMachine) StartPower(_ context.Context, probe Probe) (Quiescence, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	*m.read = append(*m.read, probe)
	if m.on[probe.Block.ID] {
		return Quiescence{State: Live, Reason: "powered on"}, nil
	}
	return Quiescence{State: Quiescent}, nil
}

// releasedConsumerHarness puts the consumer's node on a bare-metal Machine the
// destroy releases, not deletes; managed binds it in the managed-machine family
// whose every member a fresh destroy proves powered off before registration.
func releasedConsumerHarness(t *testing.T, managed bool) (*harness, *consumingTestCapability, releasingMachine) {
	t.Helper()
	h, c, deleting := consumerHarness(t)
	deleting.deletes["node"] = false
	machines := releasingMachine{deletingMachine: deleting, releases: map[string]bool{"node": true}, on: map[string]bool{}, mutex: &sync.Mutex{}, read: &[]Probe{}}
	binding := CapabilityBinding{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}
	if managed {
		binding.Family = reconciliation.ManagedMachineFamily
	}
	var machine Capability = machines
	if !managed {
		machine = unreadingMachine{deletingMachine: deleting, releases: machines.releases}
	}
	h.reconfigure(func(cfg *TestConfig) {
		cfg.Capabilities = keptResolver{{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: c, binding: machine}
	})
	return h, c, machines
}

// D293: a fresh destroy proves every managed Machine powered off before
// registration, so a consumer whose nodes it releases on bare metal leaves
// with them like one on virtual nodes it deletes, alone or mixed with them.
func TestAConsumerLeavesWithTheBareMetalNodesTheDestroyProvesOffAndReleases(t *testing.T) {
	t.Parallel()
	for name, mixed := range map[string]bool{"released nodes": false, "released and deleted nodes": true} {
		t.Run(name, func(t *testing.T) {
			h, capability, machines := releasedConsumerHarness(t, true)
			arrange := func(c *consumingTestCapability, _ deletingMachine) {
				if mixed {
					c.nodes["cluster"] = []string{"ocp-01", "rhel-01"}
				}
			}
			if warnings, err := arrangedPreview(t, h, capability, arrange, machines.deletingMachine); err != nil || len(warnings) != 0 {
				t.Fatalf("a consumer leaving on released bare-metal nodes warned: %+v (%v)", warnings, err)
			}
			*machines.read = nil
			result, err := destroy(h)
			if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("bare-metal consumer removal = %+v (%v)", result, err)
			}
			if !slices.ContainsFunc(*machines.read, func(probe Probe) bool { return probe.Admission && probe.Block.ID == "node" }) {
				t.Fatalf("the released node was not proved off at admission: %+v", *machines.read)
			}
			if flagged := retiredProbes(capability.retiringTestCapability); !flagged["storage"] || !flagged["core"] {
				t.Fatalf("retirement flag = %v, want storage and core retired", flagged)
			}
		})
	}
}

// A released Machine outside the managed family, which no admission proves
// off, leaves the consumer surviving, so the destroy still refuses before
// registration; a staged destroy that keeps the released node refuses before
// registration too, at the physical Machine it keeps.
func TestAConsumerSurvivesAReleaseWithoutAnAdmissionPowerProof(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		managed bool
		floor   reconciliation.Stage
		code    string
	}{
		"a released Machine outside the managed family": {false, "", "destroy.consumer-survives"},
		"a staged destroy that keeps the released node": {true, reconciliation.StageClusters, "destroy.stage-keeps-host"},
	} {
		t.Run(name, func(t *testing.T) {
			h, capability, machines := releasedConsumerHarness(t, tc.managed)
			warnings, err := arrangedPreview(t, h, capability, func(*consumingTestCapability, deletingMachine) {}, machines.deletingMachine)
			const pair = "ArtifactServer/cluster consumes ArtifactServer/storage"
			if survives := slices.ContainsFunc(warnings, func(d diagnostics.Diagnostic) bool {
				return d.Code == "plan.consumer-outlives-destroy" && strings.Contains(d.Message, pair+" and outlives")
			}); err != nil || survives == tc.managed {
				t.Fatalf("apply plan warnings = %+v (%v)", warnings, err)
			}
			before, _ := durableOperation(t, h)
			capability.admitted = true
			_, err = h.service.Destroy(context.Background(), DestroyRequest{ContextName: testContextName, Command: Command{Floor: string(tc.floor)}, SkipConfirmation: true})
			after, _ := durableOperation(t, h)
			if firstCode(err) != tc.code || tc.managed != !strings.Contains(diagnostics.Of(err)[0].Message, pair+" and survives this destroy") || len(h.capability.destroys) != 0 || after.ID != before.ID {
				t.Fatalf("a consumer on unproved released nodes admitted retirement: %v (%v)", h.capability.destroys, diagnostics.Of(err))
			}
		})
	}
}

// The survivor decision a staged removal takes over its own blocks: without
// the released node's Machine block the consumer survives, with it it leaves.
func TestARemovalKeepingTheReleasedNodeLeavesTheConsumerSurviving(t *testing.T) {
	t.Parallel()
	h, capability, _ := releasedConsumerHarness(t, true)
	consumed(capability)
	for _, keepsNode := range []bool{false, true} {
		var definitions []reconciliation.BlockDefinition
		for _, definition := range consumerDefinitions() {
			if keepsNode && definition.ID == "node" {
				continue
			}
			if keepsNode && definition.ID == "cluster" {
				definition.Dependencies = nil
			}
			definitions = append(definitions, definition)
		}
		applied, err := reconciliation.NewPlan(reconciliation.Apply, definitions)
		if err != nil {
			t.Fatal(err)
		}
		removal, err := applied.Inverse()
		if err != nil {
			t.Fatal(err)
		}
		if survives := len(h.service.computePhases(removal).survivors["storage"]) != 0; survives != keepsNode {
			t.Fatalf("a removal that keeps the node = %v: the consumer survives = %v", keepsNode, survives)
		}
	}
}

// D293: the admission proof is what lets the consumer leave, so a released
// node that reads powered on refuses the fresh destroy before registration
// and before any retirement.
func TestAFreshDestroyRefusesWhileAReleasedConsumerNodeRuns(t *testing.T) {
	t.Parallel()
	h, capability, machines := releasedConsumerHarness(t, true)
	if _, err := arrangedPreview(t, h, capability, func(*consumingTestCapability, deletingMachine) {}, machines.deletingMachine); err != nil {
		t.Fatal(err)
	}
	machines.on["node"] = true
	before, _ := durableOperation(t, h)
	_, err := destroy(h)
	after, _ := durableOperation(t, h)
	if firstCode(err) != "lifecycle.start-power" || !strings.Contains(diagnostics.Of(err)[0].Message, "Machine/ocp-01") || len(h.capability.destroys) != 0 || after.ID != before.ID {
		t.Fatalf("a running released node admitted the destroy: %v (%v)", h.capability.destroys, diagnostics.Of(err))
	}
	if flagged := retiredProbes(capability.retiringTestCapability); len(flagged) != 0 {
		t.Fatalf("a refused destroy probed retirement: %v", flagged)
	}
}

func (c *consumingTestCapability) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(c, block)
}

func (m releasingMachine) Facts(block reconciliation.Block) (Facts, error) {
	return realizedFacts(m.deletingMachine.Facts(block))
}

func TestAHomeBlockBoundToNoNodeLeavesItsConsumerNoNodes(t *testing.T) {
	t.Parallel()
	h, c, _ := consumerHarness(t)
	consumed(c)
	extra := stagedDefinition("cluster-extra", reconciliation.StageClusters, "cluster")
	extra.Object = "cluster"
	consumer := stagedDefinition("consumer", reconciliation.StageClusters, "cluster")
	for _, test := range []struct {
		definitions []reconciliation.BlockDefinition
		want        []string
	}{
		{[]reconciliation.BlockDefinition{stagedDefinition("cluster", reconciliation.StageClusters), consumer}, []string{"ocp-01"}},
		{[]reconciliation.BlockDefinition{stagedDefinition("cluster", reconciliation.StageClusters), extra, consumer}, nil},
	} {
		plan, err := reconciliation.NewPlan(reconciliation.Apply, test.definitions)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := plan.Block("consumer")
		home, machines := h.service.home(plan, block, c)
		if home != (reconciliation.ObjectRef{Kind: "ArtifactServer", Object: "cluster"}) || !slices.Equal(machines, test.want) || (test.want == nil) != (machines == nil) {
			t.Fatalf("home over %d blocks = %v %v, want %v", len(plan.Blocks), home, machines, test.want)
		}
	}
}
