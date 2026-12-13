package v1alpha1

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestKindsFollowSpecification(t *testing.T) {
	index := readFixture(t, "../../specs/api/kinds.md")
	var expected []Kind
	for _, match := range regexp.MustCompile("(?m)^\\| \x60([A-Z]\\w+)\x60 \\| [^|]+\\| \\[").FindAllSubmatch(index, -1) {
		expected = append(expected, Kind(match[1]))
	}
	slices.Sort(expected)
	if len(expected) == 0 || !slices.Equal(Kinds(), expected) {
		t.Fatalf("kind index %v, registry %v", expected, Kinds())
	}
	for k, doc := range documents {
		if doc.spec.Name() != string(k)+"Spec" || doc.location == "" {
			t.Errorf("invalid registration for %s", k)
		}
	}
}

func exampleDocuments(t *testing.T) ([]Object, []Object) {
	t.Helper()
	const example = "../../examples/cloud-platform/"
	inputs := map[string][]byte{}
	var docs []Object
	for _, root := range []string{example + "input-files", example + "gitops-repos", "../../addons"} {
		err := filepath.WalkDir(root, func(file string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || (filepath.Ext(file) != ".yaml" && filepath.Ext(file) != ".yml") {
				return nil
			}
			var location Location
			switch root {
			case example + "input-files":
				inputs[file] = readFixture(t, file)
				return nil
			case example + "gitops-repos":
				if entry.Name() != "metadata.yaml" && entry.Name() != "replay.yaml" {
					return nil
				}
				location = Layer
			case "../../addons":
				if entry.Name() != "addon.yaml" {
					return nil
				}
				location = Package
			}
			objects, err := Decode(readFixture(t, file))
			if err != nil {
				t.Errorf("%s: %v", file, err)
				return nil
			}
			if len(objects) != 1 || objects[0].Kind.Location() != location {
				t.Errorf("unexpected object in %s", file)
			}
			docs = append(docs, objects...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	blueprint, err := DecodeBlueprint(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return blueprint, docs
}

func TestExampleDocuments(t *testing.T) {
	blueprint, docs := exampleDocuments(t)
	if err := ValidateBlueprint(blueprint, docs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range blueprint {
		if o.Kind == GitRepository && o.Metadata.Name == Blueprint {
			found = true
		}
		if o.Kind == MachineInstallProfile && o.Metadata.Name == "rhel-ceph-node" {
			profile := o.Spec.(*MachineInstallProfileSpec)
			if profile.EgressProfileRef != "" || len(profile.NTP) != 2 {
				t.Error("the explicit null must suppress the proxy but inherit NTP")
			}
		}
	}
	if !found {
		t.Error("missing blueprint repository")
	}
	t.Logf("%d input objects and %d package/layer documents", len(blueprint), len(docs))
	for _, o := range append(docs, blueprint...) {
		for format, encode := range map[string]func() ([]byte, error){
			"JSON": func() ([]byte, error) { return json.Marshal(o) },
			"YAML": o.YAML,
		} {
			encoded, err := encode()
			if err != nil {
				t.Fatalf("%s %s: %v", o.Identity(), format, err)
			}
			decoded, err := Decode(encoded)
			if err != nil {
				t.Errorf("%s %s: %v", o.Identity(), format, err)
				continue
			}
			if len(decoded) != 1 || !reflect.DeepEqual(o, decoded[0]) {
				t.Errorf("%s changed on %s round trip", o.Identity(), format)
			}
		}
	}
}

func TestSpecDocuments(t *testing.T) {
	files, err := filepath.Glob("../../specs/*/*.md")
	if err != nil {
		t.Fatal(err)
	}
	fence := regexp.MustCompile("(?s)\x60\x60\x60ya?ml\\n(.*?)\x60\x60\x60")
	var checked int
	for _, file := range files {
		for _, m := range fence.FindAllSubmatch(readFixture(t, file), -1) {
			doc := string(m[1])
			if !strings.Contains(doc, "apiVersion: bootwright.io/") {
				continue
			}
			objects, err := Decode(m[1])
			if err != nil {
				t.Errorf("%s: %v", file, err)
				continue
			}
			if filepath.Base(file) == "yaml.md" {
				out, err := objects[0].YAML()
				if err != nil || string(out) != doc {
					t.Errorf("YAML-S1: example differs from writer output (%v)\n%s", err, out)
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no specification examples found")
	}
	t.Logf("%d specification examples", checked)
}
