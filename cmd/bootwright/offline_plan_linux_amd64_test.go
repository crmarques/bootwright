//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// offlineOptions are the production options lifecycle.PlanOffline reads.
func offlineOptions() lifecycle.Options {
	return lifecycle.Options{Contracts: currentExecutionContract, EffectBearing: effectBearing}
}

// planOffline plans state whole for the context name through this build's
// composition and the engine's one planning entry.
func planOffline(t *testing.T, state *compilation.State, name string) (lifecycle.OfflinePlan, error) {
	t.Helper()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	return lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{Name: name}, state, nil)
}

// refusalCodes are the diagnostic codes an error carries, in order.
func refusalCodes(err error) []string {
	var codes []string
	for _, reported := range diagnostics.Of(err) {
		codes = append(codes, reported.Code)
	}
	if len(codes) == 0 && err != nil {
		codes = append(codes, err.Error())
	}
	return codes
}

// plannedRefusals are the tracked examples, beside refusedExample, that the
// engine refuses to plan today, each with the codes it refuses with. A listed
// example that plans, or refuses with other codes, fails as stale.
var plannedRefusals = map[string][]string{}

// planCorpus plans each named state through the resolver and returns the
// examples that plan, with one failure for each that refuses unlisted, each
// listed refusal it does not raise and each listing no name reaches.
func planCorpus(resolver lifecycle.CapabilityResolver, states map[string]*compilation.State, listed map[string][]string) ([]plannedExample, []string) {
	var planned []plannedExample
	var failures []string
	for _, name := range slices.Sorted(maps.Keys(states)) {
		state := states[name]
		frozen, err := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{Name: name}, state, nil)
		want, refuses := listed[name]
		switch {
		case err != nil && !refuses:
			failures = append(failures, fmt.Sprintf("%s: the engine refuses to plan it: %v", name, diagnostics.Of(err)))
		case err != nil && !slices.Equal(refusalCodes(err), want):
			failures = append(failures, fmt.Sprintf("%s: the engine refuses it with %s, and plannedRefusals lists %s", name, strings.Join(refusalCodes(err), ","), strings.Join(want, ",")))
		case err == nil && refuses:
			failures = append(failures, fmt.Sprintf("%s: plannedRefusals lists %s, and the engine plans it", name, strings.Join(want, ",")))
		}
		if err != nil {
			continue
		}
		blocks := make([]familyBlock, 0, len(frozen.Definitions))
		for _, definition := range frozen.Definitions {
			blocks = append(blocks, familyBlock{definition.Family, definition})
		}
		planned = append(planned, plannedExample{name: name, state: state, blocks: blocks, plan: frozen})
	}
	for name := range listed {
		if _, found := states[name]; !found {
			failures = append(failures, "plannedRefusals lists "+name+", which is no planned example")
		}
	}
	slices.Sort(failures)
	return planned, failures
}

// failingCapability is a production capability whose Plan errors.
type failingCapability struct{ lifecycle.Capability }

func (failingCapability) Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	return lifecycle.CapabilityPlan{}, fmt.Errorf("planted plan failure")
}

type plantedResolver struct {
	lifecycle.CapabilityResolver
	kind, implementation string
}

func (r plantedResolver) Resolve(kind, implementation string) (lifecycle.Capability, bool) {
	capability, ok := r.CapabilityResolver.Resolve(kind, implementation)
	if ok && kind == r.kind && implementation == r.implementation {
		return failingCapability{capability}, true
	}
	return capability, ok
}

// A capability whose Plan errors on an example fails the corpus that every
// corpus proof reads, instead of dropping the capability's blocks; and a
// listed refusal that no longer happens fails as stale.
func TestThePlanningCorpusFailsOnAPlantedCapabilityPlanError(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	state, _ := compileAcceptance(t, exampleDirectory(t, "lab-rhel"))
	states := map[string]*compilation.State{"lab-rhel": state}
	planned, failures := planCorpus(resolver, states, nil)
	if len(failures) != 0 || len(planned) != 1 || len(planned[0].blocks) == 0 {
		t.Fatalf("lab-rhel plans %d examples with failures %v", len(planned), failures)
	}
	block := planned[0].plan.Plan.Blocks[0]
	planted := plantedResolver{CapabilityResolver: resolver, kind: block.Kind, implementation: block.Implementation}
	planned, failures = planCorpus(planted, states, nil)
	if len(planned) != 0 || len(failures) != 1 || !strings.Contains(failures[0], "lab-rhel: the engine refuses to plan it") {
		t.Fatalf("a planted %s Plan error leaves %d planned examples and failures %v", block.Implementation, len(planned), failures)
	}
	if _, failures = planCorpus(planted, states, map[string][]string{"lab-rhel": {"plan.other"}}); len(failures) != 1 || !strings.Contains(failures[0], "and plannedRefusals lists plan.other") {
		t.Fatalf("a refusal with an unlisted code fails %v", failures)
	}
	if _, failures = planCorpus(resolver, states, map[string][]string{"lab-rhel": {"plan.other"}}); len(failures) != 1 || !strings.Contains(failures[0], "and the engine plans it") {
		t.Fatalf("a stale listing fails %v", failures)
	}
}

// servicePlan previews a fresh apply of the example through a lifecycle
// Service composed as production composes it, and returns the plan the preview
// froze with the context identity it read, or the preview's refusal.
func servicePlan(t *testing.T, name string) (reconciliation.Plan, lifecycle.ContextIdentity, error) {
	t.Helper()
	_, _, deps := productionSourcesWiring(t, name, name, exampleDirectory(t, name))
	compiler := wireCompiler()
	secrets := wireSecrets(deps, compiler)
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, compiler, secrets.binder)
	var frozen reconciliation.Plan
	options.PlanInspection = func(_ context.Context, _ string, _ api.Catalog, plan reconciliation.Plan, _ []reconciliation.Block) ([]lifecycle.PlanCheck, error) {
		frozen = plan
		return nil, nil
	}
	service := lifecycle.New(deps.Lifecycle.Workspace, compiler, secrets.binder, deps.Lifecycle.Host, automationDigest{}, deps.Lifecycle.Guard, capabilities, options)
	result, err := service.Plan(context.Background(), lifecycle.PlanRequest{ContextName: name, Verb: reconciliation.Apply})
	if err != nil {
		return reconciliation.Plan{}, lifecycle.ContextIdentity{}, err
	}
	if len(frozen.Blocks) == 0 {
		t.Fatalf("%s: the preview inspected no plan", name)
	}
	return frozen, result.Context, nil
}

// The Service and PlanOffline freeze the same plan, or refuse alike, for every
// tracked example admission accepts: the Service plans a fresh apply through
// PlanOffline's steps.
func TestTheServiceAndPlanOfflineFreezeTheSamePlanForEveryExample(t *testing.T) {
	t.Parallel()
	for name := range exampleDirectories(t) {
		if name == refusedExample {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			served, identity, servedErr := servicePlan(t, name)
			state, _ := compileAcceptance(t, exampleDirectory(t, name))
			resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
			if servedErr != nil {
				identity = lifecycle.ContextIdentity{Name: name}
			}
			offline, offlineErr := lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), identity, state, nil)
			if servedErr != nil || offlineErr != nil {
				if !slices.Equal(refusalMessages(servedErr), refusalMessages(offlineErr)) {
					t.Fatalf("the Service refuses %v and PlanOffline %v", refusalMessages(servedErr), refusalMessages(offlineErr))
				}
				return
			}
			want, err := served.Digest()
			if err != nil {
				t.Fatal(err)
			}
			if got, err := offline.Plan.Digest(); err != nil || got != want {
				t.Fatalf("PlanOffline freezes digest %s (%v), the Service %s; first change %+v", got, err, want, firstChange(served, offline.Plan))
			}
		})
	}
}

func refusalMessages(err error) []string {
	var messages []string
	for _, reported := range diagnostics.Of(err) {
		messages = append(messages, reported.Code+": "+reported.Message)
	}
	if len(messages) == 0 && err != nil {
		messages = append(messages, err.Error())
	}
	return messages
}

func firstChange(want, got reconciliation.Plan) reconciliation.BlockChange {
	first, _ := reconciliation.Compare(want, got).First()
	return first
}
