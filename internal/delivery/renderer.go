package delivery

// Renderer names how a content folder becomes manifests.
type Renderer string

const (
	Helm      Renderer = "helm"
	Kustomize Renderer = "kustomize"
	Directory Renderer = "directory"
)

// DetectRenderer reads the renderer from the folder's marker files. A folder
// with neither marker takes the caller's fallback. A folder with both reports
// ambiguous, and Chart.yaml decides the renderer; the caller chooses whether
// that is a refusal.
func DetectRenderer(has func(name string) bool, fallback Renderer) (renderer Renderer, ambiguous bool) {
	chart, overlay := has("Chart.yaml"), has("kustomization.yaml")
	switch {
	case chart:
		return Helm, overlay
	case overlay:
		return Kustomize, false
	}
	return fallback, false
}

// ValuesFile is the file that carries a renderer's per-instance inputs.
func ValuesFile(r Renderer) string {
	switch r {
	case Helm:
		return "values.yaml"
	case Kustomize:
		return "inputs.yaml"
	}
	return ""
}
