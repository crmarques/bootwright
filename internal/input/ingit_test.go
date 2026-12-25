package input

import (
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/fail"
)

// The marker of a key is built here, so that no scanner takes this file for a leak.
const keyBlock = "-----BEGIN " + "OPENSSH PRIVATE KEY-----\nc2VjcmV0\n-----END " + "OPENSSH PRIVATE KEY-----\n"

// Proves: SECRETS-75
func TestFindSecrets(t *testing.T) {
	const secret = "apiVersion: v1\nkind: Secret\nmetadata:\n  name: a\n"
	for name, c := range map[string]struct {
		file, text string
		want       []string // line and what
	}{
		"key":                   {"x.pem", "\n" + keyBlock, []string{"2 a private key"}},
		"key in a script":       {"run.sh", "cat <<E\n  " + strings.Replace(keyBlock, "OPENSSH", "EC", 1), []string{"2 a private key"}},
		"PGP key":               {"x", strings.Replace(keyBlock, "OPENSSH PRIVATE KEY", "PGP PRIVATE KEY BLOCK", 1), []string{"1 a private key"}},
		"key in one JSON line":  {"x.json", `{"key": "` + strings.ReplaceAll(keyBlock, "\n", `\n`) + `"}`, []string{"1 a private key"}},
		"public parts":          {"x.pem", "-----BEGIN CERTIFICATE-----\nQQ==\n-----END CERTIFICATE-----\n-----BEGIN PUBLIC KEY-----\n", nil},
		"manifest":              {"x.yaml", secret, []string{"2 `Secret`"}},
		"later document":        {"x.yml", "a: b\n---\n" + secret + "stringData:\n  a: hunter2\n", []string{"4 `Secret`"}},
		"quoted, with comment":  {"x.yaml", "kind: \"Secret\" # x\napiVersion: v1\n", []string{"1 `Secret`"}},
		"sealed":                {"x.yaml", "apiVersion: bitnami.com/v1alpha1\nkind: SealedSecret\n", []string{"2 `SealedSecret`"}},
		"JSON":                  {"x.json", `{"kind": "Secret", "apiVersion": "v1"}`, []string{"1 `Secret`"}},
		"list":                  {"x.yaml", "apiVersion: v1\nkind: List\nitems:\n  - apiVersion: v1\n    kind: Secret\n    metadata:\n      name: a\n", []string{"5 `Secret`"}},
		"inside a policy":       {"x.yaml", "kind: Policy\nspec:\n  objectDefinition:\n    kind: Secret\n    apiVersion: v1\n    data:\n      a: YQ==\n", []string{"4 `Secret`"}},
		"anchor":                {"x.yaml", "a: &a\n  apiVersion: v1\n  kind: Secret\nb: *a\n", []string{"3 `Secret`"}},
		"template":              {"templates/x.yaml", "{{- if .Values.on }}\napiVersion: v1\nkind: Secret\ndata:\n{{ toYaml .Values.x }}\n{{- end }}\n", []string{"3 `Secret`"}},
		"template after YAML":   {"x.yaml", secret + "---\n{{ x }}: {{ y }}: z\n---\nkind: SealedSecret\n", []string{"2 `Secret`", "8 `SealedSecret`"}},
		"generator":             {"kustomization.yaml", "resources: []\nsecretGenerator:\n  - name: a\n    literals:\n      - a=hunter2\n", []string{"3 generator"}},
		"generator, short name": {"Kustomization", "secretGenerator: [{name: a}]\n", []string{"1 generator"}},
		"generator as a file":   {"x.yaml", "apiVersion: builtin\nkind: SecretGenerator\nmetadata:\n  name: a\n", []string{"2 `SecretGenerator`"}},
		"rule about Secrets":    {"x.yaml", "kind: Limits\nspec:\n  refusedKinds:\n    - group: \"\"\n      kind: Secret\n", nil},
		"reference":             {"x.yaml", "kind: Policy\nspec:\n  ref:\n    apiVersion: v1\n    kind: Secret\n    name: a\n", nil},
		"external secret":       {"x.yaml", "apiVersion: external-secrets.io/v1\nkind: ExternalSecret\nspec:\n  target:\n    name: secret\n", nil},
		"description":           {"README.md", "Never write\n\nkind: Secret\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, e := range FindSecrets(fstest.MapFS{"top/in/" + c.file: &fstest.MapFile{Data: []byte(c.text)}}, "top") {
				if e.Code != "secrets.in-git" || e.File != "top/in/"+c.file || strings.Contains(fmt.Sprintf("%+v", *e), "hunter2") {
					t.Errorf("got %+v", *e)
				}
				what := strings.TrimSuffix(strings.TrimPrefix(e.Message, "the file holds "), ", which does not belong into Git")
				what = strings.TrimPrefix(strings.Replace(what, "a `secretGenerator`", "generator", 1), "a manifest of the kind ")
				got = append(got, fmt.Sprint(e.Line, " ", what))
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	if found := FindSecrets(fstest.MapFS{}, "addons"); found != nil {
		t.Errorf("a folder that is not there: %v", found)
	}
	dir := t.TempDir()
	if err := os.Symlink("/etc/passwd", dir+"/link.yaml"); err != nil {
		t.Fatal(err)
	}
	if found := FindSecrets(os.DirFS(dir), "."); len(found) != 1 || found[0].Code != invalid || found[0].File != "link.yaml" {
		t.Errorf("a link: %v", found)
	}
}

// Proves: SECRETS-75
func TestSecretsInRepository(t *testing.T) {
	set := build(t, nil)
	for _, file := range []string{"gitops-repos/base/operator/a.yaml", "addons/mine/k8s/a/templates/a.yaml"} {
		all := platform(t)
		all[file] = &fstest.MapFile{Data: []byte("apiVersion: v1\nkind: Secret\n")}
		_, err := Load(all, set)
		if found := fail.All(err); len(found) != 1 || found[0].Code != "secrets.in-git" || found[0].File != file || found[0].Line != 2 {
			t.Errorf("%s: got %v", file, err)
		}
	}
	all := platform(t)
	all["addons"] = &fstest.MapFile{Data: []byte("elsewhere"), Mode: fs.ModeSymlink}
	if _, err := Load(all, set); fail.Code(err) != invalid {
		t.Errorf("a link in place of `addons/`: got %v", err)
	}
}
