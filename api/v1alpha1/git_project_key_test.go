package v1alpha1

import (
	"strings"
	"testing"
)

// Proves: ARCHITECTURE-10, GIT-37
func TestGitProjectDuplicateKey(t *testing.T) {
	for _, tc := range []struct {
		project   string
		duplicate bool
	}{
		{"platform/infra-basic", true},
		{"platform/infra-basic.git", true},
		{"platform/Infra-Basic", true},
		{"platform/INFRA-BASIC.git", true},
		{"platform/infra-basic.GIT", false},
		{"platform/infra-basic.git.git", false},
		{"platform/infra-basic2", false},
	} {
		t.Run(tc.project, func(t *testing.T) {
			objects, docs := exampleDocuments(t)
			objectIndex(objects)["GitRepository/platform"].Spec.(*GitRepositorySpec).Project = tc.project
			err := ValidateBlueprint(objects, docs)
			if got := err != nil && strings.Contains(err.Error(), "duplicate Git project"); got != tc.duplicate {
				t.Fatalf("duplicate=%t, want %t (%v)", got, tc.duplicate, err)
			}
		})
	}
}
