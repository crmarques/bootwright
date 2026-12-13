package workspace

import (
	"bytes"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

var privateKeyHeader = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9-]+ )*PRIVATE KEY-----`)

// An incomplete draft or an unrendered chart may not parse yet. Refuse
// explicit resource markers there without making Git updates a YAML validator.
var credentialMarker = regexp.MustCompile(`(?m)(?:^|[{,])\s*(?:-\s*)?["']?(?:kind["']?\s*:\s*["']?(?:Sealed)?Secret(?:List)?\b|secretGenerator["']?\s*:)`)
var credentialInGit = errors.New("secrets.invalid: keep credentials in the keyring and reference their placement")

// Check the entire input before writing even an unreachable Git blob.
// This catches explicit payloads. Never read the keyring to search a tree
// for credential values. Dynamic templates also require render-time checks.
func checkGitContent(files []desiredstate.SourceFile) error {
	for _, f := range files {
		data := f.Bytes()
		if privateKeyHeader.Match(data) {
			return credentialInGit
		}
		switch strings.ToLower(path.Ext(f.Path())) {
		case ".yaml", ".yml", ".json", ".tpl":
		default:
			if !strings.EqualFold(path.Base(f.Path()), "kustomization") {
				continue
			}
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var doc yaml.Node
			err := dec.Decode(&doc)
			if err == io.EOF {
				break
			}
			if err != nil {
				if credentialMarker.Match(data) {
					return credentialInGit
				}
				break
			}
			if len(doc.Content) == 0 {
				continue
			}
			var obj map[string]any
			if doc.Content[0].Kind != yaml.MappingNode {
				continue
			}
			if err = doc.Decode(&obj); err != nil {
				if credentialMarker.Match(data) {
					return credentialInGit
				}
				continue
			}
			if obj["kind"] == "Secret" && obj["apiVersion"] == api.APIVersion {
				// Only strict, value-free blueprint declarations qualify.
				if _, err := api.Decode(data); err != nil {
					return credentialInGit
				}
				break
			}
			if credentialManifest(obj) {
				return credentialInGit
			}
		}
	}
	return nil
}

func credentialManifest(obj map[string]any) bool {
	if _, ok := obj["secretGenerator"]; ok {
		return true
	}
	switch obj["kind"] {
	case "Secret", "SecretList", "SealedSecret", "SealedSecretList":
		return true
	case "List":
		items, _ := obj["items"].([]any)
		for _, item := range items {
			entry, _ := item.(map[string]any)
			if credentialManifest(entry) {
				return true
			}
		}
	}
	return false
}
