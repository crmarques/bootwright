package delivery

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func TestOperatorContent(t *testing.T) {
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
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		if binding.BindingRef != "governance-quotas" {
			continue
		}
		step := run.Package.Flow[0]
		c, err := Prepare(b, binding, step)
		if err != nil {
			t.Fatal(err)
		}
		common := "quotas/common/content/kustomization.yaml"
		target := c.Path + "/kustomization.yaml"
		if len(c.Files) != 3 || !bytes.Contains(c.Files[common], []byte("kind: Component")) || !bytes.Contains(c.Files[target], []byte("../../../common/content")) {
			t.Fatal(c.Path)
		}
		tree := map[string][]byte{"quotas/metadata.yaml": c.Files["quotas/metadata.yaml"], common: []byte("operator edit"), target: []byte("target edit")}
		chosen, err := c.Resolve(IndexLayer(tree), false)
		if err != nil || !chosen.Existing || string(chosen.Files[target]) != "target edit" || string(chosen.Files[common]) != "operator edit" {
			t.Fatal(err)
		}
		delete(tree, target)
		if _, err := c.Resolve(IndexLayer(tree), true); err == nil {
			t.Fatal("regenerated previously published folder")
		}
		chosen, err = c.Resolve(IndexLayer(tree), false)
		if err != nil || chosen.Existing || string(chosen.Files[common]) != "operator edit" || !bytes.Equal(chosen.Files[target], c.Files[target]) {
			t.Fatal(err)
		}
		tree["quotas/metadata.yaml"] = []byte(strings.Replace(string(c.Files["quotas/metadata.yaml"]), "name: git-content\n", "name: different\n", 1))
		if _, err := c.Resolve(IndexLayer(tree), false); err == nil {
			t.Fatal("accepted another package")
		}
		run.Binding.GitOps.PerCluster = nil
		c, err = Prepare(b, binding, step)
		if err != nil || c.Path != "quotas" || len(c.Files) != 1 || c.Files["quotas/.gitkeep"] == nil {
			t.Fatal("plain path", err)
		}
		return
	}
	t.Fatal("repository binding missing")
}

func TestNetworkAllocationDrift(t *testing.T) {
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
	for _, binding := range b.Bindings {
		run := b.Runs[binding.ID()]
		if binding.BindingRef != "node-networks" {
			continue
		}
		step := run.Package.Flow[0]
		c, err := Prepare(b, binding, step)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Resolve(IndexLayer(c.Files), true); err != nil {
			t.Fatal(err)
		}
		key := c.Path + "/values.yaml"
		changed := map[string][]byte{}
		for path, data := range c.Files {
			changed[path] = data
		}
		changed[key] = bytes.ReplaceAll(c.Files[key], []byte("br-ex"), []byte("br-other"))
		if _, err := c.Resolve(IndexLayer(changed), true); err == nil || !strings.Contains(err.Error(), "network inputs") {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("missing network binding")
}
