package v1alpha1

import (
	"strings"
	"testing"
)

func TestAttachmentRefusals(t *testing.T) {
	for _, tc := range []struct {
		key    string
		value  any
		reason string
	}{
		{"networkRef", "absent", "existing networkRef"},
		{"networkRef", "machine-west", "unavailable"},
		{"mtu", 66000, "incompatible MTU"},
		{"vlan", 28, "derives from networkRef"},
		{"ipam", map[string]any{"mode": "Enabled"}, "dedicated subnets"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			objects, packages := exampleDocuments(t)
			spec := objectIndex(objects)["AddonBinding/secondary-networks"].Spec.(*AddonBindingSpec)
			row := nativeMap(spec.Inputs.Values["networks"].([]any)[0])
			row[tc.key] = tc.value
			if err := ValidateBlueprint(objects, packages); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("want %s, got %v", tc.reason, err)
			}
		})
	}
}
