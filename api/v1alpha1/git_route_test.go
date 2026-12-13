package v1alpha1

import "testing"

func TestLiteralGitRoutes(t *testing.T) {
	server := GitServerSpec{External: &ExternalGitServer{ReadCredentialsRef: "reader", WriteCredentialsRef: "writer"}}
	for _, base := range []string{"https://git.example.test", "https://git.example.test:8443/git/", "https://[2001:db8::1]/scm"} {
		server.External.URL = base
		if err := server.validate(); err != nil {
			t.Fatal(base, err)
		}
	}
	for _, base := range []string{"https://git.example.test/a%2fb", "https://git.example.test/%252e%252e", "https://git.example.test/a//b", "https://git.example.test:65536", "https://git.example.test:/", "https://git.example.test/a b", "https://git.example.test//"} {
		server.External.URL = base
		if server.validate() == nil {
			t.Errorf("unsafe Git base %q", base)
		}
	}
	repo := GitRepositorySpec{ServerRef: "server", Project: "platform/config", Branch: "release/v1.0"}
	if err := repo.validate(); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"platform/repo#other", "platform/repo?name=other", "platform/%2e%2e/repo", "group/.git", "platform/a b", "platform/sub\nfolder"} {
		bad := repo
		bad.Project = project
		if bad.validate() == nil {
			t.Errorf("unsafe project %q", project)
		}
	}
	for _, branch := range []string{"bootwright-stage-0123456789abcdef0123456789abcdef01234567", "HEAD", "-test", "a:b", "trunk..stage", "a/.hidden", "a//b", "a.lock", "a@{1}", "a*", "a\\b", "a/", "a.", "v 1", "topic\nmain"} {
		bad := repo
		bad.Branch = branch
		if bad.validate() == nil {
			t.Errorf("invalid branch %q", branch)
		}
	}
}
