package lifecycle

import (
	"context"
	"slices"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func clientToolKinds(capability Capability, block reconciliation.Block) []string {
	if consumer, ok := capability.(ClientToolConsumer); ok {
		return consumer.ClientTools(block)
	}
	return nil
}

func checkedToolLookup(capability Capability, block reconciliation.Block, locate func(context.Context, evidence.InstalledTool) (string, error)) func(context.Context, evidence.InstalledTool) (string, error) {
	kinds := clientToolKinds(capability, block)
	return func(ctx context.Context, tool evidence.InstalledTool) (string, error) {
		if !slices.Contains(kinds, tool.Kind) {
			return "", planCapabilityDefect.Fail("block "+block.ID+" requests undeclared controller client "+tool.Kind, "")
		}
		return locate(ctx, tool)
	}
}
