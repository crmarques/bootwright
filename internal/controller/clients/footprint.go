package clients

import "github.com/crmarques/bootwright/internal/reconciliation"

var HostFootprint = []reconciliation.FootprintRow{
	{Implementation: Implementation, Item: "controller host packages", Verb: reconciliation.ImpactInstallHostPackage, Class: reconciliation.EffectConfiguration,
		Disposition: reconciliation.DispositionRetained, Reason: reconciliation.RetainedSharedSoftware, Object: "the shared host packages and target clients of %s"},
}
