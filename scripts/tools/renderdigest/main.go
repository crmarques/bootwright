// Command renderdigest fingerprints independent, pre-sync Application manifests.
// No file, cluster credential or manifest content is emitted.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/renderer"
)

func fingerprint() (string, error) {
	admin := true
	grant := api.ProjectAccess{Admin: &admin}
	if len(os.Args) > 2 {
		return "", os.ErrInvalid
	}
	if len(os.Args) == 2 {
		raw, err := os.ReadFile(os.Args[1])
		if err != nil {
			return "", err
		}
		grant = api.ProjectAccess{}
		if err = json.Unmarshal(raw, &grant); err != nil {
			return "", err
		}
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	if err != nil || len(data) > limit {
		return "", os.ErrInvalid
	}
	docs, err := renderer.Manifests(data, grant)
	if err != nil {
		return "", err
	}
	return renderer.Digest(docs)
}
func main() {
	hash, err := fingerprint()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Expected non-secret rendered manifests on stdin and an optional project grant JSON file.")
		os.Exit(1)
	}
	fmt.Println(hash)
}
