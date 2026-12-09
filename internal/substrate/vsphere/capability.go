package vsphere

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

type MachineCapability struct{ runner Runner }

func NewMachine(runner Runner) MachineCapability { return MachineCapability{runner: runner} }

func actions(verb reconciliation.Verb, r Request) lifecycle.Removal {
	steps := [][2]string{{"create-machine", "create the powered-off VM and its VMDKs"}, {"verify-machine", "verify VM identity, hardware and disk ownership"}}
	description := "create the vSphere VM " + r.Name + " in " + r.Folder
	impact := "create-virtual-machine "
	if verb == reconciliation.Destroy {
		steps = [][2]string{{"remove-machine", "unregister the stopped VM and remove its recorded VMDKs"}, {"verify-absent", "verify the VM and recorded VMDKs are absent"}}
		description = "unregister the stopped vSphere VM " + r.Name + " and remove its recorded VMDKs while retaining its VM configuration, NVRAM and logs"
		impact = "unregister-virtual-machine "
	}
	impacts := []string{impact + r.Folder + "/" + r.Name}
	var undoings []lifecycle.Undoing
	if verb == reconciliation.Destroy {
		undoings = removalUndoings(r)
		impacts = append(impacts, append(lifecycle.UndoneImpacts(undoings, nil), "retain-vm-home "+r.Name)...)
	}
	slices.Sort(impacts)
	removal := lifecycle.Removal{Reads: true, Description: description, Impacts: impacts, Groups: lifecycle.StepGroups(steps, []string{r.Identity.Object})}
	if verb == reconciliation.Destroy {
		removal.Effects = lifecycle.UndoneEffects(undoings)
		slices.SortFunc(removal.Effects, reconciliation.CompareEffects)
	}
	return removal
}

func removalUndoings(r Request) []lifecycle.Undoing {
	provider := reconciliation.LocationProvider + "/" + r.Provider
	recorded := []string{"root"}
	for _, disk := range r.DataDisks {
		recorded = append(recorded, disk.Name)
	}
	late := "the disks attached to " + r.Name + " beyond its recorded disks " + strings.Join(recorded, ", ")
	if len(late) > 200 {
		late = "the disks attached to " + r.Name + " beyond its recorded root and data disks"
	}
	return []lifecycle.Undoing{
		{Effect: reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.RootOf(r.Identity.Object), "the vSphere VM "+r.Name+" and its recorded VMDKs"), Impact: "remove-recorded-vmdks " + r.Name},
		{Effect: reconciliation.RemovedEffect(reconciliation.EffectRegenerable, provider, "the installer ISO staged for "+r.Name), Impact: "remove-staged-media " + r.Name},
		{Effect: reconciliation.RemovedEffect(reconciliation.EffectConfiguration, reconciliation.RootOf(r.Identity.Object), "the guestinfo seed of "+r.Name), Impact: "clear-guestinfo-seed " + r.Name},
		{Effect: reconciliation.RetainedEffect(reconciliation.EffectConfiguration, provider, "the VM home of "+r.Name+" with its configuration, NVRAM and logs", reconciliation.RetainedOutlivesContext)},
		{Effect: reconciliation.RetainedEffect(reconciliation.EffectData, provider, late, reconciliation.RetainedOutlivesContext)},
	}
}

func (c MachineCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, invalid("no compiled state for vSphere Machine planning", "compile the selected environment")
	}
	requests, err := Requests(input.State.Effective(), input.Controller, input.Context.Name, input.Context.OwnershipID)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	for _, r := range requests {
		if input.Preparation != nil && !slices.Contains(input.Preparation.Targets, r.Identity.Object) {
			continue
		}
		data, err := r.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		a := actions(input.Verb, r)
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: r.Identity.Block, Kind: Kind, Object: r.Identity.Object, Family: substrate.MachineFamily, Implementation: Implementation, ContentDigest: ContentDigest(), Request: data, Stage: reconciliation.StageMachines,
			Description: a.Description, Groups: a.Groups, Impacts: a.Impacts})
		plan.Secrets = append(plan.Secrets, r.SecretReferences()...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c MachineCapability) Removal(ctx context.Context, b reconciliation.Block) (lifecycle.Removal, error) {
	r, err := DecodeRequest(b.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return actions(reconciliation.Destroy, r), nil
}

func (MachineCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}.Of(lifecycle.Realizes, block.Object), nil
}

func (MachineCapability) DeletesMachine(reconciliation.Block) bool { return true }

func (MachineCapability) Coverage(reconciliation.Block) string { return reconciliation.CoverageDeleted }

func (c MachineCapability) prepare(ctx context.Context, e lifecycle.Execution) (Request, error) {
	if err := ctx.Err(); err != nil {
		return Request{}, err
	}
	if c.runner == nil {
		return Request{}, invalid("vSphere Machine adapter is unavailable", "configure the Machine runner")
	}
	r, err := DecodeRequest(e.Block.Request)
	if err != nil {
		return Request{}, err
	}
	if r.Identity.Context != e.Context || r.Identity.Block != e.Block.ID || r.Identity.Object != e.Block.Object || !r.TLSVerify ||
		!reconciliation.ValidContextOwnershipID(r.Identity.OwnershipID) ||
		r.Owner != substrate.VSphereOwner(r.Identity.Context, r.Identity.Object, r.Identity.OwnershipID) {
		return Request{}, invalid("the frozen VM request does not belong to this context and block", "report the message as a defect")
	}
	return r, nil
}

func materialsOf(r Request) []lifecycle.MaterialFile {
	materials := []lifecycle.MaterialFile{
		{Name: "vcenter-user", Secret: r.CredentialsRef, Part: secrets.UsernamePart, Variable: "controllerUser"},
		{Name: "vcenter-password", Secret: r.CredentialsRef, Part: secrets.PasswordPart, Variable: "controllerPassword"},
	}
	if r.TrustBundleRef != "" {
		materials = append(materials, lifecycle.MaterialFile{Name: "vcenter-ca", Secret: r.TrustBundleRef, Part: secrets.CertificatePart, Variable: "controllerCA"})
	}
	return materials
}

func (c MachineCapability) run(ctx context.Context, e lifecycle.Execution, operation string, r Request) (lifecycle.RunResult, error) {
	if e.ApplyOperation == "" || operation != "observe" && e.ApplyRegistered == "" {
		return lifecycle.RunResult{}, refused.Fail("the original VM creation operation is unavailable", "")
	}
	data, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	materials := materialsOf(r)
	intents, err := recordedIntents(e.ApplyPreparations, r, e.ApplyOperation)
	if err != nil {
		return lifecycle.RunResult{}, beforeRun(err)
	}
	values := map[string]string{"pinned": "{}", "operation": e.ApplyOperation, "registered": e.ApplyRegistered, "block": e.Block.ID, "intents": string(mustMarshal(intents))}
	var held Evidence
	if len(e.PreviousEvidence) > 0 && string(e.PreviousEvidence) != "null" {
		held, err = decode(e.PreviousEvidence, e.Block.RequestDigest)
		if err != nil {
			return lifecycle.RunResult{}, beforeRun(err)
		}
		if held.Absent {
			if err := validateAbsence(e.PreviousEvidence, e.Block.RequestDigest); err != nil {
				return lifecycle.RunResult{}, beforeRun(err)
			}
		} else if err := validateOwned(e.PreviousEvidence, r, e.Block.RequestDigest, held.phase()); err != nil {
			return lifecycle.RunResult{}, beforeRun(err)
		}
		if held.Owned && held.Owner != r.Owner+":"+e.ApplyOperation {
			return lifecycle.RunResult{}, refused.Fail("the VM receipt belongs to another operation", "")
		}
		values["pinned"] = string(e.PreviousEvidence)
	}
	if operation == "apply" && held.Retiring {
		return lifecycle.RunResult{}, refused.Fail("the VM has already started retiring its recorded disks", "continue the original destroy operation")
	}
	if operation == "destroy" && !held.Owned {
		return lifecycle.RunResult{}, refused.Fail("removal has no recorded owned VM and VMDK set", "repeat the destroy, which first reads the VM vCenter holds for this Machine")
	}
	invocation := lifecycle.Invocation{Implementation: Implementation, Operation: operation, Variable: "bootwright_substrate_vsphere", Canonical: data, Placement: r.Placement, Materials: materials, Values: values,
		TransportRefusals: []string{lifecycle.RefusalAdapterTransport}, Deadline: r.Bound().Deadline(), Grace: r.Termination.Grace(),
		Refusals: map[string]error{"in-flight": inFlight.Fail("a creation of VM "+r.Name+" begun since its apply recorded its intent has not ended in vCenter", ""),
			"creation-unrecorded": unrecorded.Fail("vCenter no longer holds the creation event of VM "+r.Name, "review VM "+r.Name+" in vCenter, remove or rename it there, then repeat the operation"),
			"history-unread":      historyUnread.Fail("vCenter did not list the creation history of VM "+r.Name+" within one bounded read", historyUnread.Remedy)}}
	if operation == "apply" {
		invocation.Preparation = intentPreparation(r, e.ApplyOperation)
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(e, invocation))
	if err != nil {
		return result, err
	}
	observed, err := decode(result.Evidence, e.Block.RequestDigest)
	if err != nil {
		if operation == "observe" {
			return result, nil
		}
		return result, err
	}
	if observed.Refusal != "" {
		return refusedAfterIdentity(result, observed, r, held, e, operation)
	}
	if err := sameReceipt(r, held, observed, r.Owner+":"+e.ApplyOperation); err != nil {
		return lifecycle.RunResult{}, err
	}
	return result, nil
}

type provedBeforeRefusal struct {
	evidence json.RawMessage
	err      error
}

func (p provedBeforeRefusal) Error() string { return p.err.Error() }
func (p provedBeforeRefusal) Unwrap() error { return p.err }

func refusedAfterIdentity(result lifecycle.RunResult, observed Evidence, r Request, held Evidence, e lifecycle.Execution, operation string) (lifecycle.RunResult, error) {
	refusal := observed.Refusal
	observed.Refusal = ""
	if held.Postcondition {
		return lifecycle.RunResult{}, unproved.Fail("vCenter refused the operation over a ready VM receipt: "+refusal, "")
	}
	data := mustMarshal(observed)
	if err := validateOwned(data, r, e.Block.RequestDigest, creating); err != nil {
		return lifecycle.RunResult{}, unproved.Fail("vCenter refused the operation: "+refusal, "")
	}
	if err := sameReceipt(r, held, observed, r.Owner+":"+e.ApplyOperation); err != nil {
		return lifecycle.RunResult{}, err
	}
	result.Evidence = data
	if operation == "observe" {
		return result, nil
	}
	return result, provedBeforeRefusal{evidence: data, err: unproved.Fail("vCenter refused the operation after it proved the VM: "+refusal, "")}
}

func mustMarshal(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

func (c MachineCapability) mutate(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.Result, error) {
	m := c.mutation()
	var proved json.RawMessage
	run := m.Run
	m.Run = func(ctx context.Context, e lifecycle.Execution, operation string, r Request) (lifecycle.RunResult, error) {
		result, err := run(ctx, e, operation, r)
		var refusal provedBeforeRefusal
		if errors.As(err, &refusal) {
			proved, err = refusal.evidence, refusal.err
		}
		return result, err
	}
	result, err := lifecycle.MutateBlock(ctx, m, e, operation)
	if proved != nil && err != nil {
		result.Outcome, result.Evidence = reconciliation.OutcomeUnknown, proved
	}
	return result, err
}

func (MachineCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeRequest(definition.Request)
	return r.Bound(), err
}

func sameReceipt(r Request, held, observed Evidence, owner string) error {
	changed := observed.Retiring && !held.Owned || held.VCenterUUID != "" && held.VCenterUUID != observed.VCenterUUID ||
		held.VMHome != "" && held.VMHome != observed.VMHome ||
		held.StagingDatastoreRef != "" && held.StagingDatastoreRef != observed.StagingDatastoreRef
	if observed.Owned {
		disksMatch := slices.Equal(held.Disks, observed.Disks)
		if held.partialCloneRoot(r) && len(observed.Disks) == 1+len(r.DataDisks) && !observed.Retiring {
			disksMatch = len(observed.Disks) > 0 && observed.Disks[0] == held.Disks[0]
		}
		changed = changed || observed.Owner != owner || held.Owned && (held.MoRef != observed.MoRef || held.InstanceUUID != observed.InstanceUUID || !disksMatch)
	}
	if changed {
		return unproved.Fail("the live VM or disks differ from the original Machine receipt", "restore the registered vCenter, VM and VMDKs")
	}
	return nil
}

func (c MachineCapability) mutation() lifecycle.Mutation[Request] {
	return lifecycle.Mutation[Request]{
		Prepare: c.prepare, Run: c.run,
		Unusable: unproved.Fail("the VM adapter returned no usable outcome", "restore the vCenter connection"),
		Reading: func(r Request, digest string) lifecycle.EffectReading {
			presence := func(data []byte) error { return ValidatePresence(data, r, digest) }
			return lifecycle.EffectReading{
				Presence: presence, Unremoved: presence,
				Partial: func(data []byte) error { return validateOwned(data, r, digest, creating) },
				Unfinished: func(data []byte) error {
					if validateOwned(data, r, digest, creating) == nil {
						return nil
					}
					return validateOwned(data, r, digest, retiring)
				},
				Absence: func(data []byte) error { return validateAbsence(data, digest) },
			}
		},
	}
}

func (c MachineCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, e, "apply")
}

func (c MachineCapability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	result, err := c.mutate(ctx, e, "destroy")
	if err != nil {
		return result, err
	}
	return result, reportRetainedHome(ctx, e, result.Evidence)
}

func reportRetainedHome(ctx context.Context, e lifecycle.Execution, data []byte) error {
	observed, err := decode(data, e.Block.RequestDigest)
	if err != nil {
		return err
	}
	if observed.VMHome == "" && e.Resolution > 0 {
		return nil
	}
	if !validVMHome(observed.VMHome) {
		return unproved.Fail("the destroy receipt does not identify the retained VM configuration", "")
	}
	path := strconv.QuoteToASCII(observed.VMHome)
	if e.Progress != nil {
		e.Progress(ctx, "verify-absent", "ok", lifecycle.ByteProgress{Note: "Retained VM configuration " + path})
	}
	for e.Log != nil && len(path) > 0 {
		n := min(512, len(path))
		if err := e.Log(ctx, operationstore.LogRecord{Event: "retained-vm-home", Block: e.Block.ID, Detail: path[:n]}); err != nil {
			return err
		}
		path = path[n:]
	}
	return nil
}

func (c MachineCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	o, err := lifecycle.ObserveBlock(ctx, c.mutation(), e, reconciliation.Apply)
	if o.Effect == reconciliation.EffectCompleted {
		o.Outcome = reconciliation.OutcomeUnchanged
	}
	return inFlightCause(o, e), err
}

func inFlightCause(o lifecycle.Observation, e lifecycle.Execution) lifecycle.Observation {
	if observed, err := decode(o.Evidence, e.Block.RequestDigest); err == nil && observed.InFlight && o.Effect == reconciliation.EffectUnknown {
		o.Unknown = &lifecycle.UnknownCause{Kind: lifecycle.UnknownInFlight, Subject: e.Block.Description, Detail: "a vCenter creation of its VM begun since its apply's intent has not ended"}
	}
	return o
}

func (c MachineCapability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	if len(e.PreviousEvidence) == 0 && len(e.ApplyPreparations) == 0 {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, unproved.Fail("removal observation requires the original VM and disk receipts or the apply's creation intent", "")
	}
	observed, err := lifecycle.ObserveBlock(ctx, c.mutation(), e, reconciliation.Destroy)
	observed = inFlightCause(observed, e)
	if err == nil && observed.Effect == reconciliation.EffectCompleted && e.Resolution > 0 && e.Operation != e.ApplyOperation {
		err = reportRetainedHome(ctx, e, observed.Evidence)
	}
	return observed, err
}

func (MachineCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	if verb == reconciliation.Destroy {
		return validateAbsence(evidence, block.RequestDigest)
	}
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return err
	}
	return ValidatePresence(evidence, r, block.RequestDigest)
}

func (c MachineCapability) StartPower(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	return c.Quiescent(ctx, probe)
}

func (c MachineCapability) StartPowerSecrets(b reconciliation.Block) ([]string, error) {
	return c.SecretReferences(b)
}

func (c MachineCapability) Quiescent(ctx context.Context, p lifecycle.Probe) (lifecycle.Quiescence, error) {
	e := p.Execution()
	r, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.Quiescence{}, err
	}
	if e.ApplyOperation == "" {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "no apply of this context created the VM"}, nil
	}
	result, err := c.run(ctx, e, "observe", r)
	unknown := lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "vCenter did not prove the VM's identity and power, or that no task still creates it"}
	if err != nil {
		return unknown, ctx.Err()
	}
	if obs, err := decode(result.Evidence, e.Block.RequestDigest); err == nil && obs.InFlight {
		return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "a vCenter creation of the VM begun since its apply's intent has not ended"}, nil
	}
	if validateAbsence(result.Evidence, e.Block.RequestDigest) == nil {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "vCenter reports the VM absent"}, nil
	}
	if ValidatePresence(result.Evidence, r, e.Block.RequestDigest) != nil {
		if validateOwned(result.Evidence, r, e.Block.RequestDigest, retiring) == nil {
			return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the stopped VM has retired its owned disks"}, nil
		}
		if validateOwned(result.Evidence, r, e.Block.RequestDigest, creating) == nil {
			return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the VM stopped in its creating phase is off"}, nil
		}
		return unknown, nil
	}
	obs, _ := decode(result.Evidence, e.Block.RequestDigest)
	if obs.Power == "poweredOff" {
		return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the owned virtual machine is off"}, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Live, Reason: "the virtual machine is " + obs.Power, Stop: "bootwright machine stop --context " + e.Context + " --name " + r.Identity.Object}, nil
}

func (MachineCapability) SecretReferences(b reconciliation.Block) ([]string, error) {
	r, err := DecodeRequest(b.Request)
	if err != nil {
		return nil, err
	}
	return r.SecretReferences(), nil
}

func (MachineCapability) SecretClasses(b reconciliation.Block) (secrets.Classes, error) {
	r, err := DecodeRequest(b.Request)
	if err != nil {
		return nil, err
	}
	return r.Placement.SecretClasses().Add(secrets.AccessCredential, r.CredentialsRef).Add(secrets.TrustAnchor, r.TrustBundleRef), nil
}

func (MachineCapability) ProveBinding(_ context.Context, name string, b reconciliation.Block, material map[string]secrets.Material) error {
	r, err := DecodeRequest(b.Request)
	if err != nil {
		return err
	}
	return r.Placement.ProveHostPin(name, material)
}

func (MachineCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}, nil
}

func (MachineCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
