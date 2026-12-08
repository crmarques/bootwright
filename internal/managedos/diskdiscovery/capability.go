package diskdiscovery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

type Capability struct {
	runner      Runner
	media       installation.MediaRecords
	identities  installation.Identities
	protections []DiskProtections
	refinements []DiscoveryRefinement
	nonce       func() (string, error)
}

func New(runner Runner) Capability { return Capability{runner: runner} }
func (c Capability) WithMedia(reader installation.MediaRecords) Capability {
	c.media = reader
	return c
}
func (c Capability) WithIdentities(reader installation.Identities) Capability {
	c.identities = reader
	return c
}
func (c Capability) WithProtections(readers ...DiskProtections) Capability {
	c.protections = slices.Clone(readers)
	return c
}
func (c Capability) WithRefinements(owners ...DiscoveryRefinement) Capability {
	c.refinements = slices.Clone(owners)
	return c
}

func (c Capability) WithNonces(source func() (string, error)) Capability {
	c.nonce = source
	return c
}

type DiscoveryEvidence struct {
	BootStartedAt int64           `json:"bootStartedAt,omitempty"`
	Cleaned       bool            `json:"cleaned"`
	Completed     bool            `json:"completed"`
	Report        json.RawMessage `json:"report,omitempty"`
	Request       string          `json:"request"`
	Version       string          `json:"version"`
}

func discoveryMachine(m api.Object) bool {
	return substrate.MachineDiscoveryPolicy(m).Present()
}

type requestDerivation func(api.Catalog, api.Object, lifecycle.PlanInput, map[string]installation.MediaRecord) (DiscoveryRequest, installation.Requirements, error)

type plannedRequest struct {
	machine api.Object
	derive  requestDerivation
}

func (c Capability) requests(ctx context.Context, input lifecycle.PlanInput, includeAgent bool) ([]DiscoveryRequest, []installation.Requirements, error) {
	if input.State == nil {
		return nil, nil, discoveryUnconfigured.Fail("disk discovery requires compiled state", "")
	}
	catalog := input.State.Effective()
	targeted := func(m api.Object) bool {
		return input.Preparation == nil || slices.Contains(input.Preparation.Targets, m.Name())
	}
	var planned []plannedRequest
	for _, m := range installation.InstalledMachines(catalog) {
		if discoveryMachine(m) && targeted(m) {
			planned = append(planned, plannedRequest{machine: m, derive: discoveryRequest})
		}
	}
	for _, m := range catalog.OfKind(api.Machine) {
		if !agentInventoryMachine(m) {
			continue
		}
		if input.Preparation != nil {
			if targeted(m) {
				planned = append(planned, plannedRequest{machine: m, derive: agentInventoryRequest})
			}
			continue
		}
		if !includeAgent {
			continue
		}
		inventoried, err := ownsAgentInventory(ctx, input, m.Name())
		if err != nil {
			return nil, nil, err
		}
		if inventoried {
			planned = append(planned, plannedRequest{machine: m, derive: agentInventoryRequest})
		}
		protected, err := c.protectedClaims(catalog, m)
		if err != nil || len(protected) != 0 {
			return nil, nil, discoveryUnsupported.Fail("Machine/"+m.Name()+" has declared storage that Linux Agent preflight cannot certify as safe to write", "use the normal Agent disk proof or a Machine with no protected storage")
		}
		planned = append(planned, plannedRequest{machine: m, derive: agentRequest})
	}
	if len(planned) == 0 {
		return nil, nil, nil
	}
	if c.media == nil {
		return nil, nil, discoveryUnconfigured.Fail("disk discovery has no media reader", "")
	}
	records, err := c.media.MediaRecords(ctx)
	if err != nil {
		return nil, nil, err
	}
	var requests []DiscoveryRequest
	var requirements []installation.Requirements
	for _, p := range planned {
		r, needs, err := p.derive(catalog, p.machine, input, records)
		if err != nil {
			return nil, nil, err
		}
		requests = append(requests, r)
		requirements = append(requirements, needs)
	}
	return requests, requirements, nil
}

func ownsAgentInventory(ctx context.Context, input lifecycle.PlanInput, name string) (bool, error) {
	if input.AppliedEvidence == nil {
		return false, nil
	}
	owned, err := input.AppliedEvidence(ctx, installation.Kind, name)
	return slices.ContainsFunc(owned, func(record lifecycle.BlockEvidence) bool {
		return record.Implementation == DiscoveryImplementation && record.Block.ID == InventoryBlockID(name)
	}), err
}

func agentInventory(r DiscoveryRequest) bool {
	return r.Agent == nil && r.Identity.Block == InventoryBlockID(r.Identity.Object)
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	requests, requirements, err := c.requests(ctx, input, true)
	if err != nil {
		return plan, err
	}
	var media []string
	for index, r := range requests {
		if input.Preparation != nil {
			if _, _, err := c.completedInventory(ctx, input, r); err != nil {
				return plan, err
			}
		}
		wire, err := r.Canonical()
		if err != nil {
			return plan, err
		}
		dependencies := installation.RequiredObjects(requirements[index])
		dependencies[0].Family = substrate.MachineFamily
		stage := reconciliation.StageMachines
		if r.Agent != nil {
			stage = reconciliation.StageClusters
			dependencies = append(dependencies, reconciliation.ObjectRef{Kind: string(api.OpenShiftCluster), Object: r.Agent.Cluster, Family: "cluster-media"})
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: r.Identity.Block, Kind: installation.Kind, Object: r.Identity.Object, Family: installation.DiscoveryFamily, Implementation: DiscoveryImplementation, ContentDigest: DiscoveryContentDigest(), Stage: stage, Request: wire,
			Description: discoveryDescription(r),
			Groups:      discoveryGroups(r.Identity.Object, input.Verb == reconciliation.Destroy),
			Impacts:     discoveryImpacts(r),
			Requires:    dependencies, Exclusive: []string{infrastructureservices.ControllerMediaReservationKey(r.Controller.Endpoint).String(), infrastructureservices.ControllerReservationKey(r.Controller.Endpoint).String()}})
		if r.Agent != nil && input.Verb == reconciliation.Apply {
			plan.Definitions[len(plan.Definitions)-1].ProofWindow = &reconciliation.ProofWindow{LifetimeSeconds: AgentProofLifetimeSeconds,
				Consumer: reconciliation.ObjectRef{Kind: string(api.OpenShiftCluster), Object: r.Agent.Cluster, Family: agentInstallFamily}}
		}
		if r.Controller.VirtualMedia.EnableVerification {
			plan.Definitions[len(plan.Definitions)-1].Impacts = append(plan.Definitions[len(plan.Definitions)-1].Impacts,
				"enable-bmc-media-verification "+r.Identity.Object+" (BMC-wide; retained)")
		}
		if r.Controller.VirtualMedia.Trust == substrate.TrustDisableVerification {
			plan.Definitions[len(plan.Definitions)-1].Impacts = append(plan.Definitions[len(plan.Definitions)-1].Impacts,
				"fetch-private-media-without-certificate-verification "+r.Identity.Object)
			if r.Controller.VirtualMedia.RestoreVerification {
				plan.Definitions[len(plan.Definitions)-1].Impacts = append(plan.Definitions[len(plan.Definitions)-1].Impacts,
					"restore-bmc-media-verification-after-boot "+r.Identity.Object)
			}
		}
		if input.Verb == reconciliation.Destroy {
			last := &plan.Definitions[len(plan.Definitions)-1]
			removal, err := c.Removal(ctx, reconciliation.Block{BlockDefinition: *last})
			if err != nil {
				return plan, err
			}
			last.Description, last.Impacts = removal.Description, removal.Impacts
		}
		plan.Secrets = append(plan.Secrets, r.SecretReferences()...)
		if r.Agent == nil {
			plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{
				Context: input.Context.Name, Kind: installation.DiscoveryFamily, Service: r.Identity.Object, ObjectKind: installation.Kind,
				Keys: []string{infrastructureservices.ControllerMediaReservationKey(r.Controller.Endpoint).String()},
			})
		}
		media = append(media, r.BootMedia.Name)
	}
	if claim, ok := installation.MediaReservation(input.Context.Name, media); ok {
		plan.Reservations = append(plan.Reservations, claim)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func discoveryDescription(r DiscoveryRequest) string {
	if r.Agent != nil {
		return "prove the single Linux-visible root of " + r.Identity.Object + " before installing " + r.Agent.Cluster + ", then power off"
	}
	if r.Inventory == InventoryAutomatic {
		return "read the BMC drive inventory of " + r.Identity.Object + ", or inventory its Linux-visible disks in RAM when the BMC cannot answer, then power off"
	}
	return "inventory Linux-visible disks of " + r.Identity.Object + " in RAM, then power off"
}

func discoveryImpacts(r DiscoveryRequest) []string {
	impacts := []string{"boot-readonly-disk-inventory " + r.Identity.Object, "power-off " + r.Identity.Object}
	if r.Inventory == InventoryAutomatic {
		impacts = []string{"read-bmc-drive-inventory " + r.Identity.Object, "boot-readonly-disk-inventory " + r.Identity.Object + " (only when the BMC inventory is incomplete)", "power-off " + r.Identity.Object + " (only after that boot)"}
	}
	return impacts
}

func (c Capability) Claimed(catalog api.Catalog) []string {
	var names []string
	for _, m := range installation.InstalledMachines(catalog) {
		if discoveryMachine(m) {
			names = append(names, m.Name())
		}
	}
	return names
}
func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeDiscoveryRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	r, err := DecodeDiscoveryRequest(block.Request)
	return r.SecretReferences(), err
}

// Roots validates historical proof without live probing or substituting reports.
func (c Capability) Roots(ctx context.Context, input lifecycle.PlanInput) (map[string]diskselection.Proof, []string, error) {
	requests, _, err := c.requests(ctx, input, false)
	if err != nil {
		return nil, nil, err
	}
	proofs := map[string]diskselection.Proof{}
	var pending []string
	for _, r := range requests {
		if r.Agent != nil || agentInventory(r) {
			continue
		}
		report, found, err := c.completedInventory(ctx, input, r)
		if err != nil {
			return nil, nil, err
		}
		if !found && slices.Contains(input.Pendable, r.Identity.Object) {
			pending = append(pending, r.Identity.Object)
			continue
		}
		if !found {
			return nil, nil, discoveryInventoryMissing.Fail("Machine/"+r.Identity.Object+" has no completed disk discovery for the current policy and media", "run bootwright apply --context "+input.Context.Name+" to prepare inventory, or bootwright machine discover --context "+input.Context.Name+" --name "+r.Identity.Object+" --stage controller")
		}
		m, _ := input.State.Effective().Find(api.Machine, r.Identity.Object)
		policy, err := diskselection.PolicyFromValue(substrate.MachineDiscoveryPolicy(m))
		if err != nil {
			return nil, nil, err
		}
		protected, err := c.protectedClaims(input.State.Effective(), m)
		if err != nil {
			return nil, nil, refusal("api.invariant", err.Error(), "select stable explicit Ceph data, DB and WAL paths from the recorded inventory")
		}
		proof, err := diskselection.Prove(report, report.Binding, policy, protected)
		if err != nil {
			inspect := "bootwright machine inventory --context " + input.Context.Name + " --name " + r.Identity.Object
			remedy := "run " + inspect + ", refine spec.hardware.rootDisk.discover.match and update the context before planning again"
			var unresolved *diskselection.ProtectedDiskUnresolved
			if errors.As(err, &unresolved) {
				remedy = "run " + inspect + " and correct the Ceph data, DB or WAL device path and any corresponding spec.hardware.dataDisks identity and exact size, then update the context before planning again"
			}
			if report.Source == diskselection.SourceBMC {
				remedy += ". If the BMC report omits needed facts, set spec.hardware.rootDisk.discover.inventory to boot after removing the current lifecycle ownership with destroy"
			}
			return nil, nil, discoveryRootUnprovable.Fail("Machine/"+r.Identity.Object+": "+err.Error(), remedy)
		}
		proofs[r.Identity.Object] = proof
	}
	return proofs, pending, nil
}

func (c Capability) completedInventory(ctx context.Context, input lifecycle.PlanInput, r DiscoveryRequest) (diskselection.Report, bool, error) {
	var inventory diskselection.Report
	if input.AppliedEvidence == nil {
		return inventory, false, nil
	}
	owned, err := input.AppliedEvidence(ctx, installation.Kind, r.Identity.Object)
	if err != nil {
		return inventory, false, err
	}
	wire, err := r.Canonical()
	if err != nil {
		return inventory, false, err
	}
	digest, err := reconciliation.RequestDigest(reconciliation.BlockDefinition{Kind: installation.Kind, Object: r.Identity.Object, Implementation: DiscoveryImplementation, ContentDigest: DiscoveryContentDigest(), Request: wire})
	if err != nil {
		return inventory, false, err
	}
	var found, stale bool
	for _, record := range owned {
		if record.Implementation != DiscoveryImplementation || record.Verb != reconciliation.Apply || record.State != reconciliation.BlockDone {
			continue
		}
		if record.Block.RequestDigest != digest {
			stale = true
			continue
		}
		e, report, err := discoveryEvidence(record.Evidence, digest)
		if err != nil {
			return inventory, false, err
		}
		if !e.Completed || !e.Cleaned || c.identities == nil {
			return inventory, false, nil
		}
		if r.Inventory == InventoryBoot && report.Source != diskselection.SourceLinux {
			return inventory, false, discoveryRecordsMismatch.Fail("a BMC disk inventory answers a discovery that declares a boot inventory", "retain the recorded inventory and resolve its ownership before preparing another")
		}
		expected := report.Binding
		expected.Context, expected.Incarnation, expected.Machine = input.Context.Name, input.Context.Incarnation, r.Identity.Object
		expected.RequestDigest, expected.MediaSHA256, expected.ToolDigest = digest, r.BootMedia.SHA256, DiscoveryContentDigest()
		expected.Operation = record.Operation
		pin, pinned, err := c.identities.PinnedIdentity(r.Identity.Object, owned)
		if err != nil {
			return inventory, false, err
		}
		if !pinned {
			return inventory, false, nil
		}
		expected.UUID = strings.ToLower(strings.TrimSpace(pin.UUID))
		expected.MACs = discoveryMACs(r)
		if expected.Validate() != nil || report.Validate() != nil || !reflect.DeepEqual(report.Binding, expected) {
			return inventory, false, discoveryRecordsMismatch.Fail("the recorded disk inventory does not match its original machine and execution", "retain the original inventory and resolve its ownership before preparing another")
		}
		if found {
			return inventory, false, discoveryRecordsConflict.Fail("disk discovery has multiple owned proofs", "")
		}
		inventory, found = report, true
	}
	if stale && !found {
		return inventory, false, discoveryInventoryStale.Fail("Machine/"+r.Identity.Object+" has a completed inventory from a different discovery request", "declare the recorded discovery settings again, or review bootwright destroy --dry-run --context "+input.Context.Name+" and remove the context's current lifecycle ownership before discovering again")
	}
	return inventory, found, nil
}

func discoveryMACs(r DiscoveryRequest) []string {
	var out []string
	for _, nic := range r.Interfaces {
		out = append(out, strings.ToLower(nic.MACAddress))
	}
	slices.Sort(out)
	return out
}

func discoveryEvidence(data json.RawMessage, digest string) (DiscoveryEvidence, diskselection.Report, error) {
	e, err := reconciliation.DecodeEvidence[DiscoveryEvidence](data, diskselection.MaxReportBytes+4096, "disk discovery")
	if err != nil {
		return e, diskselection.Report{}, err
	}
	if e.Version != DiscoveryVersion || e.Request != digest {
		return e, diskselection.Report{}, discoveryEvidenceMismatch.Fail("disk discovery evidence names another contract or request", "")
	}
	if len(e.Report) == 0 {
		return e, diskselection.Report{}, nil
	}
	r, err := diskselection.DecodeReport(e.Report)
	return e, r, err
}

func (c Capability) binding(ctx context.Context, e lifecycle.Execution, r DiscoveryRequest, create bool) (diskselection.Binding, error) {
	if c.identities == nil {
		return diskselection.Binding{}, discoveryUnconfigured.Fail("disk discovery has no hardware identity reader", "")
	}
	proofs := e.ApplyProved
	if len(proofs) == 0 {
		proofs = e.Proved
	}
	pin, found, err := c.identities.PinnedIdentity(r.Identity.Object, proofs)
	if err != nil {
		return diskselection.Binding{}, err
	}
	if !found || pin.UUID == "" {
		return diskselection.Binding{}, discoveryRecordsMissing.Fail("disk discovery has no original physical identity proof", "")
	}
	b := diskselection.Binding{Context: e.Context, Incarnation: e.Incarnation, Machine: r.Identity.Object, Operation: e.ApplyOperation, RequestDigest: e.Block.RequestDigest, MediaSHA256: r.BootMedia.SHA256, ToolDigest: DiscoveryContentDigest(), UUID: strings.ToLower(strings.TrimSpace(pin.UUID)), MACs: discoveryMACs(r)}
	for _, raw := range e.ApplyPreparations {
		previous, err := reconciliation.DecodeEvidence[diskselection.Binding](raw, 4096, "disk inventory attempt")
		if err != nil {
			return b, err
		}
		b.Attempt, b.Nonce = previous.Attempt, previous.Nonce
		if previous.Validate() != nil || !reflect.DeepEqual(b, previous) {
			return b, discoveryRecordsMismatch.Fail("disk inventory attempt belongs to another request or machine", "")
		}
		return previous, nil
	}
	if !create || e.Prepare == nil {
		return b, discoveryUnconfigured.Fail("disk discovery has no durable attempt preparation", "")
	}
	if c.nonce == nil {
		return b, discoveryUnconfigured.Fail("disk discovery has no cryptographic nonce source", "")
	}
	b.Nonce, err = c.nonce()
	if err != nil {
		return b, err
	}
	b.Attempt = fmt.Sprintf("attempt-%06d", e.Attempt)
	if err := b.Validate(); err != nil {
		return b, err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return b, err
	}
	return b, e.Prepare(ctx, raw)
}

func (c Capability) invoke(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.RunResult, DiscoveryRequest, diskselection.Binding, error) {
	r, err := DecodeDiscoveryRequest(e.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, r, diskselection.Binding{}, err
	}
	b, err := c.binding(ctx, e, r, operation == "apply")
	if err != nil {
		return lifecycle.RunResult{}, r, b, err
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, r, b, discoveryUnconfigured.Fail("disk discovery has no runner", "")
	}
	raw, _ := json.Marshal(b)
	port := r.MachinePort
	if port.UserVariable == "" || port.PasswordVariable == "" {
		return lifecycle.RunResult{}, r, b, discoveryRequestInvalid.Fail("the frozen machine port names no controller account material", "")
	}
	files := []lifecycle.MaterialFile{
		{Name: "bmc-user", Part: secrets.UsernamePart, Secret: r.Controller.CredentialsRef, Variable: port.UserVariable},
		{Name: "bmc-password", Part: secrets.PasswordPart, Secret: r.Controller.CredentialsRef, Variable: port.PasswordVariable},
		{Name: "artifact-ca", Part: secrets.CertificatePart, Secret: r.Private.CertificateRef, Variable: "artifactCertificate"},
	}
	if port.CAVariable != "" {
		files = append(files, lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: r.Controller.TrustBundleRef, Variable: port.CAVariable})
	}
	wire, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, r, b, err
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(e, lifecycle.Invocation{Implementation: DiscoveryImplementation, Operation: operation, Variable: discoveryVariable, Canonical: wire, Placement: r.Placement, Materials: files, Values: map[string]string{"bindingBase64": base64.StdEncoding.EncodeToString(raw)}, Deadline: time.Duration(r.DeadlineSeconds)*time.Second + time.Hour}))
	return result, r, b, err
}

func (c Capability) run(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.RunResult, error) {
	result, r, b, err := c.invoke(ctx, e, operation)
	if err != nil {
		return result, err
	}
	proof, report, err := discoveryEvidence(result.Evidence, e.Block.RequestDigest)
	if err != nil {
		return result, err
	}
	if proof.Completed && (!proof.Cleaned || report.Validate() != nil || !reflect.DeepEqual(report.Binding, b) ||
		(r.Agent != nil && (proof.BootStartedAt <= 0 || report.Source != diskselection.SourceLinux))) {
		return result, discoveryIncomplete.Fail("disk discovery did not prove this attempt and its cleanup", "")
	}
	return result, nil
}

func (c Capability) observed(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, DiscoveryEvidence, bool, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	result, r, b, err := c.invoke(ctx, e, "observe")
	if err != nil {
		return unknown, DiscoveryEvidence{}, false, err
	}
	unknown.Evidence = result.Evidence
	if cause := evidenceCause(r, e.Block.RequestDigest, result.Evidence); cause != nil {
		if cause.Kind == lifecycle.UnknownUndecodable {
			unknown.Unknown = cause
		}
		return unknown, DiscoveryEvidence{}, false, nil
	}
	proof, report, _ := discoveryEvidence(result.Evidence, e.Block.RequestDigest)
	if proof.Completed && !reflect.DeepEqual(report.Binding, b) {
		return unknown, proof, false, discoveryIncomplete.Fail("disk discovery did not prove this attempt and its cleanup", "")
	}
	return unknown, proof, true, nil
}

func (c Capability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	r, err := c.run(ctx, e, "apply")
	if err != nil {
		return lifecycle.Result{}, err
	}
	proof, _, err := discoveryEvidence(r.Evidence, e.Block.RequestDigest)
	if err != nil || !proof.Completed || !proof.Cleaned {
		return lifecycle.Result{}, discoveryIncomplete.Fail("disk discovery did not complete inventory and cleanup", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: r.Evidence}, nil
}
func (c Capability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	observation, proof, proved, err := c.observed(ctx, e)
	if err != nil || !proved {
		return observation, err
	}
	observation.Effect = reconciliation.EffectPartial
	if proof.Completed && proof.Cleaned {
		observation.Effect = reconciliation.EffectCompleted
	}
	return observation, nil
}
func (c Capability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	// Completed discovery must never power off an OS installed later.
	if completedDiscovery(e.Block, e.PreviousEvidence) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: e.PreviousEvidence}, nil
	}
	if err := frozenCompletion(e.Block); err != nil {
		return lifecycle.Result{}, err
	}
	r, err := c.run(ctx, e, "destroy")
	if err != nil {
		return lifecycle.Result{}, err
	}
	proof, _, err := discoveryEvidence(r.Evidence, e.Block.RequestDigest)
	if err != nil || !proof.Cleaned {
		return lifecycle.Result{}, discoveryIncomplete.Fail("disk discovery cleanup is incomplete", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: r.Evidence}, nil
}
func (c Capability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	if completedDiscovery(e.Block, e.PreviousEvidence) {
		return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: e.PreviousEvidence}, nil
	}
	if err := frozenCompletion(e.Block); err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	observation, proof, proved, err := c.observed(ctx, e)
	if err != nil || !proved {
		return observation, err
	}
	if proof.Cleaned {
		observation.Effect = reconciliation.EffectCompleted
		return observation, nil
	}
	// A valid unfinished observation proves owned custody or a pristine
	// external boundary. Cleanup must be allowed before inventory completes.
	observation.Effect = reconciliation.EffectPartial
	return observation, nil
}

func completedDiscovery(block reconciliation.Block, evidence json.RawMessage) bool {
	r, err := DecodeDiscoveryRequest(block.Request)
	if err != nil || evidenceCause(r, block.RequestDigest, evidence) != nil {
		return false
	}
	proof, _, err := discoveryEvidence(evidence, block.RequestDigest)
	return err == nil && proof.Completed && proof.Cleaned
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	proof, report, err := discoveryEvidence(data, block.RequestDigest)
	settled := proof.Cleaned && (verb == reconciliation.Destroy || proof.Completed)
	if err != nil || !settled || proof.Completed && report.Validate() != nil {
		return discoveryEvidenceMismatch.Fail("the disk discovery evidence of "+block.Object+" does not match its request", "")
	}
	return nil
}

func frozenCompletion(block reconciliation.Block) error {
	if !lifecycle.RecordedNoAction(block) {
		return nil
	}
	return discoveryRecordsMismatch.Fail("the removal plan froze that the discovery boot of "+block.Object+" completed and cleaned up, and its apply evidence no longer proves it", "")
}

func (Capability) RecordedShape(block reconciliation.Block, records lifecycle.RemovalRecords) (reconciliation.Recorded, error) {
	settled := records.State != reconciliation.BlockRunning && records.State != reconciliation.BlockUnknown
	if !settled || !completedDiscovery(block, records.Previous) {
		return reconciliation.Recorded{}, nil
	}
	r, err := DecodeDiscoveryRequest(block.Request)
	if err != nil {
		return reconciliation.Recorded{}, err
	}
	return reconciliation.Recorded{Answer: reconciliation.RecordedNoAction, Absent: []string{discoveryMedia(r.Identity.Object).Effect.Key()}}, nil
}

func (Capability) ShapedRemoval(ctx context.Context, b reconciliation.Block, recorded reconciliation.Recorded) (lifecycle.Removal, error) {
	r, err := DecodeDiscoveryRequest(b.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	if recorded.Answer != reconciliation.RecordedNoAction {
		return lifecycle.Removal{}, discoveryRecordsMismatch.Fail("the removal plan froze the recorded answer "+recorded.Answer+" for the discovery boot of "+r.Identity.Object+", which a discovery never answers", "")
	}
	media := discoveryMedia(r.Identity.Object)
	media.Effect.Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionAbsent}
	return lifecycle.Removal{Reads: false, Description: "remove nothing of the completed discovery boot of " + r.Identity.Object, ReplaySafe: true,
		Effects: discoveryEffects(r, media)}, ctx.Err()
}

func discoveryEffects(r DiscoveryRequest, media lifecycle.Undoing) []reconciliation.LocatedEffect {
	trust := r.Controller.VirtualMedia
	effects := append([]reconciliation.LocatedEffect{inventoryEffect(r.Identity.Object), media.Effect}, substrate.KeptMediaTrust(r.Identity.Object, trust.Trust, trust.EnableVerification, trust.RemoveCertificate)...)
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return effects
}

func inventoryEffect(machine string) reconciliation.LocatedEffect {
	return reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, "the recorded disk inventory of "+machine, reconciliation.RetainedOutlivesContext)
}

func discoveryMedia(machine string) lifecycle.Undoing {
	return lifecycle.Undoing{Effect: reconciliation.RemovedEffect(reconciliation.EffectConfiguration, reconciliation.LocationMachine+"/"+machine+"/"+reconciliation.MachineBMC, "an unfinished discovery boot's media on "+machine),
		Impact: "cleanup-owned-discovery-media " + machine}
}

func (c Capability) RereadRefusal(block reconciliation.Block, records lifecycle.RemovalRecords) string {
	if shape, err := c.RecordedShape(block, records); records.State == reconciliation.BlockPending && len(records.Previous) == 0 || err == nil && shape.Answer == reconciliation.RecordedNoAction {
		return ""
	}
	return "its apply recorded no completed, cleaned-up disk inventory under its frozen request"
}

func (c Capability) Removal(ctx context.Context, b reconciliation.Block) (lifecycle.Removal, error) {
	r, err := DecodeDiscoveryRequest(b.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	media := discoveryMedia(r.Identity.Object)
	return lifecycle.Removal{Reads: true, Description: "remove only an unfinished discovery boot of " + r.Identity.Object + " and retain its disk inventory", Impacts: lifecycle.UndoneImpacts([]lifecycle.Undoing{media}, nil), Groups: discoveryRemovalGroups(b.Groups), ReplaySafe: true,
		Effects: discoveryEffects(r, media)}, ctx.Err()
}
func (Capability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "discovery cleanup independently proves its own temporary boot and never stops a later installed OS"}, ctx.Err()
}
func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	r, err := DecodeDiscoveryRequest(block.Request)
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), Hosts: lifecycle.LinkHosts(lifecycle.RunsOn, []string{r.Identity.Object}), Bound: true, PreStopRemoval: true}.Of(lifecycle.Prepares, block.Object), err
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	r, err := DecodeDiscoveryRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return r.Placement.SecretClasses().Add(secrets.AccessCredential, r.Controller.CredentialsRef).
		Add(secrets.TrustAnchor, r.Controller.TrustBundleRef, r.Private.CertificateRef), nil
}

func (c Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	facts, err := c.Facts(block)
	if err != nil {
		return nil, err
	}
	machines := facts.Machines(lifecycle.RunsOn)
	uses := make([]capability.HostUse, 0, len(machines))
	for _, machine := range machines {
		uses = append(uses, capability.HostUse{Machine: machine, Use: capability.Boot})
	}
	return uses, nil
}

func (Capability) HostInventory(catalog api.Catalog, machine string) []reconciliation.ObjectRef {
	for _, m := range installation.InstalledMachines(catalog) {
		if m.Name() == machine && discoveryMachine(m) {
			return []reconciliation.ObjectRef{{Kind: installation.Kind, Object: machine, Family: installation.DiscoveryFamily}}
		}
	}
	return nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
