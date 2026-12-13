// Package acm reads the operator settings that create the engine Subscription.
package acm

import (
	"encoding/json"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// EngineSubscription returns the spec requested through a MultiClusterHub.
// A matching parent with an unreadable annotation supplies no valid evidence.
func EngineSubscription(parent, target api.ResourceCheck, annotations map[string]any) (map[string]any, bool) {
	if parent.APIVersion != "operator.open-cluster-management.io/v1" || parent.Kind != "MultiClusterHub" ||
		target.Namespace != "multicluster-engine" || target.Name != "multicluster-engine" {
		return nil, false
	}
	raw, _ := annotations["installer.open-cluster-management.io/mce-subscription-spec"].(string)
	var spec map[string]any
	if json.Unmarshal([]byte(raw), &spec) != nil {
		return nil, true
	}
	return spec, true
}
