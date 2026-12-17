package providers

import (
	"context"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

// The tracked example binds its clusters to the vendor registries through
// external Registry objects and declares no managed Registry.
// Proves: SERVICES-69, SERVICES-S15, OPENSHIFT-13, CEPH-41
func TestDescriptorRegistriesMakeAConnectedInstall(t *testing.T) {
	rt, p := cloudRuntime(t)
	for _, s := range p.Steps {
		if strings.HasPrefix(s.Object, "Registry/") {
			t.Fatalf("a descriptor Registry has a lifecycle step: %s", s.ID)
		}
	}
	direct := func(id string, route api.ImageRoute) {
		t.Helper()
		if len(route.Attempts) != 1 || route.Attempts[0].Repository != route.Origin {
			t.Fatalf("%s: route %s is not a direct pull from its Registry: %+v", id, route.Origin, route.Attempts)
		}
		registry, ok := rt.index["Registry/"+route.Attempts[0].RegistryRef].Spec.(*api.RegistrySpec)
		if !ok || registry.External == nil || route.Attempts[0].CredentialsRef != registry.External.CredentialsRef {
			t.Fatalf("%s: route %s does not carry its Registry's own login", id, route.Origin)
		}
	}
	clusters, ceph := 0, 0
	for _, o := range rt.b.Objects {
		id := o.Identity()
		switch spec := o.Spec.(type) {
		case *api.OpenShiftClusterSpec:
			clusters++
			routes := rt.b.ImageSources[id]
			if len(routes) == 0 {
				t.Fatalf("%s binds no Registry", id)
			}
			for _, route := range routes {
				direct(id, route)
			}
			if len(rt.managedMirrors(id)) != 0 || len(rt.mirroredReleases(id, o.Metadata.Name, spec)) != 0 {
				t.Fatalf("%s selects a release mirror", id)
			}
			keys := map[string]bool{}
			rt.openshiftToolKeys(keys, &engine.State{}, id, spec)
			for key := range keys {
				if strings.HasPrefix(key, ocMirror+"/") {
					t.Fatalf("%s requires the mirror tool: %s", id, key)
				}
			}
			d := clusterInstall{runtime: rt, name: o.Metadata.Name, spec: spec,
				explain: func(context.Context, string, ...string) ([]byte, error) {
					t.Fatal("asked the installer about the source policy")
					return nil, nil
				},
				mirror: mirrorHooks{
					tool: func(string) (string, error) { t.Fatal("prepared the mirror tool"); return "", nil },
					run: func(context.Context, runner.ReleaseMirror) ([]runner.MirrorSource, error) {
						t.Fatal("copied a release")
						return nil, nil
					},
					reader: func(runner.RegistryLogin) mirrorReader { t.Fatal("read a mirror"); return nil },
					registry: func(string) (registryWriter, plan.Step, engine.Record, error) {
						t.Fatal("opened a fill window")
						return nil, plan.Step{}, engine.Record{}, nil
					},
				}}
			if err := d.copyReleases(t.Context()); err != nil {
				t.Fatal(err)
			}
			listed, err := d.sourcePolicySupport(t.Context(), routes, "/catalog/openshift-install", engine.ToolPin{})
			if err != nil || listed {
				t.Fatal(listed, err)
			}
			read := func(ref string) (map[string][]byte, error) {
				return map[string][]byte{"username": []byte("fixture"), "password": []byte("synthetic")}, nil
			}
			sources, bindings, trust, err := installerRoutes(routes, listed, spec.Install.PullSecretRef, nil, map[string][]byte{}, read)
			if err != nil || len(sources) != 0 || len(trust) != 0 {
				t.Fatalf("%s: imageDigestSources %v, trust %v, %v", id, sources, trust, err)
			}
			for _, binding := range bindings {
				if binding["credentialsRef"] == spec.Install.PullSecretRef || binding["host"] == "quay.io" {
					t.Fatalf("%s: the release pull secret is bound twice: %v", id, binding)
				}
			}
		case *api.CephClusterSpec:
			ceph++
			routes := rt.b.ImageSources[id]
			if len(routes) != 1 {
				t.Fatalf("%s: %d image routes", id, len(routes))
			}
			direct(id, routes[0])
		}
	}
	if clusters == 0 || ceph == 0 {
		t.Fatal("the example lost its OpenShift or Ceph consumers", clusters, ceph)
	}
}

// Proves: SERVICES-69, CONTROLLER-18
func TestTheFIPSInstallerComesFromTheVendorRegistryDirectly(t *testing.T) {
	rt, _ := cloudRuntime(t)
	o := rt.index["OpenShiftCluster/ocp-east"]
	spec := o.Spec.(*api.OpenShiftClusterSpec)
	enabled := true
	spec.Security = &api.OpenShiftSecurity{FIPS: &api.FIPSConfig{Enabled: &enabled}}
	version := rt.installationVersion("ocp-east", spec.Release.Version)
	if ref := rt.pullRef(version); ref != spec.Install.PullSecretRef {
		t.Fatalf("the release is not read from its origin with the pull secret: %q", ref)
	}
}
