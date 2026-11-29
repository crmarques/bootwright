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
	summary := SelectionSummary{Compared: true}
	for _, previous := range before.OfKind(api.Network) {
		current, found := after.Find(api.Network, previous.Name())
		if !found {
			continue
		}
		oldValue := previous.Spec().Get("description")
		newValue := current.Spec().Get("description")
		if oldValue.Type() == api.String && newValue.Type() == api.String && !oldValue.Equal(newValue) {
			summary.NetworkDescriptionsReplaced++
		}
	}
	return summary
}
