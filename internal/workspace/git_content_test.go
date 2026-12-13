package workspace

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

// SECRETS-S10. Refuse payloads before creating a commit. A Bootwright
// Secret declaration has no value and remains a valid blueprint input.
func TestGitRejectsCredentialMaterial(t *testing.T) {
	ctx := t.Context()
	const declaration = "apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n  name: example\n\nspec:\n  type: token\n"
	store := Store{Root: t.TempDir(), Account: "tester"}
	c, err := store.Init(ctx, "test", []desiredstate.SourceFile{desiredstate.NewSourceFile("declaration.yaml", []byte(declaration))})
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"extra.yaml":         declaration + "---\napiVersion: v1\nkind: Secret\nstringData:\n  value: synthetic\n",
		"sealed.json":        `{"apiVersion":"bitnami.com/v1alpha1","kind":"SealedSecret","spec":{"encryptedData":{"value":"synthetic"}}}`,
		"list.yaml":          "apiVersion: v1\nkind: List\nitems:\n  - apiVersion: v1\n    kind: Secret\n    stringData:\n      value: synthetic\n",
		"kustomization.yaml": "kind: Kustomization\nsecretGenerator:\n  - name: synthetic\n",
		"injected.yaml":      declaration + "data:\n  token: synthetic\n",
		"helm.yaml":          "{{- if .Values.enabled }}\napiVersion: v1\nkind: Secret\nmetadata:\n  name: {{ .Values.name }}\n{{- end }}\n",
		"draft.yaml":         "incomplete: [\n---\nkind: Secret\nstringData:\n  value: synthetic\n",
		"identity.pem":       "-----BEGIN " + "PRIVATE KEY-----\nsynthetic\n",
	} {
		file := desiredstate.NewSourceFile(name, []byte(data))
		if _, err := c.Update(ctx, head, []desiredstate.SourceFile{file}, "review"); err == nil || !strings.Contains(err.Error(), "secrets.invalid") || strings.Contains(err.Error(), "synthetic") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after, err := c.Head(ctx); err != nil || after != head {
		t.Fatal("rejected content advanced the branch", err)
	}
}
