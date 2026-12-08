package mirrorfill

import "github.com/crmarques/bootwright/internal/reconciliation"

var HostFootprint = []reconciliation.FootprintRow{
	{Implementation: FilesImplementation, Item: "mirror files", Class: reconciliation.EffectRegenerable, Disposition: reconciliation.DispositionRemoved,
		Record: "removed entry by entry"},
}
