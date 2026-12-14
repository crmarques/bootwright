package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
)

func TestDirectAndExternalDelivery(t *testing.T) {
	ctx := t.Context()
	read := func(dir string) []desiredstate.SourceFile {
		t.Helper()
		src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/"+dir)
		if err != nil {
			t.Fatal(err)
		}
		return src.Files
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	var base []desiredstate.SourceFile
	for _, f := range read("cloud-platform/input-files") {
		path := f.Path()
		if strings.HasPrefix(path, "addon-bindings/") && !strings.HasPrefix(path, "addon-bindings/ceph-") {
			continue
		}
		if slices.ContainsFunc([]string{"git/", "gitops/", "fleets/", "clusters/hub-", "infra/machines/hub-", "infra/providers/kubevirt-", "secrets/git.yaml", "clusters/ceph-stretch/gitlab-buckets/"}, func(prefix string) bool { return strings.HasPrefix(path, prefix) }) {
			continue
		}
		base = append(base, f)
	}
	for _, mode := range []string{"direct", "transfer"} {
		t.Run(mode, func(t *testing.T) {
			files := append(slices.Clone(base), read("delivery/"+mode)...)
			b, err := blueprint.Resolve(ctx, files, catalog)
			if err != nil {
				t.Fatal(err)
			}
			p, err := Build(b, &api.TargetSet{Kind: api.AddonBinding, Names: []string{"cert-manager"}}, false)
			if err != nil {
				t.Fatal(err)
			}
			actions := map[string]int{}
			for _, s := range p.Steps {
				actions[s.Action]++
				if mode == "transfer" {
					switch s.Action {
					case "authorize":
						if actions["stage"] != 1 || actions["publish"] != 0 {
							t.Fatal("wrong stage order")
						}
					case "publish":
						if actions["reconcile"] == 0 || !slices.Contains(s.Needs, s.ID+"/stage") {
							t.Fatal("premature publication")
						}
					case "activate":
						if actions["publish"] != 1 {
							t.Fatal("premature activation")
						}
					}
				}
			}
			if mode == "direct" && (actions["direct"] == 0 || actions["publish"] > 0 || actions["authorize"] > 0) {
				t.Fatal(actions)
			}
			if mode == "transfer" && (actions["reconcile"] == 0 || actions["stage"] != 1 || actions["publish"] != 1 || actions["authorize"] != 1 || actions["direct"] > 0) {
				t.Fatal(actions)
			}
		})
	}
}
