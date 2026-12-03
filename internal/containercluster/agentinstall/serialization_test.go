package agentinstall

import (
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets/material"
)

func TestTwoClusterPlanSerializesInstallationsOnlyGolden(t *testing.T) {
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
			if block.Implementation == InstallImplementation && !slices.Equal(block.Exclusive, []string{"container-cluster-install"}) {
				t.Fatal("installation does not hold context key", block)
			}
			if block.Implementation == MediaImplementation && len(block.Exclusive) != 0 {
				t.Fatal("media build is serialized", block)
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

// Two clusters whose nodes pull the release only from the image mirror this
// context manages and fills share no key, so they install side by side; one
// that pulls from the source, from a mirror the context does not manage, or
// through a proxy that does not bypass the mirror keeps the one-install key.
func TestInstallationsOnTheManagedMirrorShareNoKey(t *testing.T) {
	for name, catalog := range map[string]api.Catalog{
		"managed mirror":                    underTheManagedImageMirror(twoClusterCatalog(), ""),
		"managed mirror, proxy bypassed":    throughProxy(underTheManagedImageMirror(twoClusterCatalog(), ""), "203.0.113.0/24"),
		"managed mirror, everything bypass": throughProxy(underTheManagedImageMirror(twoClusterCatalog(), ""), "*"),
	} {
		for id, keys := range installKeys(t, catalog, 2) {
			if len(keys) != 0 {
				t.Errorf("%s: %s holds %v", name, id, keys)
			}
		}
	}
	for name, catalog := range map[string]api.Catalog{
		"source":                  twoClusterCatalog(),
		"external mirror":         underTheImageMirror(twoClusterCatalog()),
		"managed mirror, proxied": throughProxy(underTheManagedImageMirror(twoClusterCatalog(), ""), "*.example.test"),
		"source, proxied":         throughProxy(twoClusterCatalog(), "*"),
	} {
		for id, keys := range installKeys(t, catalog, 2) {
			if !slices.Equal(keys, []string{"container-cluster-install"}) {
				t.Errorf("%s: %s holds %v", name, id, keys)
			}
		}
	}
	physical := installKeys(t, underTheManagedImageMirror(physicalCatalog(), ""), 1)["cluster-install-metal"]
	if len(physical) != 3 || slices.Contains(physical, "container-cluster-install") {
		t.Errorf("a physical installation on the managed mirror holds %v, want its BMC media keys alone", physical)
	}
}

func TestTheBypassListReadsAsTheNodesClientsReadIt(t *testing.T) {
	for _, entry := range []struct {
		noProxy, host string
		bypassed      bool
	}{
		{"*", "mirror.example.test:5000", true},
		{"203.0.113.20", "203.0.113.20:5000", true},
		{"203.0.113.0/24", "203.0.113.20:5000", true},
		{"2001:db8::/32", "[2001:db8::20]:5000", true},
		{"example.test", "mirror.example.test:5000", true},
		{".example.test", "mirror.example.test", true},
		{".example.test", "example.test:5000", false},
		{"ample.test", "mirror.example.test:5000", false},
		{"198.51.100.0/24,.cluster.example.test", "203.0.113.20:5000", false},
		{"203.0.113.20", "mirror.example.test:5000", false},
	} {
		if got := bypassed(entry.noProxy, entry.host); got != entry.bypassed {
			t.Errorf("bypassed(%q, %q) = %v", entry.noProxy, entry.host, got)
		}
	}
}
