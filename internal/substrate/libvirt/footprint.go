package libvirt

import "github.com/crmarques/bootwright/internal/reconciliation"

var HostFootprint = []reconciliation.FootprintRow{
	{Implementation: HostImplementation, Item: "virtualization packages", Verb: reconciliation.ImpactInstallPackage, Class: reconciliation.EffectConfiguration,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSharedSoftware, Object: "the virtualization packages ",
		Record: "added set under host-packages.lock"},
	{Implementation: HostImplementation, Item: "libvirt driver daemons enabled", Verb: reconciliation.ImpactEnableService, Class: reconciliation.EffectHostSetting,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSharedSoftware, Object: "the libvirt driver daemons "},
	{Implementation: HostImplementation, Item: ForwardingSysctl, Verb: reconciliation.ImpactSetSysctl, Class: reconciliation.EffectHostSetting,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSetOnly, Object: ForwardingSysctl + " ", Record: "prior value"},
	{Implementation: HostImplementation, Item: "owned systemd units", Verb: reconciliation.ImpactWriteUnit, Class: reconciliation.EffectConfiguration,
		Disposition: reconciliation.DispositionRemoved, Object: "the owned systemd unit ", Record: "removed by name through the ownership identity"},
}
