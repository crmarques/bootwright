package installation

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func mediaEffects(request Request) []reconciliation.LocatedEffect {
	return lifecycle.UndoneEffects(mediaUndoings(request))
}

func mediaUndoings(request Request) []lifecycle.Undoing {
	if request.CloudInit != nil {
		return nil
	}
	machine := request.Identity.Object
	location := reconciliation.LocationMachine + "/" + machine + "/" + reconciliation.MachineBMC
	media := request.Target.Controller.VirtualMedia
	exit := "a later apply of Machine/" + machine + " ejects it and settles its trust; or eject it with the BMC's own tools"
	undoings := []lifecycle.Undoing{mediaClaim(request, reconciliation.EffectConfiguration, location, "the installer image of Machine/"+machine+" in the virtual media of its BMC", exit, "eject-media "+machine)}
	switch {
	case media.RemoveCertificate:
		undoings = append(undoings, mediaClaim(request, reconciliation.EffectHostSetting, location, "the artifact server's certificate Machine/"+machine+"'s BMC trusts until its installer media is ejected",
			"a later apply of Machine/"+machine+" settles it when it ejects the installer media; or remove the certificate with the BMC's own tools", "settle-bmc-media-trust "+machine))
	case media.RestoreVerification:
		undoings = append(undoings, mediaClaim(request, reconciliation.EffectHostSetting, location, "the media verification Machine/"+machine+"'s BMC leaves off until its installer media is ejected",
			"a later apply of Machine/"+machine+" settles it when it ejects the installer media; or restore it with the BMC's own tools", "settle-bmc-media-trust "+machine))
	}
	return undoings
}

func mediaClaim(request Request, class, location, object, exit, impact string) lifecycle.Undoing {
	switch {
	case request.Target.MachinePort.MediaVolume != "":
		return lifecycle.Undoing{Effect: reconciliation.RemovedEffect(class, location, object), Impact: impact}
	case request.Target.Physical:
		effect := reconciliation.RetainedEffect(class, location, object, reconciliation.RetainedNotRead)
		effect.Disposition.Exit = exit
		return lifecycle.Undoing{Effect: effect}
	}
	return lifecycle.Undoing{Effect: reconciliation.LeftEffect(class, location, object)}
}

func mediaGone(records lifecycle.RemovalRecords) bool {
	return records.State == reconciliation.BlockPending || records.State == reconciliation.BlockDone
}
