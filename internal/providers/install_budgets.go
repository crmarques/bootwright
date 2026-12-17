package providers

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// installBudgets derives the limits of one run from the frozen nodes and the
// boot width it was granted; a narrower width adds rounds.
func installBudgets(nodes []object, width int) (api.InstallBudgets, error) {
	arms := make([]api.InstallBounds, len(nodes))
	for i, node := range nodes {
		name, _ := node["substrate"].(string)
		bounds, ok := api.InstallBoundsOf(name)
		if !ok {
			return api.InstallBudgets{}, installUnverified
		}
		arms[i] = bounds
	}
	return api.NewInstallBudgets(arms, width), nil
}

func budgetObject(b api.InstallBudgets) object {
	return object{"bootSeconds": b.BootSeconds, "bootstrapSeconds": b.BootstrapSeconds, "installSeconds": b.InstallSeconds, "roundMarginSeconds": b.RoundMarginSeconds, "fanOut": b.FanOut}
}
