package physicalerase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

type Capability struct {
	runner             Runner
	identities         installation.Identities
	media              installation.MediaRecords
	retirementPolicies []installation.RetirementPolicy
	discoveredRoots    installation.DiscoveredRoots
	clusterInstall     ClusterInstall
}

func New(runner Runner) Capability { return Capability{runner: runner} }

func (c Capability) WithRetirementPolicies(policies ...installation.RetirementPolicy) Capability {
	c.retirementPolicies = slices.Clone(policies)
	return c
}

func (c Capability) WithIdentities(reader installation.Identities) Capability {
	c.identities = reader
	return c
}

func (c Capability) WithMedia(reader installation.MediaRecords) Capability {
	c.media = reader
	return c
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if input.State == nil {
		return plan, stopUnconfigured.Fail("physical erase planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	selected := map[string]api.Object{}
	for _, machine := range catalog.Objects() {
		if machine.Kind() == api.Machine && len(substrate.EraseTargets(machine)) > 0 {
			selected[machine.Name()] = machine
		}
	}
	if len(selected) == 0 {
		return plan, nil
	}
	installs, requirements, pending, err := installation.ResolvedRequests(ctx, input, c.discoveredRoots)
	if err != nil {
		return plan, err
	}
	if c.media == nil {
		return plan, stopUnconfigured.Fail("physical erase requires a media reader", "")
	}
	records, err := c.media.MediaRecords(ctx)
	if err != nil {
		return plan, err
	}
	for index, install := range installs {
		machine, found := selected[install.Identity.Object]
		if !found {
			continue
		}
		delete(selected, install.Identity.Object)
		install, err = installation.PinMedia(catalog, install, records)
		if err != nil {
			return plan, err
		}
		waits := slices.Contains(pending, machine.Name())
		request := EraseRequest{Version: EraseRequestVersion, Source: installSource(install), DeadlineSeconds: eraseDeadlineSeconds}
		if waits {
			_, err = declaredEraseTargets(machine)
		} else {
			request, err = c.frozenRequest(catalog, input, machine, install)
		}
		if err != nil {
			return plan, err
		}
		canonical, err := request.Canonical()
		if err != nil {
			return plan, err
		}
		definition, err := c.eraseDefinition(catalog, input, machine, request, canonical, requirements[index])
		if err != nil {
			return plan, err
		}
		if waits {
			plan.Pending = append(plan.Pending, definition)
			continue
		}
		plan = withErase(plan, input, definition, request)
	}
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		machine := selected[name]
		if !api.MachineClusterInstalled(machine) {
			return plan, refusal("api.invariant", "a non-retain onRemoval requires a physical Machine an installer writes", "set onRemoval to retain, or omit it, on spec.hardware.rootDisk and every spec.hardware.dataDisks entry of provided or virtual Machines")
		}
		request, needs, err := c.nodeRequest(catalog, input, machine, records)
		if err != nil {
			return plan, err
		}
		canonical, err := request.Canonical()
		if err != nil {
			return plan, err
		}
		definition, err := c.eraseDefinition(catalog, input, machine, request, canonical, needs)
		if err != nil {
			return plan, err
		}
		plan = withErase(plan, input, definition, request)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c Capability) eraseDefinition(catalog api.Catalog, input lifecycle.PlanInput, machine api.Object, request EraseRequest, canonical []byte, requirements installation.Requirements) (reconciliation.BlockDefinition, error) {
	needs := installation.RequiredObjects(requirements)
	needs = slices.DeleteFunc(needs, func(ref reconciliation.ObjectRef) bool { return ref.Kind == "Machine" })
	needs = append(needs, reconciliation.ObjectRef{Kind: "Machine", Object: machine.Name(), Family: substrate.MachineFamily})
	retirement, err := installation.RetirementRequirements(c.retirementPolicies, catalog, machine.Name())
	if err != nil {
		return reconciliation.BlockDefinition{}, err
	}
	definition := reconciliation.BlockDefinition{ID: EraseBlockID(machine.Name()), Description: "retain the verified physical erase policy of " + machine.Name(), Stage: reconciliation.StageMachines,
		Requires: append(needs, retirement...), Family: installation.EraseFamily, Kind: installation.Kind, Object: machine.Name(), Implementation: EraseImplementation, ContentDigest: EraseContentDigest(), Request: canonical,
		Exclusive: []string{infrastructureservices.ControllerMediaReservationKey(request.Source.Target.Controller.Endpoint).String()}}
	if input.Verb == reconciliation.Destroy {
		definition.Description = eraseDescription + machine.Name()
		definition.Consumes = []string{reconciliation.AuthorizationDataLoss}
		definition.Impacts = eraseImpacts(request)
		definition.Groups = eraseGroups(request)
	}
	return definition, nil
}

func withErase(plan lifecycle.CapabilityPlan, input lifecycle.PlanInput, definition reconciliation.BlockDefinition, request EraseRequest) lifecycle.CapabilityPlan {
	plan.Definitions = append(plan.Definitions, definition)
	plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
	plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{
		Context: input.Context.Name, Kind: installation.EraseFamily, Service: definition.Object, ObjectKind: installation.Kind,
		Keys: []string{infrastructureservices.ControllerMediaReservationKey(request.Source.Target.Controller.Endpoint).String(), infrastructureservices.PathReservationKey(request.Publication.Path).String()},
	})
	return plan
}

func (Capability) frozenRequest(catalog api.Catalog, input lifecycle.PlanInput, machine api.Object, install installation.Request) (EraseRequest, error) {
	identity := substrate.LibvirtIdentity{Context: input.Context.Name, OwnershipID: input.Context.OwnershipID}
	target, err := substrate.TargetForContext(catalog, machine, identity, input.Controller)
	if err != nil {
		return EraseRequest{}, err
	}
	needs := installation.Requirements{Machine: machine.Name()}
	network, err := installation.InventoryNetworkFor(catalog, machine, target, &needs)
	if err != nil {
		return EraseRequest{}, err
	}
	selection, owner, err := installation.ProfileEraseSelection(catalog, machine)
	if err != nil {
		return EraseRequest{}, err
	}
	boot, err := installation.EraseBootOn(catalog, selection, input.Controller, input.Context.Name, input.Context.OwnershipID, machine.Name(), owner)
	if err != nil {
		return EraseRequest{}, err
	}
	return eraseRequestOf(machine, install, installation.BootNetworkOf(network), boot.Publication)
}

func (Capability) RemovalPrerequisites(block reconciliation.Block) ([]lifecycle.Unremovable, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil || len(request.Targets) == 0 {
		return nil, err
	}
	reason := installation.ValidateBootNetwork(request.Network)
	if reason == "" {
		return nil, nil
	}
	return []lifecycle.Unremovable{{Kind: string(api.Machine), Object: block.Object, Field: "spec.network",
		Reason: reason + ", so the physical erase image could not raise its network and a destroy could not erase its disks",
		Remedy: "change the install network of Machine/" + block.Object + " to a static IPv4 ethernet, bond or VLAN interface, or set onRemoval to retain, then apply again"}}, nil
}

func (c Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return eraseRemoval(request, ""), nil
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}.Of(lifecycle.Prepares, block.Object), nil
}

func eraseGroups(request EraseRequest) []reconciliation.Group {
	machines := []string{request.Source.Identity.Object}
	groups := make([]reconciliation.Group, 0, len(request.Targets))
	for index, target := range request.Targets {
		description := "zero and read back " + eraseTargetName(target)
		if target.Method == EraseMetadataClear {
			description = "clear the metadata of " + eraseTargetName(target)
		}
		groups = append(groups, reconciliation.Group{ID: "erase-" + strconv.Itoa(index+1), Description: description, Machines: machines})
	}
	return groups
}

const eraseDescription = "overwrite and read back the declared physical disks of "

func eraseImpacts(request EraseRequest) []string { return removalImpacts(request, "") }

func removalImpacts(request EraseRequest, relaxation string) []string {
	if relaxation == lifecycle.EraseRetain {
		return relaxedImpacts(request, relaxation)
	}
	impacts := []string{"boot-offline-erase " + request.Source.Identity.Object}
	if relaxation != "" {
		impacts = append(impacts, relaxedImpacts(request, relaxation)...)
	}
	if request.Source.Target.Controller.VirtualMedia.EnableVerification {
		impacts = append(impacts, "enable-bmc-media-verification "+request.Source.Identity.Object+" (BMC-wide; retained)")
	}
	if request.Source.Target.Controller.VirtualMedia.Trust == substrate.TrustDisableVerification {
		impacts = append(impacts, "fetch-private-media-without-certificate-verification "+request.Source.Identity.Object)
		if request.Source.Target.Controller.VirtualMedia.RestoreVerification {
			impacts = append(impacts, "restore-bmc-media-verification-after-boot "+request.Source.Identity.Object)
		}
	}
	for _, target := range request.Targets {
		impact := "logical-overwrite " + eraseTargetName(target)
		switch {
		case target.Method == EraseMetadataClear:
			impact = "metadata-clear " + eraseTargetName(target)
		case relaxation == lifecycle.EraseMetadataClear:
			impact = "metadata-clear " + eraseTargetName(target) + " (relaxed from logical-overwrite)"
		}
		impacts = append(impacts, impact)
	}
	return impacts
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	request, err := DecodeEraseRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.Result{}, err
	}
	if _, err = c.identity(execution, request); err != nil {
		return lifecycle.Result{}, err
	}
	proof, _ := json.Marshal(EraseEvidence{Version: EraseImplementation, Request: execution.Block.RequestDigest, Prepared: true})
	return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: proof}, nil
}

func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, err := c.Apply(ctx, execution)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: result.Evidence}, nil
}

var _ lifecycle.NothingLive = Capability{}

func (Capability) RecordProves(record lifecycle.BlockEvidence) bool {
	block, data := record.Block, record.Evidence
	request, err := DecodeEraseRequest(block.Request)
	if err != nil || block.Kind != installation.Kind || block.Implementation != EraseImplementation ||
		block.ID != EraseBlockID(block.Object) || request.Source.Identity.Object != block.Object || block.RequestDigest == "" {
		return false
	}
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](data, 32768, "physical erase")
	return err == nil && proof == EraseEvidence{Version: EraseImplementation, Request: block.RequestDigest, Prepared: true}
}

func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	request, err := DecodeEraseRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.Result{}, err
	}
	started, err := c.installationStarted(execution, request)
	if err != nil {
		return lifecycle.Result{}, err
	}
	if err := frozenUnstarted(execution.Block, request, started); err != nil {
		return lifecycle.Result{}, err
	}
	if !started && lifecycle.RecordedNoAction(execution.Block) {
		proof, _ := json.Marshal(EraseEvidence{Version: EraseImplementation, Request: execution.Block.RequestDigest, Prepared: true, Removed: true, Retained: true})
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnchanged, Evidence: proof}, nil
	}
	if !started && !eraseAttempted(execution.EarlierRemovalAttempts) && execution.Block.Relaxation != lifecycle.EraseRetain {
		err := frozenUnbooted(execution, request)
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if execution.Block.Relaxation == lifecycle.EraseRetain {
		return c.destroyWaived(ctx, execution, request)
	}
	effective, err := relaxedRequest(request, execution.Block.Relaxation)
	if err != nil {
		return lifecycle.Result{}, err
	}
	result, err := c.run(ctx, execution, request, effective, "destroy")
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if err = eraseEvidence(result.Evidence, effective, execution.Block.RequestDigest, true); err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, nil
}

func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	request, err := DecodeEraseRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	started, err := c.installationStarted(execution, request)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	if err := frozenUnstarted(execution.Block, request, started); err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	if !started && lifecycle.RecordedNoAction(execution.Block) {
		proof, _ := json.Marshal(EraseEvidence{Version: EraseImplementation, Request: execution.Block.RequestDigest, Prepared: true, Removed: true, Retained: true})
		return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: proof}, nil
	}
	if execution.Block.Relaxation == lifecycle.EraseRetain {
		return c.observeWaived(ctx, execution, request)
	}
	effective, err := relaxedRequest(request, execution.Block.Relaxation)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	result, validate, err := c.invoke(ctx, execution, request, effective, "observe")
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	observation := observedRemoval(effective, false, execution.Block.RequestDigest, result.Evidence)
	if observation.Effect == reconciliation.EffectUnknown {
		return observation, nil
	}
	if proof, _ := reconciliation.DecodeEvidence[EraseEvidence](result.Evidence, 32768, "physical erase"); proof.Receipt != nil {
		data, _ := json.Marshal(proof.Receipt)
		if err := validate(data); err != nil {
			return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
		}
	}
	return observation, nil
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := stopEvidenceMismatch.Fail("the physical erase evidence of "+block.Object+" does not prove its frozen request", "")
	if verb != reconciliation.Destroy {
		if eraseEvidence(data, request, block.RequestDigest, false) != nil {
			return mismatch
		}
		return nil
	}
	if (block.Relaxation == lifecycle.EraseRetain || lifecycle.RecordedNoAction(block)) && waivedRetention(data, block.RequestDigest) {
		return nil
	}
	effective, err := relaxedRequest(request, block.Relaxation)
	if err != nil || eraseEvidence(data, effective, block.RequestDigest, true) != nil {
		return mismatch
	}
	return nil
}

func observedRemoval(effective EraseRequest, waived bool, digest string, evidence json.RawMessage) lifecycle.Observation {
	effect, unread := removalReading(effective, waived, digest, evidence)
	observation := lifecycle.Observation{Effect: effect, Evidence: evidence}
	if unread != nil && unread.decode != nil {
		observation.Unknown = unread.cause("the physical erase of the declared disks", "Machine "+effective.Source.Identity.Object)
	}
	return observation
}

func (c Capability) RecordedShape(block reconciliation.Block, records lifecycle.RemovalRecords) (reconciliation.Recorded, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return reconciliation.Recorded{}, err
	}
	started, err := c.installationStarted(lifecycle.Execution{OriginalRemovalDependents: records.Dependents}, request)
	if err != nil || started || eraseAttempted(records.RemovalAttempts) {
		return reconciliation.Recorded{}, nil
	}
	shape := reconciliation.Recorded{Answer: reconciliation.RecordedNoAction}
	for _, effect := range unwrittenEffects(request) {
		shape.Absent = append(shape.Absent, effect.Key())
	}
	slices.Sort(shape.Absent)
	return shape, nil
}

func (Capability) ShapedRemoval(ctx context.Context, block reconciliation.Block, recorded reconciliation.Recorded) (lifecycle.Removal, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	machine := request.Source.Identity.Object
	if recorded.Answer != reconciliation.RecordedNoAction {
		return lifecycle.Removal{}, stopRecordsMissing.Fail("the removal plan froze the recorded answer "+recorded.Answer+" for the erase of Machine/"+machine+", which an erase never answers", "")
	}
	effects := unwrittenEffects(request)
	for index := range effects {
		effects[index].Disposition = reconciliation.Disposition{Kind: reconciliation.DispositionAbsent}
	}
	return lifecycle.Removal{
		Description: "erase nothing on the declared physical disks of " + machine + ", whose installation never booted its installer",
		Effects:     effects,
		Reads:       false,
	}, ctx.Err()
}

func unwrittenEffects(request EraseRequest) []reconciliation.LocatedEffect {
	var effects []reconciliation.LocatedEffect
	for _, target := range request.Targets {
		effects = append(effects, reconciliation.LeftEffect(reconciliation.EffectData, eraseLocation(request, target), "the installed contents of "+eraseTargetName(target)))
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
}

func frozenUnstarted(block reconciliation.Block, request EraseRequest, started bool) error {
	if !started || !lifecycle.RecordedNoAction(block) {
		return nil
	}
	return stopRecordsMissing.Fail("the removal plan froze that the installation of "+request.Source.Identity.Object+" never booted its installer, and its original apply records now show it did", "")
}

func frozenUnbooted(execution lifecycle.Execution, request EraseRequest) error {
	machine := request.Source.Identity.Object
	next := execution.Continuation
	if next == "" {
		next = "bootwright destroy --context " + execution.Context + " again"
	}
	failure := stopInstallUnbooted.Fail("the removal plan froze an erase of the declared physical disks of Machine/"+machine+", and its original apply records show its installation never booted its installer, so nothing was erased",
		"run "+next+", which replaces this removal with one that erases nothing on the disks of Machine/"+machine).(*diagnostics.Failure)
	failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: machine}
	return failure
}

func originalRecord(dependents []lifecycle.BlockEvidence, request EraseRequest) (lifecycle.BlockEvidence, bool) {
	for _, original := range dependents {
		if original.Block.ID != request.Original.Block {
			continue
		}
		digest, err := reconciliation.RequestDigest(original.Block.BlockDefinition)
		switch request.Original.Installer {
		case OriginalAnaconda:
			return original, installation.OriginalInstall(original, request.Source.Identity.Object) && original.Block.RequestDigest == request.Original.Digest
		case OriginalAgent:
			return original, original.Verb == reconciliation.Apply && original.Implementation == request.Original.Implementation && original.Block.Implementation == request.Original.Implementation &&
				err == nil && digest == original.Block.RequestDigest
		}
		return original, false
	}
	return lifecycle.BlockEvidence{}, false
}

func (c Capability) installationStarted(execution lifecycle.Execution, request EraseRequest) (bool, error) {
	original, found := originalRecord(execution.OriginalRemovalDependents, request)
	switch {
	case !found:
		return false, stopRecordsMissing.Fail("physical erase has no original installation effect boundary", "")
	case original.State == reconciliation.BlockPending && len(original.Evidence) == 0:
		return false, nil
	case request.Original.Installer == OriginalAgent:
		return !c.agentNeverHanded(original), nil
	}
	return !refusedBeforeBoot(original), nil
}

func (c Capability) agentNeverHanded(original lifecycle.BlockEvidence) bool {
	switch {
	case original.State == reconciliation.BlockDone || original.Prepared:
		return false
	case len(original.Evidence) == 0:
		return true
	}
	return c.clusterInstall.NoneHanded != nil && c.clusterInstall.NoneHanded(original.Evidence, original.Block.RequestDigest)
}

func eraseAttempted(attempts []lifecycle.RemovalAttempt) bool {
	return slices.ContainsFunc(attempts, func(attempt lifecycle.RemovalAttempt) bool {
		return attempt.Prepared || !RefusedBeforeErase(attempt.Code)
	})
}

func refusedBeforeBoot(original lifecycle.BlockEvidence) bool {
	if original.State != reconciliation.BlockFailed || original.Attempts < 1 || len(original.FailureCodes) != original.Attempts {
		return false
	}
	for _, code := range original.FailureCodes {
		if !installation.RefusedBeforeBoot(code) {
			return false
		}
	}
	return true
}

func installedRootWWN(execution lifecycle.Execution, request EraseRequest) (string, error) {
	original, found := originalRecord(execution.OriginalRemovalDependents, request)
	if !found {
		return "", stopRecordsMissing.Fail("physical erase has no original installation effect boundary", "")
	}
	return installation.RecordedRootWWN(original, request.Original.RootWWN, request.Original.Digest)
}

func (Capability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "offline erase independently requires a powered-off target or its authenticated RAM worker"}, nil
}

func (Capability) Coverage(block reconciliation.Block) string {
	if block.Kind != installation.Kind || block.Implementation != EraseImplementation || block.ID != EraseBlockID(block.Object) {
		return ""
	}
	request, err := DecodeEraseRequest(block.Request)
	if err != nil || request.Source.Identity.Object != block.Object || !request.Source.Target.Physical || len(request.Targets) == 0 {
		return ""
	}
	switch {
	case block.Relaxation == lifecycle.EraseRetain:
		return reconciliation.CoverageWaived
	case request.Root.Disposition == RootRetained:
		return reconciliation.CoverageDataDisks
	case block.Relaxation == lifecycle.EraseMetadataClear || request.Root.Disposition == RootCleared:
		return reconciliation.CoverageRootCleared
	}
	return reconciliation.CoverageRootErased
}

func (c Capability) identity(execution lifecycle.Execution, request EraseRequest) (map[string]string, error) {
	if c.identities == nil {
		return nil, stopUnconfigured.Fail("physical erase has no original machine identity reader", "")
	}
	proofs := execution.ApplyProved
	if len(proofs) == 0 {
		proofs = execution.Proved
	}
	pin, found, err := c.identities.PinnedIdentity(request.Source.Identity.Object, proofs)
	if err != nil {
		return nil, err
	}
	if !found || pin.UUID == "" {
		return nil, stopRecordsMissing.Fail("physical erase requires the original system UUID proof", "")
	}
	return pin.PinValues(""), nil
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, request, effective EraseRequest, operation string) (lifecycle.RunResult, error) {
	result, validate, err := c.invoke(ctx, execution, request, effective, operation)
	if err != nil {
		return result, err
	}
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](result.Evidence, 32768, "physical erase")
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	if proof.Receipt != nil {
		data, _ := json.Marshal(proof.Receipt)
		if err := validate(data); err != nil {
			return lifecycle.RunResult{}, err
		}
	}
	return result, nil
}

func (c Capability) invoke(ctx context.Context, execution lifecycle.Execution, request, effective EraseRequest, operation string) (lifecycle.RunResult, func(json.RawMessage) error, error) {
	if c.runner == nil {
		return lifecycle.RunResult{}, nil, stopUnconfigured.Fail("physical erase runner is missing", "")
	}
	if operation == "destroy" && execution.PrepareRemoval == nil {
		return lifecycle.RunResult{}, nil, stopCustodyUnavailable.Fail("physical erase requires durable removal receipt custody before any effect", "continue the original destroy through the lifecycle engine")
	}
	values, err := c.identity(execution, request)
	if err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	install := request.Source
	if install.Target.Hardware == nil {
		return lifecycle.RunResult{}, nil, stopRecordsMissing.Fail("physical erase has no frozen physical hardware", "")
	}
	if err := installation.ProveDiscoveredRootRecord(execution.OriginalRemovalDependents, install.Identity.Object, request.Original.Digest, request.Original.Discovered); err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	recorded, err := installedRootWWN(execution, request)
	if err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	if err := eraseRootRules(request.Targets, install.Target.Hardware.RootDevice, install.Target.Hardware, recorded); err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	rootWWN := install.Target.Hardware.WWN
	if rootWWN == "" {
		rootWWN = recorded
	}
	values["rootWWNBase64"] = base64.StdEncoding.EncodeToString([]byte(rootWWN))
	key, err := installation.FleetAuthorizedKey(execution, install.FleetKeyRef)
	if err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	values["authorizedKey"] = key
	values["originalAttempt"] = fmt.Sprintf("%s/%s/%d", execution.Operation, execution.Block.ID, execution.Attempt)
	values["applyOperation"] = execution.ApplyOperation
	if execution.Block.Relaxation != "" {
		values["relaxationBase64"] = base64.StdEncoding.EncodeToString([]byte(execution.Block.Relaxation))
	}
	if values["applyOperation"] == "" {
		return lifecycle.RunResult{}, nil, stopRecordsMissing.Fail("physical erase has no original apply operation", "")
	}
	port := install.Target.MachinePort
	if port.UserVariable == "" || port.PasswordVariable == "" {
		return lifecycle.RunResult{}, nil, stopRecordsMissing.Fail("the frozen machine port names no controller account material", "")
	}
	materials := []lifecycle.MaterialFile{
		{Name: "fleet-id", Part: secrets.PrivateKeyPart, Secret: install.FleetKeyRef, Variable: "fleetIdentity"},
		{Name: "bmc-user", Part: secrets.UsernamePart, Secret: install.Target.Controller.CredentialsRef, Variable: port.UserVariable},
		{Name: "bmc-password", Part: secrets.PasswordPart, Secret: install.Target.Controller.CredentialsRef, Variable: port.PasswordVariable},
		{Name: "artifact-ca", Part: secrets.CertificatePart, Secret: request.Publication.CertificateRef, Variable: "artifactCertificate"},
	}
	if port.CAVariable != "" {
		materials = append(materials, lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: install.Target.Controller.TrustBundleRef, Variable: port.CAVariable})
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, nil, err
	}
	deadline := time.Duration(request.DeadlineSeconds)*time.Second + 2*time.Hour
	if operation == "observe" {
		deadline = 3 * time.Minute
	}
	validate := func(data json.RawMessage) error {
		return eraseLineage(data, effective, execution, values["pinnedUUIDBase64"])
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: EraseImplementation, Operation: operation, Variable: eraseVariable, Canonical: canonical,
		Placement: install.Placement, Materials: materials, Values: values, Deadline: deadline, RemovalPreparation: validate, NativeErrors: true,
		Groups: eraseGroupIDs(execution.Block), GroupNote: eraseGroupNote(install.Address),
		Refusals: eraseRefusals(execution.Context, execution.Continuation, install.Identity.Object, install.Target.Controller.Endpoint, install.Address,
			eraseCustody(execution.Context, install.Identity.Object, execution.ApplyOperation), erasePublication(request))}))
	return result, validate, err
}

func eraseLineage(data json.RawMessage, request EraseRequest, execution lifecycle.Execution, encodedUUID string) error {
	proof, err := reconciliation.DecodeEvidence[EraseReceipt](data, 32768, "physical erase receipt")
	if err != nil {
		return err
	}
	uuid, err := base64.StdEncoding.DecodeString(encodedUUID)
	if err != nil || len(uuid) == 0 || !strings.EqualFold(strings.TrimSpace(proof.UUID), strings.TrimSpace(string(uuid))) {
		return stopEvidenceMismatch.Fail("physical erase receipt has another original machine UUID", "")
	}
	prefix := execution.Operation + "/" + execution.Block.ID + "/"
	number, found := strings.CutPrefix(proof.OriginalAttempt, prefix)
	attempt, parsed := strconv.Atoi(number)
	// Attempt starts are durable and consecutive within this exact removal.
	if !found || parsed != nil || attempt < 1 || attempt > execution.Attempt || strconv.Itoa(attempt) != number {
		next := execution.Continuation
		if next == "" {
			next = "bootwright destroy --context " + execution.Context
		}
		return stopReceiptIncomplete.Fail("physical erase receipt has another removal attempt lineage",
			"run "+next+" again; a removal erases under its own attempt lineage and sets an earlier removal's receipt aside without adopting it")
	}
	if err := validateEraseReceipt(&proof, request, execution.Block.RequestDigest); err != nil {
		return err
	}
	canonical, _ := canonicaljson.Encode(proof, canonicaljson.Bare)
	for _, previous := range execution.RemovalPreparations {
		stored, err := reconciliation.DecodeEvidence[EraseReceipt](previous, 32768, "physical erase receipt")
		if err != nil {
			return err
		}
		if canonicaljson.Prove(canonical, stored, canonicaljson.Bare) != nil {
			return stopEvidenceMismatch.Fail("physical erase receipt differs from its durable removal preparation", "")
		}
	}
	return nil
}

func (c Capability) WithDiscoveredRoots(roots installation.DiscoveredRoots) Capability {
	c.discoveredRoots = roots
	return c
}

func (Capability) Claimed(catalog api.Catalog) []string {
	var claimed []string
	for _, machine := range installation.InstalledMachines(catalog) {
		if len(substrate.EraseTargets(machine)) > 0 {
			claimed = append(claimed, machine.Identity())
		}
	}
	return claimed
}

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return err
	}
	return request.Source.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.SecretReferences(), nil
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return request.Source.SecretClasses(request.Publication), nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}, nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
