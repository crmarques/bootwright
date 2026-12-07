//go:build linux && amd64

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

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
	return lifecycle.PlanOffline(context.Background(), resolver, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: name}, state, nil)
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

// A capability whose Plan errors on an input fails the corpus that every
// corpus proof reads, instead of dropping the capability's blocks; a listed
// code with another subject fails; and a listed refusal that no longer
// happens fails as stale.
func TestThePlanningCorpusFailsOnAPlantedCapabilityPlanError(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	input := planningInput{name: "lab-rhel", sources: exampleDirectory(t, "lab-rhel")}
	planned, failures := planCorpus(resolver, []planningInput{input})
	if len(failures) != 0 || len(planned) != 1 || len(planned[0].blocks) == 0 {
		t.Fatalf("lab-rhel plans %d inputs with failures %v", len(planned), failures)
	}
	block := planned[0].plan.Plan.Blocks[0]
	planted := plantedResolver{CapabilityResolver: resolver, kind: block.Kind, implementation: block.Implementation}
	planned, failures = planCorpus(planted, []planningInput{input})
	if len(planned) != 0 || len(failures) != 1 || !strings.Contains(failures[0], "lab-rhel: it is refused, and the corpus lists no refusal") {
		t.Fatalf("a planted %s Plan error leaves %d planned inputs and failures %v", block.Implementation, len(planned), failures)
	}
	_, failures = planCorpus(planted, []planningInput{{name: input.name, sources: input.sources, refuses: []corpusRefusal{{Code: "plan.other"}}}})
	if len(failures) != 1 || !strings.Contains(failures[0], "and the corpus lists plan.other") {
		t.Fatalf("a refusal with an unlisted code fails %v", failures)
	}
	state, _ := compileAcceptance(t, input.sources)
	_, err := lifecycle.PlanOffline(context.Background(), planted, offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: input.name}, state, nil)
	code := refusalCodes(err)
	if len(code) != 1 {
		t.Fatalf("the planted Plan error refuses with %v", code)
	}
	_, failures = planCorpus(planted, []planningInput{{name: input.name, sources: input.sources, refuses: []corpusRefusal{{Code: code[0], Kind: "Machine", Name: "elsewhere"}}}})
	if len(failures) != 1 || !strings.Contains(failures[0], "and the corpus lists "+code[0]+" | Machine | elsewhere") {
		t.Fatalf("a listed code with another subject fails %v", failures)
	}
	_, failures = planCorpus(resolver, []planningInput{{name: input.name, sources: input.sources, refuses: []corpusRefusal{{Code: "plan.other"}}}})
	if len(failures) != 1 || !strings.Contains(failures[0], "and the engine plans it") {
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
	capabilities, options := lifecycleComposition(deps.Lifecycle, deps.Controller, secrets.binder)
	var frozen reconciliation.Plan
	options.Admissions = []lifecycle.Admission{{ID: "plan-capture", Point: lifecycle.AdmitInvocation, Check: planCapture{plan: &frozen}}}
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
				identity = lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: name}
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

// planCapture is the capture point: the one invocation row of a preview
// reads the plan the preview froze.
type planCapture struct{ plan *reconciliation.Plan }

func (c planCapture) Admit(_ context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	*c.plan = request.Plan
	return nil, nil
}
