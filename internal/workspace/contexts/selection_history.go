package contexts

import (
	"context"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

const (
	MaxSelectionReceipts = 4096
	SelectionPageSize    = 64
)

type SelectionSummary struct {
	Compared                    bool   `json:"compared"`
	NetworkDescriptionsReplaced uint32 `json:"networkDescriptionsReplaced"`
}

type SelectionReceipt struct {
	Sequence int
	Previous string
	Revision string
	Recorded string
	Summary  SelectionSummary
}

type SelectionHistory struct {
	Receipts []SelectionReceipt
	Used     int
	Next     string
}

func (s Service) summarizeSelection(ctx context.Context, tx Transaction, prior Record, after api.Catalog) SelectionSummary {
	if prior.Revision == "" {
		return SelectionSummary{}
	}
	sources, err := tx.SelectedInputs(ctx, prior.Name)
	if err != nil {
		return SelectionSummary{}
	}
	before, _, err := s.compiler.Compile(ctx, desiredstate.Sources{Roots: sources.Roots, Files: sources.Files, Markers: sources.Markers})
	if err != nil || before == nil {
		return SelectionSummary{}
	}
	return summarizeNetworkDescriptions(before.Authored(), after)
}

func summarizeNetworkDescriptions(before, after api.Catalog) SelectionSummary {
	delta := desiredstate.Delta(before, after)
	if delta.Overflow {
		return SelectionSummary{}
	}
	summary := SelectionSummary{Compared: true}
	for _, object := range delta.Objects {
		if object.Kind != api.Network {
			continue
		}
		for _, field := range object.Fields {
			if field.Action == desiredstate.DeltaReplace && field.String() == "spec.description" {
				summary.NetworkDescriptionsReplaced++
			}
		}
	}
	return summary
}
