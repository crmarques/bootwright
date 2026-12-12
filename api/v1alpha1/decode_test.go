package v1alpha1

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func wire(kind Kind, spec string) []byte {
	return []byte("apiVersion: " + APIVersion + "\nkind: " + string(kind) + "\nmetadata: {name: test}\nspec: " + spec + "\n")
}

// OBJECTS-1 through OBJECTS-7 and INPUT-7. The diagnostic may be logged.
func TestRejectMalformedInput(t *testing.T) {
	good := string(wire(Secret, "{type: token}"))
	for name, data := range map[string]string{
		"empty":          "",
		"malformed":      "[hidden-value",
		"version":        strings.Replace(good, APIVersion, "hidden-value", 1),
		"kind":           strings.Replace(good, "Secret", "hidden-value", 1),
		"identity":       strings.Replace(good, "name: test", "name: Test", 1),
		"key":            good + "hidden-value: x",
		"secret":         strings.Replace(good, "token", "token, value: hidden-value", 1),
		"case":           strings.Replace(good, "type:", "Type:", 1),
		"duplicate":      strings.Replace(good, "token", "token, type: hidden-value", 1),
		"alias":          strings.Replace(good, "name: test", "name: &alias test, labels: {x: *alias}", 1),
		"merge":          strings.Replace(good, "type: token", "<<: {type: token}", 1),
		"tag":            strings.Replace(good, "token", "!custom hidden-value", 1),
		"wrong tag":      strings.Replace(good, "{type: token}", "!!str {type: token}", 1),
		"multiple":       good + "---\n" + string(wire(Environment, "{domains: {base: example.test}}")),
		"unknown nested": string(wire(Environment, "{domains: {base: example.test, hidden-value: x}}")),
		"reserved":       strings.Replace(good, "name: test", "name: test, labels: {sub.bootwright.io/name: x}", 1),
		"required":       string(wire(GitRepository, "{serverRef: git, project: null}")),
		"boolean":        string(wire(GitRepository, "{serverRef: git, project: false}")),
		"date":           string(wire(GitRepository, "{serverRef: git, project: 2024-01-01}")),
		"nonfinite":      string(wire(AddonBinding, "{addon: {name: app, version: v1}, targets: {kind: Machine, names: [test]}, inputs: {values: {count: .inf}}}")),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(data)); err == nil || strings.Contains(err.Error(), "hidden-value") {
				t.Fatal("expected a redacted diagnostic")
			}
		})
	}
}

func environmentWith(defaults string) []byte {
	return wire(Environment, "{domains: {base: example.test}, defaults: "+defaults+"}")
}

// ENVIRONMENT-5 through ENVIRONMENT-12. Resolve after reading the entire tree.
func TestBlueprintDefaults(t *testing.T) {
	original := wire(GitRepository, "{project: group/test, branch: null, syncBack: {}}")
	files := map[string][]byte{
		"docs/readme.md": []byte("not YAML"),
		"a.yml":          bytes.Clone(original),
		"b.yaml":         environmentWith("{GitRepository: {serverRef: source, branch: main, syncBack: {interval: 5m}}, Machine: {site: west}}"),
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
	files["a.yml"] = wire(AddonBinding, "{addon: {name: app, version: v1}, targets: {kind: Machine, names: [one]}, inputs: {values: {}}, afterRefs: []}")
	files["b.yaml"] = environmentWith("{AddonBinding: {inputs: {values: {verification: unverified}}, afterRefs: [other]}}")
	out, err = DecodeBlueprint(files)
	if err != nil {
		t.Fatal(err)
	}
	b := out[0].Spec.(*AddonBindingSpec)
	if len(b.Inputs.Values) != 0 || len(b.AfterRefs) != 0 {
		t.Fatal("a map or list was merged")
	}
}

func TestBlueprintBoundaries(t *testing.T) {
	env := environmentWith("{}")
	for name, files := range map[string]map[string][]byte{
		"missing environment": {"readme.txt": env},
		"two environments":    {"a.yaml": env, "b.yml": env},
		"wrong location":      {"a.yaml": env, "b.yml": wire(Addon, "{}")},
		"duplicate":           {"a.yml": env, "b.yaml": wire(Secret, "{type: token}"), "c.yml": wire(Secret, "{type: token}")},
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

func TestRefuseUnsafeOrInvalidDefaults(t *testing.T) {
	for _, d := range []string{
		"{Fleet: {hubs: {passiveClusterRefs: [east, east]}}}",
		"{Environment: {}}", "{Addon: {}}", "{GitRepository: {namespace: test}}",
		"{Machine: {hardware: {dataDisks: [{onInstall: metadataClear}]}}}",
		"{Machine: {hardware: {rootDisk: {onRemoval: logicalOverwrite}}}}",
		"{Proxy: {connection: {tlsVerification: unverified}}}",
		"{GitOpsBinding: {access: {kinds: [{group: apps, kind: Deployment}]}}}",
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
