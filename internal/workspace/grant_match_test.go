package workspace

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: ARCHITECTURE-10, GIT-37
func TestMatchesGrantURLs(t *testing.T) {
	for _, tc := range []struct {
		base, project, branch string
		grant                 recoveryGrant
		want                  bool
	}{
		{"https://git.example.test", "grp/proj", "", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, true},
		{"https://git.example.test/", "grp/proj", "", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, true},
		{"https://git.example.test:8443/", "grp/proj.git", "dev", recoveryGrant{URL: "https://git.example.test:8443/grp/proj.git", Branch: "dev"}, true},
		{"https://git.example.test", "grp/proj", "", recoveryGrant{URL: "https://git.example.test/grp/proj", Branch: "main"}, false},
		{"https://git.example.test", "Grp/Proj", "", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, false},
		{"https://git.example.test", "grp/proj.GIT", "", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, false},
		{"https://git.example.test", "grp/proj.GIT", "", recoveryGrant{URL: "https://git.example.test/grp/proj.GIT.git", Branch: "main"}, true},
		{"https://git.example.test:8443", "grp/proj", "", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, false},
		{"https://git.example.test", "grp/proj", "dev", recoveryGrant{URL: "https://git.example.test/grp/proj.git", Branch: "main"}, false},
		{"", "grp/proj", "", recoveryGrant{URL: "/grp/proj.git", Branch: "main"}, false},
	} {
		repo := &api.GitRepositorySpec{Project: tc.project, Branch: tc.branch}
		if got := matchesGrant(tc.grant, repo, tc.base); got != tc.want {
			t.Errorf("base %q project %q branch %q grant %+v: got %t", tc.base, tc.project, tc.branch, tc.grant, got)
		}
	}
}
