package delivery

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func TestFleetMembers(t *testing.T) {
	files, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(t.Context(), files.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	k := &api.KubernetesStep{Target: &api.TargetFacts{Facts: []string{"members"}}}
	for _, o := range b.Objects {
		if o.Kind != api.Fleet {
			continue
		}
		run := api.Run{Target: o}
		vals, err := inputs(b, run, "test", k, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		c := Candidate{Path: "policy/fleets/cloud/peer", Renderer: "helm", Files: map[string][]byte{}}
		if err := c.write("values.yaml", map[string]any{"policy": vals}); err != nil {
			t.Fatal(err)
		}
		data := c.Files[c.Path+"/values.yaml"]
		if !strings.Contains(string(data), "- ocp-east\n      - ocp-west") || bytes.Contains(data, []byte("hub-")) {
			t.Fatal(string(data))
		}
		schema := []byte(`{"properties":{"target":{"properties":{"members":{"minItems":2,"maxItems":2}}}}}`)
		for _, names := range [][]string{{"east"}, {"east", "west", "south"}} {
			vals["target"].(map[string]any)["members"] = names
			if err := checkChoices(schema, nil, vals); err == nil {
				t.Fatal("accepted wrong member count", names)
			}
		}
		if _, err := inputs(b, run, "test", k, false, nil); err == nil {
			t.Fatal("encoded roster as a scalar")
		}
		return
	}
	t.Fatal("missing Fleet")
}
