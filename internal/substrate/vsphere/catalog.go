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
		"verified-session+atomic-operation-owner+full-clone+efi+stable-disk-uuid+vmxnet3+vtpm+owned-vmdk-set", "context-incarnation-mark")
}

var unproved = diagnostics.Stop{Code: "vsphere.machine-unproved", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
	Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat, Meaning: "vCenter could not prove the requested Machine identity, devices or state", Remedy: "restore access to the original vCenter and Machine and repeat the operation"}

var refused = diagnostics.Stop{Code: "vsphere.machine-refused", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
	Cause: diagnostics.CauseRecords, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: "the recorded vCenter Machine receipt or its operation does not admit the operation, so no adapter ran", Remedy: "continue the operation that recorded the VM receipt; when none of this context can, delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"}

func Stops() []diagnostics.Stop { return []diagnostics.Stop{unproved, refused} }

func beforeRun(err error) error {
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != unproved.Code {
		return err
	}
	return refused.Fail(found[0].Message, found[0].Remediation)
}
