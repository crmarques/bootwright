package vsphere

import (
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Kind           = "Machine"
	Implementation = "machine-vsphere-v1"
	RequestVersion = "machine-vsphere-v1"
)

func ContentDigest() string {
	return reconciliation.ContentDigestOf("bootwright.substrate.vsphere.machine-v1", Implementation, RequestVersion,
		"verified-session+atomic-operation-owner+full-clone+efi+stable-disk-uuid+vmxnet3+vtpm+owned-vmdk-set", "context-incarnation-mark",
		"prepared-intent+entity-history-inflight+queued-task-inflight+bound-leaves-task+stop-cancels-task+refused-evidence", "root-reset-recorded-evidence")
}

var unproved = diagnostics.Stop{Code: "vsphere.machine-unproved", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
	Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat, Meaning: "vCenter could not prove the requested Machine identity, devices or state", Remedy: "restore access to the original vCenter and Machine and repeat the operation"}

var refused = diagnostics.Stop{Code: "vsphere.machine-refused", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
	Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "the recorded vCenter Machine receipt or its operation does not admit the operation, so no adapter ran", Remedy: "continue the operation that recorded the VM receipt; when none of this context can, delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}

var inFlight = diagnostics.Stop{Code: "vsphere.machine-in-flight", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
	Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryWait, Meaning: "a creation of the Machine's VM queued or begun since its apply recorded its intent has not ended in vCenter, so neither its absence nor a new creation is proved",
	Remedy: "wait for the vCenter creation task to end, then repeat the operation", Exits: []diagnostics.Exit{{Kind: diagnostics.ExitWait}, {Kind: diagnostics.ExitRepeat}}}

var unrecorded = diagnostics.Stop{Code: "vsphere.machine-creation-unrecorded", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
	Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "vCenter no longer holds the creation event of the Machine's VM, so Bootwright cannot prove the VM and its disks are its own and removes nothing",
	Remedy: "review the VM in vCenter, remove or rename it there, then repeat the operation", Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}

var historyUnread = diagnostics.Stop{Code: "vsphere.machine-history-unread", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
	Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "vCenter did not list, within one bounded read, the creation events and tasks of the Machine's folder and template since its apply recorded its intent, so neither the VM's absence nor its ownership is proved",
	Remedy: "grant the principal System.View and System.Read on the VM folder and template, or wait until fewer tasks run there, then repeat the operation", Exits: []diagnostics.Exit{{Kind: diagnostics.ExitFixTarget}, {Kind: diagnostics.ExitRepeat}}}

func Stops() []diagnostics.Stop {
	return []diagnostics.Stop{unproved, refused, inFlight, unrecorded, historyUnread}
}

func beforeRun(err error) error {
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != unproved.Code {
		return err
	}
	return refused.Fail(found[0].Message, found[0].Remediation)
}
