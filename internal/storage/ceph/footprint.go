package ceph

import "github.com/crmarques/bootwright/internal/reconciliation"

var HostFootprint = []reconciliation.FootprintRow{
	{Implementation: HostImplementation, Item: "Ceph host packages", Class: reconciliation.EffectConfiguration, Disposition: reconciliation.DispositionRetained,
		Reason: reconciliation.RetainedSharedSoftware, Owed: "B1370"},
	{Implementation: HostImplementation, Item: "Ceph podman drop-in", Class: reconciliation.EffectHostSetting, Disposition: reconciliation.DispositionRemoved, Owed: "B1370"},
}
