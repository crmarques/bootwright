package v1alpha1

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// yamlField indents an authored block without re-encoding its scalar values.
func yamlField(name, block string) string {
	block = strings.Trim(block, "\n")
	if block == "{}" || block == "[]" {
		return name + ": " + block
	}
	lines := strings.Split(block, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = "  " + line
		}
	}
	return name + ":\n" + strings.Join(lines, "\n")
}

func wire(kind Kind, spec string) []byte {
	return namedWire(kind, "test", spec)
}

func namedWire(kind Kind, name, spec string) []byte {
	return []byte(`apiVersion: ` + APIVersion + `
kind: ` + string(kind) + `
metadata:
  name: ` + name + `

` + yamlField("spec", spec) + "\n")
}

// OBJECTS-1 through OBJECTS-7 and INPUT-7. The diagnostic may be logged.
func TestRejectMalformedInput(t *testing.T) {
	good := string(wire(Secret, "type: token"))
	const domains = `domains:
  base: example.test`
	for name, data := range map[string]string{
		"empty":          "",
		"malformed":      "[hidden-value", // Deliberately unclosed flow sequence.
		"version":        strings.Replace(good, APIVersion, "hidden-value", 1),
		"kind":           strings.Replace(good, "Secret", "hidden-value", 1),
		"identity":       strings.Replace(good, "name: test", "name: Test", 1),
		"key":            good + "\nhidden-value: x",
		"secret":         good + "  value: hidden-value\n",
		"case":           strings.Replace(good, "type:", "Type:", 1),
		"duplicate":      good + "  type: hidden-value\n",
		"alias":          strings.Replace(good, "name: test", "name: &alias test\n\n  labels:\n    x: *alias", 1),
		"merge":          strings.Replace(good, "type: token", "<<:\n    type: token", 1),
		"tag":            strings.Replace(good, "token", "!custom hidden-value", 1),
		"wrong tag":      strings.Replace(good, "spec:", "spec: !!str", 1),
		"multiple":       good + "\n---\n" + string(wire(Environment, domains)),
		"unknown nested": string(wire(Environment, domains+"\n  hidden-value: x")),
		"reserved":       strings.Replace(good, "name: test", "name: test\n\n  labels:\n    sub.bootwright.io/name: x", 1),
		"required":       string(wire(GitRepository, "serverRef: git\nproject: null")),
		"boolean":        string(wire(GitRepository, "serverRef: git\nproject: false")),
		"date":           string(wire(GitRepository, "serverRef: git\nproject: 2024-01-01")),
		"nonfinite": string(wire(AddonBinding, `
addon:
  name: app
  version: v1

targets:
  kind: Machine
  names:
    - test

inputs:
  values:
    count: .inf
`)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(data)); err == nil || strings.Contains(err.Error(), "hidden-value") {
				t.Fatal("expected a redacted diagnostic")
			}
		})
	}
}

func environmentWith(defaults string) []byte {
	return wire(Environment, `domains:
  base: example.test

`+yamlField("defaults", defaults))
}

// ENVIRONMENT-5 through ENVIRONMENT-12. Resolve after reading the entire tree.
func TestBlueprintDefaults(t *testing.T) {
	original := wire(GitRepository, `
project: group/test
branch: null
syncBack: {}
`)
	files := map[string][]byte{
		"docs/readme.md": []byte("not YAML"),
		"a.yml":          bytes.Clone(original),
		"b.yaml": environmentWith(`
GitRepository:
  serverRef: source
  branch: main

  syncBack:
    interval: 5m

Machine:
  siteRef: west
`),
	}
	out, err := DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Kind != Environment || out[1].Kind != GitRepository {
		t.Fatal("unexpected objects or order")
	}
	repo := out[1].Spec.(*GitRepositorySpec)
	if repo.ServerRef != "source" || repo.Branch != "" || repo.SyncBack == nil || repo.SyncBack.Interval != "5m" || !bytes.Equal(files["a.yml"], original) {
		t.Fatal("failed to inherit only missing fields or modified authored bytes")
	}
	files["a.yml"] = wire(AddonBinding, `
addon:
  name: app
  version: v1

targets:
  kind: Machine
  names:
    - one

inputs:
  values: {}

dependsOn:
  sameTargetRefs: []
`)
	files["b.yaml"] = environmentWith(`
AddonBinding:
  inputs:
    values:
      verification: unverified

  dependsOn:
    sameTargetRefs:
      - other
`)
	out, err = DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	b := out[0].Spec.(*AddonBindingSpec)
	if len(b.Inputs.Values) != 0 || len(b.DependsOn.SameTargetRefs) != 0 {
		t.Fatal("a map or list was merged")
	}
}

func TestBlueprintBoundaries(t *testing.T) {
	env := environmentWith("{}")
	for name, files := range map[string]map[string][]byte{
		"missing environment": {"readme.txt": env},
		"two environments":    {"a.yaml": env, "b.yml": env},
		"wrong location":      {"a.yaml": env, "b.yml": wire(Addon, "{}")},
		"duplicate":           {"a.yml": env, "b.yaml": wire(Secret, "type: token"), "c.yml": wire(Secret, "type: token")},
		"shared cluster name": {"a.yml": env, "b.yml": wire(CephCluster, "{}"), "c.yml": wire(OpenShiftCluster, "{}")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeBlueprint(files)
			if err == nil {
				t.Fatal("accepted invalid blueprint")
			}
			if (name == "duplicate" || name == "shared cluster name") && !strings.Contains(err.Error(), "duplicate") {
				t.Fatal(err)
			}
		})
	}
}

// Proves: MACHINES-20
func TestRefuseUnsafeOrInvalidDefaults(t *testing.T) {
	for _, d := range []string{
		`Fleet:
  hubs:
    passiveClusterRefs:
      - east
      - east`,
		"Environment: {}",
		"Addon: {}",
		`GitRepository:
  namespace: test`,
		`Machine:
  hardware:
    dataDisks:
      - onInstall: metadataClear`,
		`Machine:
  hardware:
    rootDisk:
      onInstall: overwrite`,
		`Machine:
  hardware:
    rootDisk:
      onRemoval: logicalOverwrite`,
		`Proxy:
  external:
    tls:
      verification: unverified`,
		`BareMetalHost:
  bmc:
    virtualMedia:
      verification: unverified`,
		`BareMetalHost:
  bmc:
    virtualMedia:
      restoreVerification: true`,
		`GitOpsBinding:
  access:
    kinds:
      - group: apps
        kind: Deployment`,
	} {
		if _, err := Decode(environmentWith(d)); err == nil || !strings.Contains(err.Error(), "spec.defaults") {
			t.Errorf("invalid default %s: %v", d, err)
		}
	}
}

func TestStructuralSchema(t *testing.T) {
	all, err := JSONSchema("")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OneOf []schema `json:"oneOf"`
	}
	if err := json.Unmarshal(all, &doc); err != nil || len(doc.OneOf) != len(Kinds()) {
		t.Fatal("missing schema variants", err)
	}
	for i, v := range doc.OneOf {
		props := v["properties"].(schema)
		name := props["kind"].(schema)["const"].(string)
		if name != string(Kinds()[i]) || v["additionalProperties"] != false || props["spec"].(schema)["additionalProperties"] != false {
			t.Error("unexpected schema for", name)
		}
	}
	one, err := JSONSchema(Secret)
	if err != nil || !bytes.Contains(one, []byte(`"const":"Secret"`)) || bytes.Contains(one, []byte(`"const":"Machine"`)) {
		t.Fatal("wrong kind filter", err)
	}
	if _, err := JSONSchema("Missing"); err == nil {
		t.Fatal("accepted an unknown kind")
	}
}
