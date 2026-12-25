//go:build render

package bootwright

import "embed"

// Render holds Helm and Kustomize, each compressed and with the SHA-256 of the program. `make build` builds them
// (CONTROLLER-90).
//
//go:embed .cache/render/helm.gz .cache/render/helm.sha256 .cache/render/kustomize.gz .cache/render/kustomize.sha256
var Render embed.FS
