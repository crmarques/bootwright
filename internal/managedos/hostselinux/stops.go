package hostselinux

import "github.com/crmarques/bootwright/internal/diagnostics"

var (
	requestInvalid = diagnostics.Stop{Code: "osselinux.request-invalid", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyNone,
		Cause: diagnostics.CauseDefect, Recovery: diagnostics.RecoveryNone,
		Meaning: "the SELinux request is invalid; nothing ran", Remedy: "report the message as a defect"}
	selinuxRefused = diagnostics.Stop{Code: "osselinux.refused", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyPossible,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryFixThenRepeat,
		Meaning: "the Machine's SELinux policy, configuration or tools did not allow Bootwright to make it enforcing", Remedy: "check the Machine's SELinux policy packages, /etc/selinux/config and its boot, then repeat the operation"}
	selinuxUnproved = diagnostics.Stop{Code: "osselinux.unproved", Level: diagnostics.LevelBlock, Certainty: diagnostics.CertaintyUnproved,
		Cause: diagnostics.CauseTarget, Recovery: diagnostics.RecoveryRepeat,
		Meaning: "the managed SELinux adapter ended without proving the Machine enforcing the targeted policy", Remedy: "repeat the operation to observe the Machine before resuming its SELinux preparation"}
)

func Stops() []diagnostics.Stop {
	return []diagnostics.Stop{requestInvalid, selinuxRefused, selinuxUnproved}
}
