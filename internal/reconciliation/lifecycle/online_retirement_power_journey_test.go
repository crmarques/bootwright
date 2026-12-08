package lifecycle_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	hostuse "github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type liveRetirementMachine struct {
	*probedMachines
	refuse string
}

func (m *liveRetirementMachine) Contract() hostuse.Contract {
	contract := m.probedMachines.Contract()
	contract.ProbesQuiescence = false
	return contract
}

func (m *liveRetirementMachine) StartPower(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if m.refuse != "" && probe.Block.Object == m.refuse {
		return lifecycle.Quiescence{}, errors.New("the second host's power could not be proved")
	}
	return m.probedMachines.StartPower(ctx, probe)
}

func (m liveRetirementMachine) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	stopped, err := m.StartPower(ctx, lifecycle.Probe{})
	if err != nil || !stopped.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, errors.New("the retirement host was not stopped before machine removal")
	}
	return m.fleetMachines.Destroy(ctx, e)
}

type liveRetirementCluster struct {
	*fleetMachines
	calls []string
}

func (*liveRetirementCluster) hostMachines(reconciliation.Block) ([]string, error) {
	return []string{"example-node-a", "example-node-b"}, nil
}

func (*liveRetirementCluster) Hosts(reconciliation.Block) ([]hostuse.HostUse, error) {
	return []hostuse.HostUse{{Machine: "example-node-a", Use: hostuse.Placed}, {Machine: "example-node-b", Use: hostuse.Placed}}, nil
}

func (c *liveRetirementCluster) Contract() hostuse.Contract {
	contract := c.fleetMachines.Contract()
	contract.RetirementNeed = reconciliation.NeedHostReleased
	return contract
}

func (c *liveRetirementCluster) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent}, nil
}

func (c *liveRetirementCluster) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	c.calls = append(c.calls, "retire")
	state, err := c.fleetMachines.Quiescent(ctx, lifecycle.Probe{})
	if err != nil || state.State != lifecycle.Live || !e.RetiredWithHosts {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, errors.New("cannot reach the retirement host")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"retired":true}`)}, nil
}

func (c *liveRetirementCluster) ObserveRemoval(ctx context.Context, _ lifecycle.Execution) (lifecycle.Observation, error) {
	c.calls = append(c.calls, "observe")
	state, err := c.fleetMachines.Quiescent(ctx, lifecycle.Probe{})
	if err != nil || state.State != lifecycle.Live {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, errors.New("cannot observe the retirement host")
	}
	return lifecycle.Observation{Effect: reconciliation.EffectNoEffect}, nil
}

type liveRetirementPreStop struct {
	*fleetMachines
	cluster *liveRetirementCluster
	fail    bool
}

func (p *liveRetirementPreStop) Destroy(_ context.Context, _ lifecycle.Execution) (lifecycle.Result, error) {
	p.cluster.calls = append(p.cluster.calls, "pre-stop")
	if p.fail {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, errors.New("the pre-stop inverse lost its reply")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"released":true}`)}, nil
}

func (*liveRetirementPreStop) ObserveRemoval(context.Context, lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.Observation{Effect: reconciliation.EffectNoEffect}, nil
}

func TestResumedOnlineRetirementProvesCleanupBeforeStoppingItsHost(t *testing.T) {
	for _, test := range []struct {
		name      string
		preStop   bool
		refuse    string
		wantCalls []string
	}{
		{name: "retirement retry", wantCalls: []string{"retire", "observe", "retire", "stop:example-node-a", "stop:example-node-b"}},
		{name: "early pre-stop inverse", preStop: true, wantCalls: []string{"pre-stop", "pre-stop", "retire", "stop:example-node-a", "stop:example-node-b"}},
		{name: "whole stop preflight", refuse: "example-node-b", wantCalls: []string{"retire", "observe"}},
	} {
		t.Run(test.name, func(t *testing.T) { testResumedOnlineRetirement(t, test.preStop, test.refuse, test.wantCalls) })
	}
}

func testResumedOnlineRetirement(t *testing.T, withPreStop bool, refuse string, wantCalls []string) {
	t.Helper()
	ctx := context.Background()
	fleet := &fleetMachines{}
	machine := &liveRetirementMachine{probedMachines: &probedMachines{fleetMachines: fleet}}
	cluster := &liveRetirementCluster{fleetMachines: fleet}
	bindings := []lifecycle.BoundCapability{
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.Machine), Implementation: fleetMachineImplementation, Family: reconciliation.ManagedMachineFamily}, Capability: machine},
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.CephCluster), Implementation: "fixture-cluster"}, Capability: cluster},
	}
	var definitions []reconciliation.BlockDefinition
	hosts, _ := cluster.hostMachines(reconciliation.Block{})
	var upstream []string
	for _, name := range hosts {
		upstream = append(upstream, "machine-"+name)
		definitions = append(definitions, reconciliation.BlockDefinition{ID: "machine-" + name, Description: "create the Machine", Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: name, Implementation: fleetMachineImplementation, ContentDigest: strings.Repeat("c", 64), Request: json.RawMessage(`{"name":"` + name + `"}`)})
	}
	preStop := &liveRetirementPreStop{fleetMachines: fleet, cluster: cluster, fail: true}
	if withPreStop {
		bindings = append(bindings, lifecycle.BoundCapability{Binding: lifecycle.CapabilityBinding{Kind: "FixtureInstall", Implementation: "fixture-install"}, Capability: preStop})
		definitions = append(definitions, reconciliation.BlockDefinition{ID: "install-example-node-a", Description: "install the Machine", Stage: reconciliation.StageMachines,
			Kind: "FixtureInstall", Object: hosts[0], Implementation: "fixture-install", ContentDigest: strings.Repeat("d", 64), Dependencies: []string{upstream[0]}, Request: json.RawMessage(`{}`)})
		upstream = append(upstream, "install-example-node-a")
	}
	definitions = append(definitions, reconciliation.BlockDefinition{ID: "cluster-example", Description: "create the cluster", Stage: reconciliation.StageClusters, Kind: string(api.CephCluster), Object: "example",
		Implementation: "fixture-cluster", ContentDigest: strings.Repeat("e", 64), Dependencies: upstream, Request: json.RawMessage(`{"name":"example"}`)})
	journey := lifecycle.NewBoundJourney(t, bindings, lifecycle.CapabilityPlan{Definitions: definitions})
	resumed := false
	journey.WithMachineDriver(func(_ context.Context, _ lifecycle.Execution, proof lifecycle.BlockEvidence, start bool) error {
		if start {
			if resumed {
				t.Error("the resumed destroy started a machine it found running")
			}
			return nil
		}
		cluster.calls = append(cluster.calls, "stop:"+proof.Object)
		setRunning(fleet, start)
		return nil
	})
	apply, err := journey.Service.Apply(ctx, lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	if err != nil || apply.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("apply = %+v (%v)", apply, err)
	}
	destroy := lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}
	setRunning(fleet, false)
	first, err := journey.Service.Destroy(ctx, destroy)
	if err == nil || first.Receipt.State != string(reconciliation.OperationUnknown) {
		t.Fatalf("first destroy = %+v (%v), want an unproved retirement", first, err)
	}
	if intents := journey.PowerIntents(t); len(intents) != 0 {
		t.Fatalf("the first destroy left power intents %v open over Machines it read off again", intents)
	}
	setRunning(fleet, true)
	preStop.fail, machine.refuse, resumed = false, refuse, true
	next, err := journey.Service.Destroy(ctx, destroy)
	if refuse != "" {
		if err == nil || !slices.Equal(cluster.calls, wantCalls) || len(fleet.removed) != 0 {
			t.Fatalf("continuation = %+v (%v), actions %v, removed %v", next, err, cluster.calls, fleet.removed)
		}
		return
	}
	if err != nil || next.Receipt.State != string(reconciliation.OperationDone) ||
		!slices.Equal(cluster.calls, wantCalls) {
		t.Fatalf("continuation = %+v (%v), actions %v", next, err, cluster.calls)
	}
}

func (c *liveRetirementCluster) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	hosts, err := c.hostMachines(block)
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), Hosts: lifecycle.LinkHosts(lifecycle.RunsOn, hosts), Bound: true, OnlineRetirement: hosts}, err
}

func (*liveRetirementPreStop) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), PreStopRemoval: true}, nil
}

type startingRetirementCluster struct{ *liveRetirementCluster }

func (c startingRetirementCluster) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	c.calls = append(c.calls, "retire")
	if state, err := c.fleetMachines.Quiescent(ctx, lifecycle.Probe{}); err != nil || state.State != lifecycle.Live {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, errors.New("the power session did not start the retirement hosts")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"retired":true}`)}, nil
}

func startingRetirementJourney(t *testing.T, drive func(bool) error) (*lifecycle.CapabilityJourney, startingRetirementCluster, *fleetMachines) {
	t.Helper()
	fleet := &fleetMachines{}
	machine := &liveRetirementMachine{probedMachines: &probedMachines{fleetMachines: fleet}}
	cluster := startingRetirementCluster{&liveRetirementCluster{fleetMachines: fleet}}
	bindings := []lifecycle.BoundCapability{
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.Machine), Implementation: fleetMachineImplementation, Family: reconciliation.ManagedMachineFamily}, Capability: machine},
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.CephCluster), Implementation: "fixture-cluster"}, Capability: cluster},
	}
	var definitions []reconciliation.BlockDefinition
	hosts, _ := cluster.hostMachines(reconciliation.Block{})
	var upstream []string
	for _, name := range hosts {
		upstream = append(upstream, "machine-"+name)
		definitions = append(definitions, reconciliation.BlockDefinition{ID: "machine-" + name, Description: "create the Machine", Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: name, Implementation: fleetMachineImplementation, ContentDigest: strings.Repeat("c", 64), Request: json.RawMessage(`{"name":"` + name + `"}`)})
	}
	definitions = append(definitions, reconciliation.BlockDefinition{ID: "cluster-example", Description: "create the cluster", Stage: reconciliation.StageClusters, Kind: string(api.CephCluster), Object: "example",
		Implementation: "fixture-cluster", ContentDigest: strings.Repeat("e", 64), Dependencies: upstream, Request: json.RawMessage(`{"name":"example"}`)})
	journey := lifecycle.NewBoundJourney(t, bindings, lifecycle.CapabilityPlan{Definitions: definitions})
	journey.WithMachineDriver(func(_ context.Context, _ lifecycle.Execution, proof lifecycle.BlockEvidence, start bool) error {
		cluster.calls = append(cluster.calls, fmt.Sprintf("drive-on=%v:%s:removed=%d", start, proof.Object, len(fleet.removed)))
		if err := drive(start); err != nil {
			return err
		}
		setRunning(fleet, start)
		return nil
	})
	apply, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	if err != nil || apply.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("apply = %+v (%v)", apply, err)
	}
	setRunning(fleet, false)
	cluster.calls = nil
	return journey, cluster, fleet
}

func stoppedBeforeRemoval(calls []string) bool {
	retired := slices.Index(calls, "retire")
	if retired < 0 {
		return false
	}
	stopped := false
	for _, call := range calls[retired:] {
		if strings.HasPrefix(call, "drive-on=false:") {
			if !strings.HasSuffix(call, ":removed=0") {
				return false
			}
			stopped = true
		}
	}
	return stopped
}

func TestAFreshRetirementGateReadsPowerAfterItsRetirementStartedItsHosts(t *testing.T) {
	t.Parallel()
	journey, cluster, _ := startingRetirementJourney(t, func(bool) error { return nil })
	result, err := journey.Service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("a fresh destroy whose retirement started its hosts = %s (%+v); actions %v: the retirement stop step settled from the entry proof and the Machine removal met a running host", result.Receipt.State, diagnostics.Of(err), cluster.calls)
	}
	if !stoppedBeforeRemoval(cluster.calls) {
		t.Fatalf("the retirement gate did not stop the hosts its retirement started before their removal: %v", cluster.calls)
	}
}

var unprovedStop = diagnostics.Stop{Code: "test.unproved", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyUnproved, Cause: diagnostics.CauseUnclassified,
	Recovery: diagnostics.RecoveryRepeat, Meaning: "a test power driver lost its outcome", Remedy: "repeat the operation"}

// OD55: the session's put-back after the retirement loses its stop's outcome,
// so its intents stay open; the retirement gate then reads the hosts still
// running, stops them before their removal and closes those intents.
func TestALostPutBackLeavesTheRetirementGateToStopTheHostsAndCloseTheirIntents(t *testing.T) {
	t.Parallel()
	lost := true
	journey, cluster, fleet := startingRetirementJourney(t, func(start bool) error {
		if !start && lost {
			lost = false
			return unprovedStop.Fail("the stop has no answer", "")
		}
		return nil
	})
	result, err := journey.Service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	if lost {
		t.Fatal("the planted lost stop did not fire")
	}
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) || len(fleet.removed) != 2 {
		t.Fatalf("the destroy whose put-back lost its stop = %s (%+v), removed %v; actions %v", result.Receipt.State, diagnostics.Of(err), fleet.removed, cluster.calls)
	}
	if !stoppedBeforeRemoval(cluster.calls) || len(journey.PowerIntents(t)) != 0 {
		t.Fatalf("the retirement gate did not stop the hosts before their removal (%v), or left intents %v", cluster.calls, journey.PowerIntents(t))
	}
}

type strayRetirementCluster struct{ *liveRetirementCluster }

func (c strayRetirementCluster) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts, err := c.liveRetirementCluster.Facts(block)
	facts.OnlineRetirement = append(facts.OnlineRetirement, "example-node-c")
	return facts, err
}

func TestAMachineThatDoesNotFollowItsOnlineRetirementRefusesTheRemoval(t *testing.T) {
	t.Parallel()
	fleet := &fleetMachines{}
	machine := &liveRetirementMachine{probedMachines: &probedMachines{fleetMachines: fleet}}
	cluster := strayRetirementCluster{&liveRetirementCluster{fleetMachines: fleet}}
	bindings := []lifecycle.BoundCapability{
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.Machine), Implementation: fleetMachineImplementation, Family: reconciliation.ManagedMachineFamily}, Capability: machine},
		{Binding: lifecycle.CapabilityBinding{Kind: string(api.CephCluster), Implementation: "fixture-cluster"}, Capability: cluster},
	}
	var definitions []reconciliation.BlockDefinition
	for _, name := range []string{"example-node-a", "example-node-b", "example-node-c"} {
		definitions = append(definitions, reconciliation.BlockDefinition{ID: "machine-" + name, Description: "create the Machine", Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: name, Implementation: fleetMachineImplementation, ContentDigest: strings.Repeat("c", 64), Request: json.RawMessage(`{"name":"` + name + `"}`)})
	}
	definitions = append(definitions, reconciliation.BlockDefinition{ID: "cluster-example", Description: "create the cluster", Stage: reconciliation.StageClusters, Kind: string(api.CephCluster), Object: "example",
		Implementation: "fixture-cluster", ContentDigest: strings.Repeat("e", 64), Dependencies: []string{"machine-example-node-a", "machine-example-node-b"}, Request: json.RawMessage(`{"name":"example"}`)})
	journey := lifecycle.NewBoundJourney(t, bindings, lifecycle.CapabilityPlan{Definitions: definitions})
	if apply, err := journey.Service.Apply(context.Background(), lifecycle.ApplyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true}); err != nil || apply.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("apply = %+v (%v)", apply, err)
	}
	setRunning(fleet, false)
	_, err := journey.Service.Destroy(context.Background(), lifecycle.DestroyRequest{ContextName: lifecycle.JourneyContext, SkipConfirmation: true})
	reported := diagnostics.Of(err)
	if len(reported) == 0 || reported[0].Code != "engine.records-damaged" || reported[0].Message != "Machine/example-node-c does not follow its online retirement" || len(fleet.removed) != 0 || len(cluster.calls) != 0 {
		t.Fatalf("the destroy = %+v; removed %v, actions %v", reported, fleet.removed, cluster.calls)
	}
}
