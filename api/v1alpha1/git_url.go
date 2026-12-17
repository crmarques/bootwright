package v1alpha1

import (
	"path"
	"strings"
)

// DefaultBranch is the branch of a GitRepository that names none.
const DefaultBranch = "main"

// EngineRoot is the layer directory that holds one Application file per child
// of a cluster. A GitOps path may not start with its first segment.
const EngineRoot = "argocd/clusters"

// EngineFilePath joins elements under EngineRoot.
func EngineFilePath(elem ...string) string {
	return path.Join(append([]string{EngineRoot}, elem...)...)
}

// BaseURL is the server's declared endpoint. Admission accepts exactly one
// of the managed and external forms.
func (s GitServerSpec) BaseURL() string {
	if s.External != nil {
		return s.External.URL
	}
	if s.Managed != nil {
		return s.Managed.URL
	}
	return ""
}

// GitProjectPath is the project path without a trailing ".git".
func GitProjectPath(project string) string { return strings.TrimSuffix(project, ".git") }

// GitProjectURL is the one HTTPS address of a project on a server. Pushes,
// recovery matching and Application sources all use it.
func GitProjectURL(base, project string) string {
	return strings.TrimSuffix(base, "/") + "/" + GitProjectPath(project) + ".git"
}

// GitProjectKey identifies a project for the duplicate check.
func GitProjectKey(base, project string) string {
	return strings.ToLower(strings.TrimSuffix(base, "/") + "/" + GitProjectPath(project))
}
