package kubevirt

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// HostCapability proves one KubeVirt provider's host cluster. It changes
// nothing there, so its removal takes nothing back.
type HostCapability struct {
	runner       Runner
	lender       HostAccess
	requirements HostRequirements
	needs        []reconciliation.NeedClass
	authored     AuthoredProviders
}

// MachineCapability realizes one VirtualMachine and its root disk on the
// host cluster its provider proved.
type MachineCapability struct {
	runner Runner
	lender HostAccess
}

type HostRequirements func(catalog api.Catalog, cluster string) ([]reconciliation.ObjectRef, bool)

type AuthoredProviders func(catalog api.Catalog, cluster string) []string

func (c HostCapability) WithRequirementClasses(classes ...reconciliation.NeedClass) HostCapability {
	c.needs = classes
	return c
}

func (c HostCapability) WithAuthoredProviders(authored AuthoredProviders) HostCapability {
	c.authored = authored
	return c
}

func NewHost(runner Runner, requirements HostRequirements) HostCapability {
	return HostCapability{runner: runner, lender: NewLender(runner), requirements: requirements}
}

func NewMachine(runner Runner) MachineCapability {
	return MachineCapability{runner: runner, lender: NewLender(runner)}
}

const (
	hostVariable    = "bootwright_substrate_kubevirt_host"
	machineVariable = "bootwright_substrate_kubevirt_machine"
	hostDeadline    = 10 * time.Minute
	machineDeadline = 20 * time.Minute
)

// Plan derives one proof block per KubeVirt provider. It reads no host,
// endpoint or Secret material and performs no effect.
func (c HostCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, kubevirtPlanWithoutState.Fail("lifecycle planning requires compiled desired state", "")
	}
	catalog := input.State.Effective()
	requests, err := HostRequests(catalog, input.Controller, input.Context.Name)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := HostContentDigest()
	for _, request := range requests {
		request.Identity.OwnershipID = input.Context.OwnershipID
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    hostDescription(input.Verb, request),
			Stage:          reconciliation.StageSubstrates,
			Requires:       c.hostRequires(catalog, request),
			Impacts:        hostImpacts(input.Verb, request),
			Groups:         hostGroups(input.Verb, request),
			Kind:           HostKind,
			Object:         request.Identity.Object,
			Family:         substrate.HostFamily,
			Implementation: HostImplementation,
			ContentDigest:  digest,
			Request:        canonical,
		})
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c HostCapability) hostRequires(catalog api.Catalog, request HostRequest) []reconciliation.ObjectRef {
	if request.HostCluster == "" {
		return nil
	}
	requires := []reconciliation.ObjectRef{{Kind: clusterKind, Object: request.HostCluster, Family: reconciliation.EveryBlock}}
	if c.requirements != nil {
		blocks, _ := c.requirements(catalog, request.HostCluster)
		requires = append(requires, blocks...)
	}
	return requires
}

func hostDescription(verb reconciliation.Verb, request HostRequest) string {
	if verb == reconciliation.Destroy {
		return "release the proof of the host cluster of " + request.Identity.Object + " and leave the host as it is"
	}
	if request.HostCluster != "" {
		return "prove the host cluster " + request.HostCluster + " of " + request.Identity.Object + " and its namespace " + request.Namespace
	}
	return "prove the host cluster of " + request.Identity.Object + " and its namespace " + request.Namespace
}

// hostImpacts lists nothing for a removal, which reads nothing and changes
// nothing, and the namespace the proof reads for an apply.
func hostImpacts(verb reconciliation.Verb, request HostRequest) []string {
	if verb == reconciliation.Destroy {
		return nil
	}
	return []string{"read-namespace " + request.Namespace}
}

func hostGroups(verb reconciliation.Verb, request HostRequest) []reconciliation.Group {
	steps := [][2]string{
		{"reach-host", "reach the host cluster's API through the provider's kubeconfig"},
		{"prove-host", "prove OpenShift Virtualization, the namespace, the root class, the upload proxy, access and networks"},
	}
	if verb == reconciliation.Destroy {
		steps = [][2]string{{"release-proof", "take nothing back; the host cluster is the operator's"}}
	}
	return lifecycle.StepGroups(steps, []string{request.Placement.Machine})
}

func (c HostCapability) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{
		Description: hostDescription(reconciliation.Destroy, request),
		Impacts:     hostImpacts(reconciliation.Destroy, request),
		Groups:      hostGroups(reconciliation.Destroy, request),
		Reads:       false,
	}, nil
}

func (HostCapability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}, nil
}

// Apply runs the proof. It changes nothing on the host, so a proof that holds
// is unchanged and one that does not fails before any Machine is touched.
func (c HostCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("apply"), execution, "apply")
}

// Destroy publishes the proof released: it reads nothing on the host and is
// lent no access, because the proof created nothing there to take back.
func (c HostCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("destroy"), execution, "destroy")
}

func (c HostCapability) mutation(operation string) lifecycle.Mutation[HostRequest] {
	return lifecycle.Mutation[HostRequest]{
		Prepare: c.prepare, Run: func(ctx context.Context, execution lifecycle.Execution, _ string, request HostRequest) (lifecycle.RunResult, error) {
			return c.prove(ctx, execution, operation, request)
		},
		Reading: func(request HostRequest, digest string) lifecycle.EffectReading {
			return lifecycle.EffectReading{
				Presence: func(evidence []byte) error { return ValidateHostPresence(evidence, request, digest) },
				Absence:  func(evidence []byte) error { return ValidateHostAbsence(evidence, digest) },
			}
		},
		Unusable: kubevirtOutcomeUnusable.Fail("the KubeVirt provider adapter reported no usable outcome", ""),
	}
}

// Observe repeats the proof read-only: a holding proof is completed, any other answer unknown.
func (c HostCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return unknown, err
	}
	result, err := c.prove(ctx, execution, "observe", request)
	if err != nil {
		return unknown, err
	}
	if ValidateHostPresence(result.Evidence, request, execution.Block.RequestDigest) != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: result.Evidence}, nil
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Outcome: reconciliation.OutcomeUnchanged, Evidence: result.Evidence}, nil
}

func (c HostCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	evidence, err := c.released(ctx, execution)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: evidence}, nil
}

func (HostCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	if verb == reconciliation.Destroy {
		return ValidateHostAbsence(evidence, block.RequestDigest)
	}
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return err
	}
	return ValidateHostPresence(evidence, request, block.RequestDigest)
}

func (c HostCapability) released(ctx context.Context, execution lifecycle.Execution) ([]byte, error) {
	if _, err := c.prepare(ctx, execution); err != nil {
		return nil, err
	}
	evidence, err := json.Marshal(HostEvidence{
		Absent: true, Failures: []HostFailure{}, Networks: []NetworkEvidence{}, Postcondition: true, Request: adapterprotocol.Digest(execution.Block.RequestDigest),
	})
	if err != nil {
		return nil, kubevirtEvidenceUnencodable.Fail("the KubeVirt provider removal evidence cannot be encoded", "")
	}
	return evidence, nil
}

// Quiescent is derived: the proof holds nothing a removal could interrupt.
func (HostCapability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its removal takes nothing back"}, nil
}

// Unsupported refuses every selected KubeVirt object this arm cannot realize,
// before registration.
func (c HostCapability) Unsupported(state *compilation.State) []lifecycle.Refusal {
	if state == nil {
		return nil
	}
	catalog := state.Effective()
	found := Refusals(catalog)
	for _, provider := range providers(catalog) {
		cluster := substrate.HostCluster(provider)
		if cluster == "" {
			continue
		}
		if _, provided := c.hostFacts(catalog, cluster); !provided {
			if authored := c.authoredProviders(catalog, cluster); len(authored) != 0 {
				found = append(found, lifecycle.RefusalOf(provider,
					"a KubeVirt provider hosted by OpenShiftCluster/"+cluster+" needs the built-in kubevirt package on that cluster, which alone renders the provider's namespace, service account and roles, and ClusterAddon/"+authored[0]+" that provides kubevirt does not",
					"bind the kubevirt package to OpenShiftCluster/"+cluster+", or name the host through spec.kubevirt.kubeconfigRef on "+provider.Identity()))
				continue
			}
			found = append(found, lifecycle.RefusalOf(provider,
				"a KubeVirt provider hosted by OpenShiftCluster/"+cluster+" needs an add-on instance on that cluster that provides kubevirt, which owns the provider's namespace and access",
				"bind the kubevirt package to OpenShiftCluster/"+cluster+", or name the host through spec.kubevirt.kubeconfigRef on "+provider.Identity()))
		}
	}
	return lifecycle.SortRefusals(found)
}

func (c HostCapability) authoredProviders(catalog api.Catalog, cluster string) []string {
	if c.authored == nil {
		return nil
	}
	return c.authored(catalog, cluster)
}

func (c HostCapability) hostFacts(catalog api.Catalog, cluster string) ([]reconciliation.ObjectRef, bool) {
	if c.requirements == nil {
		return nil, false
	}
	return c.requirements(catalog, cluster)
}

func (c HostCapability) prepare(ctx context.Context, execution lifecycle.Execution) (HostRequest, error) {
	if err := ctx.Err(); err != nil {
		return HostRequest{}, err
	}
	if c.runner == nil {
		return HostRequest{}, kubevirtUnconfigured.Fail("the KubeVirt provider adapter is not configured", "")
	}
	request, err := DecodeHostRequest(execution.Block.Request)
	if err != nil {
		return HostRequest{}, err
	}
	if !reconciliation.ValidContextOwnershipID(request.Identity.OwnershipID) {
		return HostRequest{}, kubevirtContextInvalid.Fail("the frozen KubeVirt request has no valid context ownership ID", "")
	}
	return request, nil
}

func (c HostCapability) prove(ctx context.Context, execution lifecycle.Execution, operation string, request HostRequest) (lifecycle.RunResult, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	deadline := hostDeadline
	var materials []lifecycle.MaterialFile
	if operation != "destroy" {
		deadline += time.Duration(len(request.TemplateSnapshots)) * (hostDeadline + 2*time.Minute)
		lent, release, err := lentAccess(ctx, c.lender, &execution, request.HostCluster, request.KubeconfigRef, request.Namespace, request.Placement, deadline)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		defer release()
		materials = lent
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: HostImplementation, Operation: operation, Variable: hostVariable,
		Canonical: canonical, Placement: request.Placement, Materials: materials, Deadline: deadline,
	}))
}

func (HostCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return secretClasses(request.Placement, request.KubeconfigRef), nil
}

func (HostCapability) ProducedInputs(block reconciliation.Block) ([]lifecycle.ProducedInput, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostInputs(request.HostCluster), nil
}

func hostInputs(cluster string) []lifecycle.ProducedInput {
	if cluster == "" {
		return nil
	}
	return []lifecycle.ProducedInput{HostProducedInput(cluster)}
}

func secretClasses(placement machineref.Placement, kubeconfig string) secrets.Classes {
	return placement.SecretClasses().Add(secrets.AccessCredential, kubeconfig)
}

func (HostCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (HostCapability) Claimed(catalog api.Catalog) []string {
	var claimed []string
	for _, provider := range providers(catalog) {
		claimed = append(claimed, provider.Identity())
	}
	return claimed
}

func kubeconfig(reference string) []lifecycle.MaterialFile {
	return []lifecycle.MaterialFile{{Name: "host-kubeconfig", Part: secrets.ValuePart, Secret: reference, Variable: "kubeconfig"}}
}

// Plan derives one block per Machine a KubeVirt provider realizes. Each
// requires its provider's proof block by API object.
func (c MachineCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, kubevirtPlanWithoutState.Fail("lifecycle planning requires compiled desired state", "")
	}
	requests, err := MachineRequests(input.State.Effective(), input.Controller, input.Context.Name)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := MachineContentDigest()
	for _, request := range requests {
		request.Identity.OwnershipID = input.Context.OwnershipID
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		definition := reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    machineDescription(input.Verb, request),
			Stage:          reconciliation.StageMachines,
			Requires:       []reconciliation.ObjectRef{{Kind: HostKind, Object: request.Provider, Family: substrate.HostFamily}},
			Impacts:        machineImpacts(input.Verb, request),
			Groups:         machineGroups(input.Verb, request),
			Kind:           MachineKind,
			Object:         request.Identity.Object,
			Family:         substrate.MachineFamily,
			Implementation: MachineImplementation,
			ContentDigest:  digest,
			Request:        canonical,
		}
		plan.Definitions = append(plan.Definitions, definition)
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func machineDescription(verb reconciliation.Verb, request MachineRequest) string {
	if verb == reconciliation.Destroy {
		return "remove the VirtualMachine " + request.Namespace + "/" + request.Name + " of " + request.Identity.Object + " and its disks"
	}
	return "realize " + request.Identity.Object + " as the VirtualMachine " + request.Namespace + "/" + request.Name
}

func machineImpacts(verb reconciliation.Verb, request MachineRequest) []string {
	vm, volume := "create-virtual-machine ", "create-data-volume "
	impacts := []string{vm + request.Namespace + "/" + request.Name, volume + request.Namespace + "/" + request.RootVolume}
	if verb == reconciliation.Destroy {
		vm, volume = "remove-virtual-machine ", "remove-data-volume "
		impacts = []string{vm + request.Namespace + "/" + request.Name, volume + request.Namespace + "/" + request.RootVolume,
			volume + request.Namespace + "/" + request.MediaVolume}
	}
	slices.Sort(impacts)
	return impacts
}

func machineGroups(verb reconciliation.Verb, request MachineRequest) []reconciliation.Group {
	steps := [][2]string{
		{"create-machine", "create the VirtualMachine and its root disk"},
		{"verify-machine", "verify the VirtualMachine and its root disk are this context's"},
	}
	if verb == reconciliation.Destroy {
		steps = [][2]string{
			{"remove-machine", "delete the stopped VirtualMachine and its upload media"},
			{"verify-absence", "verify the VirtualMachine, its DataVolumes and its claims are gone"},
		}
	}
	return lifecycle.StepGroups(steps, []string{request.Identity.Object})
}

func (c MachineCapability) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{
		Description: machineDescription(reconciliation.Destroy, request),
		Impacts:     machineImpacts(reconciliation.Destroy, request),
		Groups:      machineGroups(reconciliation.Destroy, request),
		Effects: []reconciliation.LocatedEffect{
			reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.RootOf(request.Identity.Object), "the virtual machine "+request.Identity.Object+" and its disks"),
			reconciliation.RemovedEffect(reconciliation.EffectConfiguration, reconciliation.LocationProvider+"/"+request.Provider, "the VirtualMachine and data volumes of "+request.Identity.Object+" in "+request.Namespace),
		},
		Reads: true,
	}, nil
}

func (c MachineCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("apply"), execution, "apply")
}

func (c MachineCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation("destroy"), execution, "destroy")
}

func (c MachineCapability) mutation(operation string) lifecycle.Mutation[MachineRequest] {
	return lifecycle.Mutation[MachineRequest]{
		Prepare: c.prepare, Run: func(ctx context.Context, execution lifecycle.Execution, _ string, request MachineRequest) (lifecycle.RunResult, error) {
			return c.run(ctx, execution, operation, request)
		}, Reading: machineReading,
		Unusable: kubevirtOutcomeUnusable.Fail("the KubeVirt machine adapter reported no usable outcome", ""),
		Proved: func(execution lifecycle.Execution, request MachineRequest, result lifecycle.RunResult) error {
			return samePin(result.Evidence, execution.Block.RequestDigest, execution.ApplyProved, request)
		},
	}
}

// samePin holds a mutation's evidence to the cluster its provider's proof recorded.
func samePin(data []byte, digest string, records []lifecycle.BlockEvidence, request MachineRequest) error {
	evidence, err := decodeMachineEvidence(data, digest)
	if err != nil {
		return err
	}
	pinned, err := provedHost(records, request.Provider)
	if err != nil {
		return err
	}
	if string(evidence.KubeSystemUID) != pinned.KubeSystemUID {
		return kubevirtEvidenceMismatch.Fail("the KubeVirt machine evidence names another cluster than its provider's proof", "")
	}
	if request.TemplateSnapshot != nil && evidence.Postcondition && !evidence.Absent &&
		(evidence.TemplateSnapshot == nil || !slices.Contains(pinned.snapshots, *evidence.TemplateSnapshot)) {
		return kubevirtEvidenceMismatch.Fail("the KubeVirt machine evidence names another snapshot backing than its provider's proof", "")
	}
	return nil
}

// Observe is read-only: nothing present is positive no effect, this block's
// own VirtualMachine part way realized positive partial, and a foreign one or
// an unanswered host unknown.
func (c MachineCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Apply)
}

func (c MachineCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Destroy)
}

// machineReading reads an observation for the verb the block was frozen for,
// as the libvirt arm reads its own.
func machineReading(request MachineRequest, digest string) lifecycle.EffectReading {
	return lifecycle.EffectReading{
		Presence:   func(evidence []byte) error { return ValidateMachinePresence(evidence, request, digest) },
		Absence:    func(evidence []byte) error { return ValidateMachineAbsence(evidence, digest) },
		Partial:    func(evidence []byte) error { return ValidateMachinePartial(evidence, digest) },
		Unremoved:  func(evidence []byte) error { return ValidateMachineUnremoved(evidence, request, digest) },
		Unfinished: func(evidence []byte) error { return ValidateMachineRemovalUnfinished(evidence, request, digest) },
	}
}

func (MachineCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return err
	}
	if verb == reconciliation.Destroy {
		return ValidateMachineAbsence(evidence, block.RequestDigest)
	}
	return ValidateMachinePresence(evidence, request, block.RequestDigest)
}

func (c MachineCapability) observe(ctx context.Context, execution lifecycle.Execution, verb reconciliation.Verb) (lifecycle.Observation, error) {
	observation, err := lifecycle.ObserveBlock(ctx, c.mutation("observe"), execution, verb)
	for _, diagnostic := range diagnostics.Of(err) {
		if diagnostic.Code == kubevirtMachineDrifted.Code {
			observation.Unknown = &lifecycle.UnknownCause{Kind: lifecycle.UnknownDriftedFrozen,
				Subject: execution.Block.Description, Detail: diagnostic.Message}
			return observation, nil
		}
	}
	if err == nil && observation.Effect == reconciliation.EffectCompleted && verb == reconciliation.Apply {
		observation.Outcome = reconciliation.OutcomeUnchanged
	}
	return observation, err
}

func (c MachineCapability) prepare(ctx context.Context, execution lifecycle.Execution) (MachineRequest, error) {
	if err := ctx.Err(); err != nil {
		return MachineRequest{}, err
	}
	if c.runner == nil {
		return MachineRequest{}, kubevirtUnconfigured.Fail("the KubeVirt machine adapter is not configured", "")
	}
	request, err := DecodeMachineRequest(execution.Block.Request)
	if err != nil {
		return MachineRequest{}, err
	}
	if !reconciliation.ValidContextOwnershipID(request.Identity.OwnershipID) {
		return MachineRequest{}, kubevirtOwnershipUnavailable.Fail("the frozen KubeVirt request has no valid context ownership ID", "")
	}
	return request, nil
}

// proof is what the machine adapter takes from its provider's proof: the
// server and cluster identity it pins, the root class and the receipts of
// this block's earlier evidence.
type proof struct {
	KubeSystemUID          string            `json:"kubeSystemUID"`
	Receipts               []Receipt         `json:"receipts"`
	Server                 string            `json:"server"`
	StorageClass           string            `json:"storageClass"`
	TemplateSnapshot       *SnapshotEvidence `json:"templateSnapshot,omitempty"`
	TemplateCloneCompleted bool              `json:"templateCloneCompleted,omitempty"`
	snapshots              []SnapshotEvidence
}

func (c MachineCapability) run(ctx context.Context, execution lifecycle.Execution, operation string, request MachineRequest) (lifecycle.RunResult, error) {
	invocation, err := machineInvocation(execution, operation, request)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	return c.invoke(ctx, execution, request, invocation)
}

// machineInvocation builds the run from the request and the durable record alone; it reaches no host.
func machineInvocation(execution lifecycle.Execution, operation string, request MachineRequest) (lifecycle.Invocation, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.Invocation{}, err
	}
	if execution.ApplyOperation == "" || operation != "observe" && execution.ApplyRegistered == "" {
		return lifecycle.Invocation{}, kubevirtOwnershipUnavailable.Fail("the KubeVirt machine's ownership identity is unavailable", "")
	}
	pinned, err := provedHost(execution.ApplyProved, request.Provider)
	if err != nil {
		return lifecycle.Invocation{}, err
	}
	if request.TemplateSnapshot != nil {
		index := slices.IndexFunc(pinned.snapshots, func(evidence SnapshotEvidence) bool {
			return evidence.proves(*request.TemplateSnapshot, pinned.KubeSystemUID)
		})
		if index < 0 {
			return lifecycle.Invocation{}, kubevirtProofUnrecorded.Fail("the provider proof does not record the Machine's template snapshot", "")
		}
		pinned.TemplateSnapshot = &pinned.snapshots[index]
	}
	pinned.Receipts = []Receipt{}
	if previous, err := decodeMachineEvidence(execution.PreviousEvidence, execution.Block.RequestDigest); err == nil {
		if previous.KubeSystemUID != "" && string(previous.KubeSystemUID) != pinned.KubeSystemUID {
			return lifecycle.Invocation{}, kubevirtHostChanged.Fail("the host cluster of "+request.Provider+" is not the one this VirtualMachine was realized on",
				hostRemedy(request))
		}
		pinned.Receipts = previous.Receipts
		pinned.TemplateCloneCompleted = pinned.TemplateSnapshot != nil && previous.TemplateSnapshot != nil &&
			*previous.TemplateSnapshot == *pinned.TemplateSnapshot &&
			ValidateMachinePresence(execution.PreviousEvidence, request, execution.Block.RequestDigest) == nil
	}
	encoded, err := json.Marshal(pinned)
	if err != nil {
		return lifecycle.Invocation{}, kubevirtEvidenceUnencodable.Fail("the KubeVirt machine's pinned host cannot be encoded", "")
	}
	deadline := machineDeadline
	if request.TemplateSnapshot != nil && operation != "destroy" {
		deadline += 2 * hostDeadline
	}
	refusals := map[string]error{}
	if operation == "apply" || operation == "observe" {
		refusals["machine-drifted"] = machineDriftRefusal(execution, request)
	}
	return lifecycle.Invocation{
		Implementation: MachineImplementation, Operation: operation, Variable: machineVariable,
		Canonical: canonical, Placement: request.Placement, Deadline: deadline, Refusals: refusals,
		TransportRefusals: []string{lifecycle.RefusalAdapterTransport},
		Values: map[string]string{"operation": execution.ApplyOperation, "block": execution.Block.ID,
			"registered": execution.ApplyRegistered, "pinned": string(encoded)},
	}, nil
}

// invoke lends the host's access and runs; only here is the host reached.
func (c MachineCapability) invoke(ctx context.Context, execution lifecycle.Execution, request MachineRequest, invocation lifecycle.Invocation) (lifecycle.RunResult, error) {
	materials, release, err := lentAccess(ctx, c.lender, &execution, request.HostCluster, request.KubeconfigRef, request.Namespace, request.Placement, invocation.Deadline)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	defer release()
	invocation.Materials = materials
	return c.runner.Run(ctx, lifecycle.RunFor(execution, invocation))
}

func hostRemedy(request MachineRequest) string {
	if request.HostCluster != "" {
		return "restore OpenShiftCluster/" + request.HostCluster + ", the host InfraProvider/" + request.Provider + " realized its Machines on, or destroy and apply again"
	}
	return "correct spec.kubevirt.kubeconfigRef of InfraProvider/" + request.Provider + " so it reaches the cluster the operation realized its Machines on"
}

// provedHost reads the provider proof this block depends on from the original
// apply's durable record: a holding proof of the provider it names.
func provedHost(records []lifecycle.BlockEvidence, provider string) (proof, error) {
	for _, record := range records {
		if record.Implementation != HostImplementation || record.Object != provider || record.Verb != reconciliation.Apply {
			continue
		}
		request, err := DecodeHostRequest(record.Block.Request)
		if err != nil {
			return proof{}, err
		}
		if err := ValidateHostPresence(record.Evidence, request, record.Block.RequestDigest); err != nil {
			return proof{}, err
		}
		evidence, _ := decodeHostEvidence(record.Evidence, record.Block.RequestDigest)
		return proof{KubeSystemUID: string(evidence.KubeSystemUID), Server: string(evidence.Server), StorageClass: string(evidence.StorageClass),
			snapshots: evidence.TemplateSnapshots}, nil
	}
	return proof{}, kubevirtProofUnrecorded.Fail("the proof of the host cluster of InfraProvider/"+provider+" is not recorded for this operation",
		"run the apply again so the provider's proof precedes its Machines")
}

// Quiescent proves the VirtualMachine is not running: only an instance the
// host reports absent or final is idle, and a host that does not answer
// leaves it unproved, never stopped.
func (c MachineCapability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	execution := probe.Execution()
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return lifecycle.Quiescence{}, err
	}
	stop := "bootwright machine stop --context " + execution.Context + " --name " + request.Identity.Object
	invocation, err := machineInvocation(execution, "observe", request)
	if err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "its VirtualMachineInstance could not be read: " + failureMessage(err), Stop: stop}, nil
	}
	host := "its host cluster"
	if request.HostCluster != "" {
		host += " " + request.HostCluster
	}
	result, err := c.invoke(ctx, execution, request, invocation)
	if err != nil {
		if ctx.Err() != nil {
			return lifecycle.Quiescence{}, ctx.Err()
		}
		return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "its VirtualMachineInstance could not be read through " + host + ": " + failureMessage(err),
			Stop: stop, Unanswered: hostMayAnswer(err)}, nil
	}
	evidence, err := decodeMachineEvidence(result.Evidence, execution.Block.RequestDigest)
	switch {
	case err != nil || !evidence.Answered:
		return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: host + " did not answer for its VirtualMachineInstance", Stop: stop, Unanswered: true}, nil
	case instanceRunning(evidence.Instance):
		return lifecycle.Quiescence{State: lifecycle.Live, Reason: "its VirtualMachineInstance is " + string(evidence.Instance), Stop: stop}, nil
	case evidence.Instance != "":
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its VirtualMachineInstance is " + string(evidence.Instance)}, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its VirtualMachineInstance is absent"}, nil
}

func instanceRunning(phase InstancePhase) bool {
	return phase != "" && phase != PhaseSucceeded && phase != PhaseFailed
}

func (MachineCapability) ClientTools(reconciliation.Block) []string {
	return substrate.ClientsOf(substrate.ArmKubeVirt)
}

func (MachineCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	request, err := DecodeMachineRequest(block.Request)
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), OnlineRemoval: err == nil && request.HostCluster != ""}.Of(lifecycle.Realizes, block.Object), err
}

func (MachineCapability) PowerContainer(block reconciliation.Block) (reconciliation.ObjectRef, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil || request.HostCluster == "" {
		return reconciliation.ObjectRef{}, err
	}
	return reconciliation.ObjectRef{Kind: clusterKind, Object: request.HostCluster}, nil
}

func (MachineCapability) Coverage(reconciliation.Block) string { return reconciliation.CoverageDeleted }

func (MachineCapability) DeletesMachine(reconciliation.Block) bool { return true }

func (MachineCapability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return secretClasses(request.Placement, request.KubeconfigRef), nil
}

func (MachineCapability) ProducedInputs(block reconciliation.Block) ([]lifecycle.ProducedInput, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostInputs(request.HostCluster), nil
}

func (MachineCapability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (MachineCapability) Claimed(catalog api.Catalog) []string {
	var claimed []string
	for _, provider := range providers(catalog) {
		for _, machine := range substrate.HostedMachines(catalog, provider.Name()) {
			claimed = append(claimed, machine.Identity())
		}
	}
	return claimed
}

// ProvedClaim claims the VirtualMachine by the server its proof reached, once
// its evidence proves it this block's, so two contexts of one controller store
// never realize it.
func (MachineCapability) ProvedClaim(contextName string, block reconciliation.Block, evidence json.RawMessage) (infrastructureservices.HostReservation, bool, error) {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return infrastructureservices.HostReservation{}, false, err
	}
	observed, err := decodeMachineEvidence(evidence, block.RequestDigest)
	if err != nil || !observed.Owned || observed.Absent {
		return infrastructureservices.HostReservation{}, false, nil
	}
	key, ok := ClaimKey(string(observed.Server), request.Namespace, request.Name)
	if !ok {
		return infrastructureservices.HostReservation{}, false, kubevirtMachineUnproved.Fail("the KubeVirt machine evidence names no server to claim its VirtualMachine by", "")
	}
	return infrastructureservices.HostReservation{Context: contextName, Kind: "substrate-machine", Service: request.Identity.Object, Keys: []string{key}}, true, nil
}

// ClaimKey names one VirtualMachine by its host's API server, written as its
// host and port, the port its scheme's default when the server names none.
func ClaimKey(server, namespace, name string) (string, bool) {
	parsed, err := url.Parse(server)
	if err != nil || !origin(server) {
		return "", false
	}
	host := parsed.Host
	if parsed.Port() == "" {
		host = parsed.Host + ":443"
	}
	return "kubevirt-vm:" + host + "/" + namespace + "/" + name, true
}

var (
	_ lifecycle.ProvingClaimer        = MachineCapability{}
	_ lifecycle.ProducedInputConsumer = MachineCapability{}
	_ lifecycle.ProducedInputConsumer = HostCapability{}
)

func (HostCapability) Hosts(reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{}, nil
}

func (MachineCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}, nil
}

func (HostCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeHostRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (MachineCapability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeMachineRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

// hostMayAnswer is whether a later reading may succeed: a defect, damaged records or input it would fail again.
func hostMayAnswer(err error) bool {
	reported := diagnostics.Of(err)
	return len(reported) == 0 || !slices.Contains([]diagnostics.Cause{diagnostics.CauseDefect, diagnostics.CauseRecords, diagnostics.CauseInput}, reported[0].Cause)
}

func failureMessage(err error) string {
	if reported := diagnostics.Of(err); len(reported) != 0 {
		return reported[0].Message
	}
	return err.Error()
}

func (HostCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (MachineCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
