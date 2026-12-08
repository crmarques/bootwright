package libvirt

import "github.com/crmarques/bootwright/internal/reconciliation"

var HostFootprint = []reconciliation.FootprintRow{
	{Implementation: HostImplementation, Item: "virtualization packages", Verb: reconciliation.ImpactInstallPackage, Class: reconciliation.EffectConfiguration,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSharedSoftware, Object: "the virtualization packages %s added",
		Record: "added set under host-packages.lock"},
	{Implementation: HostImplementation, Item: "libvirt driver daemons enabled", Verb: reconciliation.ImpactEnableService, Class: reconciliation.EffectHostSetting,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSharedSoftware, Object: "the libvirt driver daemons %s enabled"},
	{Implementation: HostImplementation, Item: ForwardingSysctl, Verb: reconciliation.ImpactSetSysctl, Class: reconciliation.EffectHostSetting,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSetOnly, Object: ForwardingSysctl + " set by %s, with the value it held before", Record: "prior value"},
	{Implementation: HostImplementation, Item: "owned systemd units", Verb: reconciliation.ImpactWriteUnit, Class: reconciliation.EffectConfiguration,
		Disposition: reconciliation.DispositionRemoved, Object: "the owned systemd unit %s", Record: "removed by name through the ownership identity"},
}
