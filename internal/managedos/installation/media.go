package installation

import (
	"slices"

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
	undoings := []lifecycle.Undoing{mediaClaim(request, reconciliation.EffectConfiguration, location, "the installer image of Machine/"+machine+" in the virtual media of its BMC", "eject-media "+machine)}
	switch {
	case media.RemoveCertificate:
		undoings = append(undoings, mediaClaim(request, reconciliation.EffectHostSetting, location, "the artifact server's certificate Machine/"+machine+"'s BMC trusts until its installer media is ejected", "settle-bmc-media-trust "+machine))
	case media.RestoreVerification:
		undoings = append(undoings, mediaClaim(request, reconciliation.EffectHostSetting, location, "the media verification Machine/"+machine+"'s BMC leaves off until its installer media is ejected", "settle-bmc-media-trust "+machine))
	}
	return undoings
}

func mediaClaim(request Request, class, location, object, impact string) lifecycle.Undoing {
	switch {
	case request.Target.Physical && class == reconciliation.EffectHostSetting:
		effect := reconciliation.RetainedEffect(class, location, object, reconciliation.RetainedNotRead)
		effect.Disposition.Exit = "the removal settles the trust only when its own media is ejected or the slot is empty"
		return lifecycle.Undoing{Effect: effect, Impact: impact}
	case request.Target.MachinePort.MediaVolume != "" || request.Target.Physical:
		return lifecycle.Undoing{Effect: reconciliation.RemovedEffect(class, location, object), Impact: impact}
	}
	return lifecycle.Undoing{Effect: reconciliation.LeftEffect(class, location, object)}
}

func mediaGone(records lifecycle.RemovalRecords) bool {
	return records.State == reconciliation.BlockPending || records.State == reconciliation.BlockDone
}

func readsInstallerMedia(execution lifecycle.Execution, request Request) bool {
	if !request.Target.Physical || request.CloudInit != nil || execution.Released ||
		execution.Block.Inverse == nil || execution.Block.Inverse.Recorded == nil {
		return false
	}
	absent := execution.Block.Inverse.Recorded.Absent
	for _, effect := range mediaEffects(request) {
		if !slices.Contains(absent, effect.Key()) {
			return true
		}
	}
	return false
}
