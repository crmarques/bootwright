package physicalerase

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const (
	metadataClearDescription = "overwrite and read back only the metadata regions of the declared physical disks of "
	retainDescription        = "retain the declared physical disks of "
	withdrawDeadline         = 10 * time.Minute
)

func relaxesMachine(block reconciliation.Block) bool {
	if block.Kind != installation.Kind || block.Implementation != EraseImplementation || block.ID != EraseBlockID(block.Object) {
		return false
	}
	request, err := DecodeEraseRequest(block.Request)
	return err == nil && request.Install.Identity.Object == block.Object
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	if !relaxesMachine(block) {
		return nil
	}
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.EraseMetadataClear, lifecycle.EraseRetain}}}
}

func (c Capability) Relax(_ context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	token := "--authorize " + lifecycle.EraseAuthorization + machine + ":" + method
	if !relaxesMachine(block) || machine != block.Object {
		return lifecycle.Removal{}, stopRelaxationInapplicable.Fail(token+" names a block that is not the removal erase of Machine/"+block.Object, "repeat the command without "+token)
	}
	request, err := DecodeEraseRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	without := "repeat bootwright destroy --context " + request.Install.Identity.Context + " without " + token
	switch method {
	case lifecycle.EraseRetain:
	case lifecycle.EraseMetadataClear:
		if !slices.ContainsFunc(request.Targets, func(target EraseTarget) bool { return target.Method != EraseMetadataClear }) {
			return lifecycle.Removal{}, stopRelaxationInapplicable.Fail(
				token+" names Machine/"+block.Object+", whose onRemoval already clears only metadata on every disk it erases, so the relaxation changes nothing",
				without+", or name "+lifecycle.EraseAuthorization+block.Object+":"+lifecycle.EraseRetain+" to waive the erase")
		}
	default:
		return lifecycle.Removal{}, stopRelaxationInapplicable.Fail(token+" names "+method+", and an erase relaxation is metadataClear or retain", without)
	}
	return eraseRemoval(request, method), nil
}

func eraseRemoval(request EraseRequest, relaxation string) lifecycle.Removal {
	machine := request.Install.Identity.Object
	removal := lifecycle.Removal{Reads: true, Description: eraseDescription + machine, Impacts: removalImpacts(request, relaxation), Consumes: []string{reconciliation.AuthorizationDataLoss}}
	removal.Effects = eraseEffects(request, relaxation)
	switch relaxation {
	case lifecycle.EraseRetain:
		removal.Description = retainDescription + machine + " without erasing them; power and media state unproved"
		return removal
	case lifecycle.EraseMetadataClear:
		removal.Description = metadataClearDescription + machine
	}
	effective := request
	effective.Targets = effectiveTargets(request, relaxation)
	removal.Groups = eraseGroups(effective)
	return removal
}

func relaxedImpacts(request EraseRequest, relaxation string) []string {
	machine := request.Install.Identity.Object
	if relaxation == lifecycle.EraseRetain {
		return []string{
			"retain-disks " + machine + " (erase waived; data, installed OS and Ceph host state remain where no earlier removal's erase overwrote them)",
			"unproved-power-and-media " + machine + " (power and media state unproved; an earlier removal's erase worker may still be running)",
		}
	}
	return []string{"relax-erase " + machine + " (--authorize " + lifecycle.EraseAuthorization + machine + ":" + relaxation + ")"}
}

func effectiveTargets(request EraseRequest, relaxation string) []EraseTarget {
	targets := slices.Clone(request.Targets)
	if relaxation == lifecycle.EraseMetadataClear {
		for index := range targets {
			targets[index].Method = EraseMetadataClear
		}
	}
	return targets
}

func relaxedRequest(request EraseRequest, relaxation string) (EraseRequest, error) {
	switch relaxation {
	case "", lifecycle.EraseMetadataClear:
		request.Targets = effectiveTargets(request, relaxation)
		return request, nil
	}
	return EraseRequest{}, stopRecordsMissing.Fail("physical erase block carries the relaxation "+relaxation+", which this build does not perform", "")
}

func eraseMACs(request EraseRequest) []string {
	macs := []string{}
	if request.Install.Target.Hardware == nil {
		return macs
	}
	for _, nic := range request.Install.Target.Hardware.Interfaces {
		macs = append(macs, strings.ToLower(nic.MACAddress))
	}
	slices.Sort(macs)
	return macs
}

func waivedRetention(data json.RawMessage, digest string) bool {
	proof, err := reconciliation.DecodeEvidence[EraseEvidence](data, 32768, "physical erase")
	return err == nil && proof.Version == EraseImplementation && proof.Request == digest && proof.Prepared && proof.Removed && proof.Retained && proof.Receipt == nil
}

func waivedProof(request EraseRequest, digest string) EraseReceipt {
	receipt := EraseReceipt{Version: EraseImplementation, Request: digest, MACs: eraseMACs(request), Targets: []EraseCoverage{}}
	for _, target := range request.Targets {
		receipt.Targets = append(receipt.Targets, EraseCoverage{EraseTarget: target})
	}
	return receipt
}

func (c Capability) withdraw(ctx context.Context, execution lifecycle.Execution, request EraseRequest, operation string) (lifecycle.RunResult, error) {
	if c.runner == nil {
		return lifecycle.RunResult{}, stopUnconfigured.Fail("physical erase runner is missing", "")
	}
	if execution.ApplyOperation == "" {
		return lifecycle.RunResult{}, stopRecordsMissing.Fail("physical erase has no original apply operation", "")
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	values := map[string]string{
		"relaxationBase64": base64.StdEncoding.EncodeToString([]byte(lifecycle.EraseRetain)),
		"originalAttempt":  execution.Operation + "/" + execution.Block.ID + "/" + strconv.Itoa(execution.Attempt),
		"applyOperation":   execution.ApplyOperation,
	}
	install := request.Install
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: EraseImplementation, Operation: operation, Variable: eraseVariable, Canonical: canonical,
		Placement: install.Placement, Values: values, Deadline: withdrawDeadline, NativeErrors: true,
		Refusals: eraseRefusals(execution.Context, execution.Continuation, install.Identity.Object, install.Target.Controller.Endpoint, install.Address,
			eraseCustody(execution.Context, install.Identity.Object, execution.ApplyOperation), erasePublication(request))}))
}

func (c Capability) destroyWaived(ctx context.Context, execution lifecycle.Execution, request EraseRequest) (lifecycle.Result, error) {
	result, err := c.withdraw(ctx, execution, request, "destroy")
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if !waivedRetention(result.Evidence, execution.Block.RequestDigest) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, stopReceiptIncomplete.Fail("physical erase waiver did not prove its leftover private publication and boot-private custody withdrawn", "continue the same destroy")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, nil
}

func (c Capability) observeWaived(ctx context.Context, execution lifecycle.Execution, request EraseRequest) (lifecycle.Observation, error) {
	result, err := c.withdraw(ctx, execution, request, "observe")
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	return observedRemoval(request, true, execution.Block.RequestDigest, result.Evidence), nil
}

func eraseEffects(request EraseRequest, relaxation string) []reconciliation.LocatedEffect {
	machine := request.Install.Identity.Object
	var effects []reconciliation.LocatedEffect
	for _, target := range effectiveTargets(request, relaxation) {
		object := "the contents of " + eraseTargetName(target)
		if target.Method == EraseMetadataClear {
			object = "the metadata regions of " + eraseTargetName(target)
		}
		effect := reconciliation.RemovedEffect(reconciliation.EffectDiskOverwrite, eraseLocation(request, target), object)
		if relaxation == lifecycle.EraseRetain {
			effect = reconciliation.LeftEffect(effect.Class, effect.Location, "the declared contents of "+eraseTargetName(target))
		}
		effects = append(effects, effect)
	}
	media := request.Install.Target.Controller.VirtualMedia
	effects = append(effects, substrate.KeptMediaTrust(machine, media.Trust, media.EnableVerification, media.RemoveCertificate)...)
	if relaxation != lifecycle.EraseRetain {
		effects = append(effects, lifecycle.ReleasedMedia(machine))
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
}

func eraseLocation(request EraseRequest, target EraseTarget) string {
	machine := request.Install.Identity.Object
	if root := request.Root.Target; root >= 0 && root < len(request.Targets) && sameDisk(request.Targets[root], target) {
		return reconciliation.RootOf(machine)
	}
	disk := reconciliation.LocationMachine + "/" + machine + "/" + reconciliation.MachineDisk + "/"
	for _, id := range []string{target.SerialNumber, target.WWN} {
		if _, err := reconciliation.ParseLocation(disk + id); id != "" && err == nil {
			return disk + id
		}
	}
	id := cmp.Or(target.SerialNumber, target.WWN, eraseTargetName(target))
	if encoded := disk + "hex:" + hex.EncodeToString([]byte(id)); len(encoded) <= len(disk)+maxDiskReference {
		return encoded
	}
	sum := sha256.Sum256([]byte(id))
	return disk + "sha256:" + hex.EncodeToString(sum[:])
}

const maxDiskReference = 200

func sameDisk(a, b EraseTarget) bool {
	return a.DeviceName == b.DeviceName && a.SerialNumber == b.SerialNumber && a.WWN == b.WWN && a.SizeBytes == b.SizeBytes
}
