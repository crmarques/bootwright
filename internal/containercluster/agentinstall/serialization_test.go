package agentinstall

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/material"
)

func TestTwoClusterPlanHoldsNoInstallationKeyGolden(t *testing.T) {
	objects := singleNodeCatalog().Objects()
	objects = append(objects, guest("other-01", "198.51.100.22"), cluster("other",
		installSelection(endpoints("198.51.100.22", "198.51.100.22", "198.51.100.22", "node")),
		node("master-0", "controlPlane", "other-01", "master-0.other.lab.example.test")))
	catalog := api.NewCatalog(objects)
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}}
	type blockView struct {
		Exclusive []string `json:"exclusive"`
		ID        string   `json:"id"`
	}
	var blocks []blockView
	for _, capability := range []interface {
		Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error)
	}{
		NewMedia(nil, material.AuthorizedKey), NewInstall(nil),
	} {
		plan, err := capability.Plan(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range plan.Definitions {
			if len(block.Exclusive) != 0 {
				t.Fatal("a block of a cluster on virtual nodes is serialized", block)
			}
			blocks = append(blocks, blockView{block.Exclusive, block.ID})
		}
	}
	if len(blocks) != 4 {
		t.Fatal("two clusters did not contribute four blocks", blocks)
	}
	canonical, err := reconciliation.Freeze(struct {
		Blocks []blockView `json:"blocks"`
	}{blocks}, "cluster schedule")
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "plan-two-clusters", canonical, false)
}

func twoClusterCatalog() api.Catalog {
	objects := singleNodeCatalog().Objects()
	return api.NewCatalog(append(objects, guest("other-01", "198.51.100.22"), cluster("other",
		installSelection(endpoints("198.51.100.22", "198.51.100.22", "198.51.100.22", "node")),
		node("master-0", "controlPlane", "other-01", "master-0.other.lab.example.test"))))
}

func throughProxy(catalog api.Catalog, noProxy ...string) api.Catalog {
	objects := catalog.Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			objects[i] = object.WithSpec(object.Spec().WithPath(api.MapValue(text("proxyRef", "egress"), field("noProxy", api.StringList(noProxy...))), "install", "proxy"))
		}
	}
	return api.NewCatalog(append(objects, api.NewObject(api.Proxy, "egress", api.Value{},
		api.MapValue(text("management", "external"), field("connection", api.MapValue(text("httpProxy", "http://proxy.example.test:3128")))))))
}

func authoredReleaseSource(catalog api.Catalog, source, policy, mirror string) api.Catalog {
	objects := catalog.Objects()
	for i, object := range objects {
		if object.Kind() == api.OpenShiftCluster {
			entry := api.MapValue(text("source", source), field("mirrors", api.StringList(mirror)), text("sourcePolicy", policy))
			objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(entry), "install", "registries", "imageDigestSources"))
		}
	}
	return api.NewCatalog(objects)
}

func installKeys(t *testing.T, catalog api.Catalog, clusters int) map[string][]string {
	t.Helper()
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, State: compilation.NewState(catalog, catalog, nil),
		Controller: "controller", Context: lifecycle.ContextIdentity{Name: testContext}}
	plan, err := NewInstall(nil).Plan(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string][]string{}
	for _, block := range plan.Definitions {
		keys[block.ID] = block.Exclusive
	}
	if len(keys) != clusters {
		t.Fatal("each cluster did not contribute one installation", keys)
	}
	return keys
}

// No installation holds a context-wide key, wherever its nodes pull the
// release from: the graph alone orders clusters, and a physical installation
// holds only the media keys of its own BMCs.
func TestInstallationsHoldNoContextKey(t *testing.T) {
	for name, catalog := range map[string]api.Catalog{
		"source":                         twoClusterCatalog(),
		"source, proxied":                throughProxy(twoClusterCatalog(), "*"),
		"external mirror":                underTheImageMirror(twoClusterCatalog()),
		"managed mirror":                 underTheManagedImageMirror(twoClusterCatalog(), ""),
		"managed mirror, proxied":        throughProxy(underTheManagedImageMirror(twoClusterCatalog(), ""), "*.example.test"),
		"managed mirror, proxy bypassed": throughProxy(underTheManagedImageMirror(twoClusterCatalog(), ""), "203.0.113.0/24"),
		"managed mirror, authored source contacted": authoredReleaseSource(underTheManagedImageMirror(twoClusterCatalog(), ""),
			"quay.io/openshift-release-dev", "AllowContactingSource", "203.0.113.20:5000/ocp"),
	} {
		for id, keys := range installKeys(t, catalog, 2) {
			if len(keys) != 0 {
				t.Errorf("%s: %s holds %v", name, id, keys)
			}
		}
	}
	objects := append(physicalCatalog().Objects(),
		server("iron-01", "198.51.100.51", "aa:bb:cc:dd:ee:11"),
		server("iron-02", "198.51.100.52", "aa:bb:cc:dd:ee:12"),
		server("iron-03", "198.51.100.53", "aa:bb:cc:dd:ee:13"),
		cluster("iron",
			installSelection(
				endpoints("198.51.100.30", "198.51.100.30", "198.51.100.31", "external"),
				field("platform", api.MapValue(field("baremetal", api.MapValue()))),
			),
			node("master-0", "controlPlane", "iron-01", "master-0.iron.lab.example.test"),
			node("master-1", "controlPlane", "iron-02", "master-1.iron.lab.example.test"),
			node("master-2", "controlPlane", "iron-03", "master-2.iron.lab.example.test")))
	physical := installKeys(t, api.NewCatalog(objects), 2)
	metal, iron := physical["cluster-install-metal"], physical["cluster-install-iron"]
	if len(metal) != 3 || len(iron) != 3 || slices.ContainsFunc(metal, func(key string) bool { return slices.Contains(iron, key) }) {
		t.Errorf("physical installations hold %v and %v, want each its own BMC media keys alone", metal, iron)
	}
	for _, keys := range [][]string{metal, iron} {
		for _, key := range keys {
			if !strings.HasPrefix(key, "bmc-media:") {
				t.Errorf("physical installation key %q is not a BMC media key", key)
			}
		}
	}
}
