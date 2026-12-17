package providers

import (
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: OPENSHIFT-35, OPENSHIFT-36
func TestNodeLabels(t *testing.T) {
	for _, tc := range []struct {
		name string
		node api.OpenShiftNode
		want map[string]string
	}{
		{"worker", api.OpenShiftNode{Role: "worker"}, nil},
		{"worker keeps its labels", api.OpenShiftNode{Role: "worker", Labels: map[string]string{"a": "b"}}, map[string]string{"a": "b"}},
		{"infra", api.OpenShiftNode{Role: "infra"}, map[string]string{infraLabel: ""}},
		{"infra with labels", api.OpenShiftNode{Role: "infra", Labels: map[string]string{"a": "b"}}, map[string]string{"a": "b", infraLabel: ""}},
		{"authored value", api.OpenShiftNode{Role: "infra", Labels: map[string]string{infraLabel: "x"}}, map[string]string{infraLabel: "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(tc.node.Labels)
			if got := nodeLabels(tc.node); !reflect.DeepEqual(got, tc.want) || len(tc.node.Labels) != before {
				t.Fatalf("labels %v", got)
			}
		})
	}
}
