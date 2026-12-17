package providers

import (
	"maps"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const infraLabel = "node-role.kubernetes.io/infra"

// An authored value for the infra label wins.
func nodeLabels(node api.OpenShiftNode) map[string]string {
	if node.Role != "infra" {
		return node.Labels
	}
	if _, ok := node.Labels[infraLabel]; ok {
		return node.Labels
	}
	labels := maps.Clone(node.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[infraLabel] = ""
	return labels
}
