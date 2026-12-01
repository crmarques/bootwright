package compilation_test

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

const providedUpdateWitness = `---
apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: witness

spec:
  os:
    provided:
      updates:
        policy: toRelease
        release: "9.8"
`

func TestProvidedUpdateRepositorySelectionValidatesExactIDs(t *testing.T) {
	for _, test := range []struct{ name, fields, code string }{
		{"omitted", "", ""},
		{"exact", "\n        repositories:\n          - snapshot:BaseOS\n          - snapshot_appstream\n", ""},
		{"empty", "        repositories: []\n", "api.value"},
		{"null", "        repositories: null\n", "api.type"},
		{"wildcard", "\n        repositories:\n          - 'snapshot-*'\n", "api.value"},
		{"duplicate", "\n        repositories:\n          - baseos\n          - baseos\n", "api.duplicate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := compiler().Compile(t.Context(), sources(environmentYAML+providedUpdateWitness+test.fields))
			if test.code == "" && err == nil {
				return
			}
			for _, d := range diagnostics.Of(err) {
				if test.code != "" && d.Code == test.code && strings.HasPrefix(d.Field, "$.spec.os.provided.updates.repositories") {
					return
				}
			}
			t.Fatalf("want %q at the repository selection, got %+v", test.code, diagnostics.Of(err))
		})
	}
}

func TestProvidedReleasePinRequiresAKnownEmptyArm(t *testing.T) {
	for _, tc := range []struct {
		name, pin string
		valid     bool
	}{
		{"supported", "        pin:\n          subscriptionManager: {}\n", true},
		{"empty", "        pin: {}\n", false},
		{"null", "        pin: null\n", false},
		{"unsupported", "        pin:\n          automatic: {}\n", false},
		{"unexpected setting", "        pin:\n          subscriptionManager:\n            release: '9.9'\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := compiler().Compile(t.Context(), sources(environmentYAML+providedUpdateWitness+tc.pin))
			if tc.valid && err == nil {
				return
			}
			for _, d := range diagnostics.Of(err) {
				if !tc.valid && strings.HasPrefix(d.Field, "$.spec.os.provided.updates.pin") {
					return
				}
			}
			t.Fatalf("valid = %t, got %+v", tc.valid, diagnostics.Of(err))
		})
	}
}
