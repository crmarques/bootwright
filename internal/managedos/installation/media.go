package installation

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func mediaEffects(request Request) []reconciliation.LocatedEffect {
	if request.CloudInit != nil {
		return nil
	}
	machine := request.Identity.Object
	location := reconciliation.LocationMachine + "/" + machine + "/" + reconciliation.MachineBMC
	media := request.Target.Controller.VirtualMedia
	exit := "a later apply of Machine/" + machine + " ejects it and settles its trust; or eject it with the BMC's own tools"
	effects := []reconciliation.LocatedEffect{mediaClaim(request, reconciliation.EffectConfiguration, location, "the installer image of Machine/"+machine+" in the virtual media of its BMC", exit)}
	switch {
	case media.RemoveCertificate:
		effects = append(effects, mediaClaim(request, reconciliation.EffectHostSetting, location, "the artifact server's certificate Machine/"+machine+"'s BMC trusts until its installer media is ejected",
			"a later apply of Machine/"+machine+" settles it when it ejects the installer media; or remove the certificate with the BMC's own tools"))
	case media.RestoreVerification:
		effects = append(effects, mediaClaim(request, reconciliation.EffectHostSetting, location, "the media verification Machine/"+machine+"'s BMC leaves off until its installer media is ejected",
			"a later apply of Machine/"+machine+" settles it when it ejects the installer media; or restore it with the BMC's own tools"))
	}
	return effects
}

func mediaClaim(request Request, class, location, object, exit string) reconciliation.LocatedEffect {
	switch {
	case request.Target.MachinePort.MediaVolume != "":
		return reconciliation.RemovedEffect(class, location, object)
	case request.Target.Physical:
		effect := reconciliation.RetainedEffect(class, location, object, reconciliation.RetainedNotRead)
		effect.Disposition.Exit = exit
		return effect
	}
	return reconciliation.LeftEffect(class, location, object)
}

func mediaGone(records lifecycle.RemovalRecords) bool {
	return records.State == reconciliation.BlockPending || records.State == reconciliation.BlockDone
}

func mediaImpacts(request Request, effects []reconciliation.LocatedEffect) []string {
	if request.Target.MachinePort.MediaVolume == "" {
		return nil
	}
	machine := request.Identity.Object
	var impacts []string
	for _, media := range mediaEffects(request) {
		if !slices.ContainsFunc(effects, func(effect reconciliation.LocatedEffect) bool {
			return effect.Key() == media.Key() && effect.Disposition.Kind != reconciliation.DispositionAbsent
		}) {
			continue
		}
		if media.Class == reconciliation.EffectConfiguration {
			impacts = append(impacts, "eject-media "+machine)
			continue
		}
		impacts = append(impacts, "settle-bmc-media-trust "+machine)
	}
	return impacts
}
