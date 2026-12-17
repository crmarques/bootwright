package v1alpha1

import "testing"

// Proves: ARCHITECTURE-10, GIT-37
func TestGitProjectURLRules(t *testing.T) {
	for _, tc := range []struct{ base, project, url, key string }{
		{"https://git.example.test", "grp/proj", "https://git.example.test/grp/proj.git", "https://git.example.test/grp/proj"},
		{"https://git.example.test/", "grp/proj.git", "https://git.example.test/grp/proj.git", "https://git.example.test/grp/proj"},
		{"https://Git.Example.test:8443/", "Grp/Proj", "https://Git.Example.test:8443/Grp/Proj.git", "https://git.example.test:8443/grp/proj"},
		{"https://git.example.test", "Grp/Proj.GIT", "https://git.example.test/Grp/Proj.GIT.git", "https://git.example.test/grp/proj.git"},
		{"https://git.example.test/team/", "a/b/c.git.git", "https://git.example.test/team/a/b/c.git.git", "https://git.example.test/team/a/b/c.git"},
	} {
		if got := GitProjectURL(tc.base, tc.project); got != tc.url {
			t.Errorf("URL %q %q: %q", tc.base, tc.project, got)
		}
		if got := GitProjectKey(tc.base, tc.project); got != tc.key {
			t.Errorf("key %q %q: %q", tc.base, tc.project, got)
		}
	}
	if got := EngineFilePath("hub-east", "a.yaml"); got != "argocd/clusters/hub-east/a.yaml" {
		t.Error(got)
	}
	if (GitServerSpec{}).BaseURL() != "" {
		t.Error("empty server has a URL")
	}
}
