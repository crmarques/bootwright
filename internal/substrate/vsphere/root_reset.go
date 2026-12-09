package vsphere

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const RootResetOperation = "root_reset"

const RootResetImplementation = "machine-vsphere-root-reset-v1"

const RootResetMark = "bootwright.rootReset"

var resetMark = regexp.MustCompile(`^op-[0-9a-f]{32}/[a-z0-9](?:[a-z0-9-]{0,251}[a-z0-9])?$`)

func RootResetContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.substrate.vsphere.machine-root-reset-v1", RootResetImplementation, RequestVersion,
		"blank-root-vmdk-v1", RootResetMark, "exact-frozen-root-size", "pending-mark+guarded-replace+guarded-reseal", "mark-derived-root-file-in-vm-home", "recorded-reset-evidence", ContentDigest())
}

func (MachineCapability) RootResetSecrets(block reconciliation.Block) ([]string, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return r.SecretReferences(), nil
}

func (MachineCapability) RootResetRefusal(block reconciliation.Block) string {
	if block.ContentDigest != ContentDigest() {
		return "was realized under another machine contract than the one this build resets a root disk under; take it back with the build that realized it"
	}
	r, err := DecodeRequest(block.Request)
	switch {
	case err != nil:
		return "has a machine request this build cannot read"
	case r.Template != "":
		return "has a root VMDK cloned from a template, which a blank root VMDK cannot replace"
	}
	return ""
}

func (c MachineCapability) ResetRootDisk(ctx context.Context, reset lifecycle.RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	return c.rootDisk(ctx, reset, RootResetOperation)
}

func (c MachineCapability) ObserveRootDisk(ctx context.Context, reset lifecycle.RootReset) (reconciliation.EffectState, error) {
	_, effect, err := c.rootDisk(ctx, reset, lifecycle.ObserveOperation)
	return effect, err
}

func (c MachineCapability) rootDisk(ctx context.Context, reset lifecycle.RootReset, operation string) (reconciliation.Outcome, reconciliation.EffectState, error) {
	r, err := c.prepare(ctx, reset.Execution)
	if err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	if refusal := c.RootResetRefusal(reset.Block); refusal != "" {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, refused.Fail("Machine/"+r.Identity.Object+" "+refusal, "")
	}
	mark := reset.Removal + "/" + reset.Step
	digest := reset.Block.RequestDigest
	held, err := decode(reset.PreviousEvidence, digest)
	if err != nil || !resetMark.MatchString(mark) || reset.ApplyOperation == "" || validateOwned(reset.PreviousEvidence, r, digest, ready) != nil ||
		held.Owner != r.Owner+":"+reset.ApplyOperation {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, refused.Fail("the VM and VMDK receipt the apply of Machine/"+r.Identity.Object+" proved is unavailable, so its root VMDK is not blanked", "")
	}
	if reset.Recorded != nil {
		operation = lifecycle.ObserveOperation
	} else if reset.Record == nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, refused.Fail("the root reset has no durable receipt writer", "")
	}
	data, err := r.Canonical()
	if err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(reset.Execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: operation, Variable: "bootwright_substrate_vsphere", Canonical: data, Placement: r.Placement, Materials: materialsOf(r),
		TransportRefusals: []string{lifecycle.RefusalAdapterTransport}, Deadline: r.Bound().Deadline(), Grace: r.Termination.Grace(),
		Values: map[string]string{"pinned": string(reset.PreviousEvidence), "operation": reset.ApplyOperation, "block": reset.Block.ID, "registered": "", "intents": "[]",
			"rootReset": reset.Removal, "rootResetStep": reset.Step},
	}))
	if err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	observed, err := decode(result.Evidence, digest)
	if err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	effect := RootResetEffect(observed, r, held, mark)
	if effect != reconciliation.EffectCompleted {
		return result.Outcome, effect, nil
	}
	after := held
	after.Disks, after.RootReset = observed.Disks, mark
	receipt, err := json.Marshal(after)
	if err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	if err := validateOwned(receipt, r, digest, ready); err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	if reset.Recorded != nil {
		if canonicaljson.Prove(reset.Recorded, after, canonicaljson.Bare) != nil {
			return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, refused.Fail("the root VMDK of Machine/"+r.Identity.Object+" is not the one this staged destroy recorded after its reset", "")
		}
		return reconciliation.OutcomeUnchanged, effect, nil
	}
	if err := reset.Record(ctx, receipt); err != nil {
		return reconciliation.OutcomeUnknown, reconciliation.EffectUnknown, err
	}
	return result.Outcome, effect, nil
}

func RootResetEffect(observed Evidence, r Request, held Evidence, mark string) reconciliation.EffectState {
	if !observed.Answered || observed.Absent || !observed.Owned || observed.Foreign || observed.Retiring || observed.InFlight || observed.Refusal != "" ||
		observed.VCenterUUID != held.VCenterUUID || observed.MoRef != held.MoRef || observed.InstanceUUID != held.InstanceUUID || observed.Owner != held.Owner ||
		observed.VMHome != held.VMHome || observed.StagingDatastoreRef != held.StagingDatastoreRef {
		return reconciliation.EffectUnknown
	}
	if observed.Postcondition && observed.RootReset == mark && observed.Power == "poweredOff" && resetRoot(held.Disks, observed.Disks, RootResetBacking(held.VMHome, mark)) &&
		len(observed.Disks) == 1+len(r.DataDisks) {
		return reconciliation.EffectCompleted
	}
	return reconciliation.EffectNoEffect
}

func resetRoot(held, current []Disk, backing string) bool {
	return len(held) > 0 && len(held) == len(current) && held[0].Name == "root" && current[0].Name == "root" && backing != "" &&
		current[0].Backing == backing && current[0].Datastore == held[0].Datastore && current[0].UUID != held[0].UUID && current[0].Key > 0 &&
		slices.Equal(held[1:], current[1:])
}

func RootResetBacking(vmHome, mark string) string {
	folder := strings.LastIndex(vmHome, "/")
	if folder < 0 {
		return ""
	}
	digest := sha256.Sum256([]byte(mark))
	return vmHome[:folder+1] + "root-" + hex.EncodeToString(digest[:16]) + ".vmdk"
}

var _ lifecycle.RootDiskReset = MachineCapability{}
