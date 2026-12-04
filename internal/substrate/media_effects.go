package substrate

import "github.com/crmarques/bootwright/internal/reconciliation"

func KeptMediaTrust(machine, trust string, enableVerification, removeCertificate bool) []reconciliation.LocatedEffect {
	bmc := reconciliation.LocationMachine + "/" + machine + "/" + reconciliation.MachineBMC
	var effects []reconciliation.LocatedEffect
	if enableVerification {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectHostSetting, bmc, "the BMC-wide virtual media certificate verification", reconciliation.RetainedSetOnly))
	}
	if trust == TrustImportCertificate && !removeCertificate {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectHostSetting, bmc, "the artifact server's certificate authority imported into the BMC of "+machine, reconciliation.RetainedSetOnly))
	}
	return effects
}

func FirmwareSettings(machine string) reconciliation.LocatedEffect {
	return reconciliation.RetainedEffect(reconciliation.EffectHostSetting, reconciliation.LocationMachine+"/"+machine+"/"+reconciliation.MachineFirmware, "the firmware settings declared for "+machine, reconciliation.RetainedSetOnly)
}
