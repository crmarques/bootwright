package v1alpha1

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestAuthoredSources(t *testing.T) {
	files := map[string][]byte{
		"environment.yaml": environmentWith(`GitRepository:
  serverRef: shared
  branch: main

NTPServer:
  managed:
    upstreamSources:
      - time.example.test`),
		"layer.yaml": wire(GitRepository, `project: platform/apps
branch: null # Keep the table default`),
		"remote.yaml": namedWire(NTPServer, "remote", `external:
  address: time.example.test`),
		"local.yaml": namedWire(NTPServer, "local", `managed:
  machineRef: controller

  endpoints:
    - name: clients
      addressRef: ip`),
		"config.yaml": wire(MachineNetworkConfig, `nmstate:
  interfaces:
    - name: eth0
      type: ethernet`),
	}
	b, err := ResolveBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		identity, path, file, source string
		inherited, suppressed        bool
	}{
		{"GitRepository/test", "spec.serverRef", "environment.yaml", "spec.defaults.GitRepository.serverRef", true, false},
		{"GitRepository/test", "spec.branch", "layer.yaml", "spec.branch", false, true},
		{"NTPServer/local", "spec.managed.upstreamSources[0]", "environment.yaml", "spec.defaults.NTPServer.managed.upstreamSources[0]", true, false},
		{"MachineNetworkConfig/test", `spec.nmstate["interfaces"][0]["name"]`, "config.yaml", `spec.nmstate["interfaces"][0]["name"]`, false, false},
	} {
		got, ok := b.Origin(tc.identity, tc.path)
		if !ok || got.File != tc.file || got.Line <= 0 || got.Path != tc.source || got.Inherited != tc.inherited || got.Suppressed != tc.suppressed {
			t.Errorf("%s %s origin %+v", tc.identity, tc.path, got)
		}
	}
	if _, ok := b.Origin("NTPServer/remote", "spec.managed"); ok {
		t.Fatal("default activated the other service mode")
	}
	err = b.Locate(&ObjectProblem{Identity: "GitRepository/test", Field: "spec.serverRef", Cause: errors.New("invalid inherited reference")})
	var issue *InputIssue
	want, _ := b.Origin("GitRepository/test", "spec.serverRef")
	if !errors.As(err, &issue) || issue.File != want.File || issue.Line != want.Line || issue.Field != want.Path {
		t.Fatalf("wrong inherited reference location: %v", err)
	}
	original := bytes.Clone(files["layer.yaml"])
	files["layer.yaml"][0] = '?'
	b.Source("layer.yaml")[1] = '?'
	if !bytes.Equal(original, b.Source("layer.yaml")) {
		t.Fatal("lost original comments or suppression")
	}
}

func TestOriginInDiagnostic(t *testing.T) {
	_, err := DecodeBlueprint(map[string][]byte{
		"defaults.yaml": environmentWith(`Secret:
  generate:
    bytes: 8`),
		"token.yaml": wire(Secret, "type: token"),
	})
	for _, part := range []string{"token.yaml", "defaults.yaml", "line ", "spec.defaults.Secret.generate.bytes"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %s in %v", part, err)
		}
	}
}

func TestExplicitSettings(t *testing.T) {
	for _, field := range []string{
		"GitOpsBinding:\n  destination: null",
		"AddonBinding:\n  direct: null",
		"Registry:\n  external:\n    url: https://registry.example.test",
	} {
		if _, err := Decode(environmentWith(field)); err == nil {
			t.Errorf("inherited %s", field)
		}
	}
}

func schemaSpec(t *testing.T, k Kind, view SchemaView) schema {
	t.Helper()
	data, err := SchemaFor(k, view)
	if err != nil {
		t.Fatal(err)
	}
	var root struct{ OneOf []schema }
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	doc := root.OneOf[0]
	if len(doc["required"].([]any)) != 4 {
		t.Fatal("incomplete envelope")
	}
	return doc["properties"].(schema)["spec"].(schema)
}

func TestSchemaViews(t *testing.T) {
	if _, err := SchemaFor(Secret, "unknown"); err == nil {
		t.Fatal("accepted unknown view")
	}
	for _, view := range []SchemaView{Authored, Effective} {
		addon := schemaSpec(t, Addon, view)
		flow := addon["properties"].(schema)["flow"].(schema)["items"].(schema)
		step := flow["properties"].(schema)["k8s"].(schema)["anyOf"].([]any)[0].(schema)
		if step["if"].(schema)["required"].([]any)[0] != "secrets" || step["then"].(schema)["properties"].(schema)["applyBy"].(schema)["const"] != "bootwright" {
			t.Errorf("%s permits Git-delivered Secret inputs", view)
		}
		repo := schemaSpec(t, GitRepository, view)
		fields := repo["required"].([]any)
		if !slices.Contains(fields, any("project")) || slices.Contains(fields, any("serverRef")) != (view == Effective) {
			t.Fatalf("%s repository requirements %v", view, fields)
		}
		grant := schemaSpec(t, GitOpsBinding, view)
		for _, name := range []string{"destination", "engineRef", "repositoryRef", "access"} {
			if !slices.Contains(grant["required"].([]any), any(name)) {
				t.Fatalf("%s missing %s", view, name)
			}
		}
		destination := grant["properties"].(schema)["destination"].(schema)
		kinds := destination["properties"].(schema)["kind"].(schema)["enum"].([]any)
		if !slices.Equal(kinds, []any{"OpenShiftCluster", "Fleet"}) {
			t.Fatalf("destinations %v", kinds)
		}
		if len(schemaSpec(t, NTPServer, view)["oneOf"].([]any)) != 2 {
			t.Fatal("missing service alternatives")
		}
		raw, err := SchemaFor(SessionAccessPolicy, view)
		if err != nil || bytes.Contains(raw, []byte(`"anyOf"`)) {
			t.Fatalf("policy accepts null: %v", err)
		}
	}
}
