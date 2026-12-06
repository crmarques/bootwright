package ceph

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func stretchIntent(t *testing.T, vary func(spec api.Value) api.Value) string {
	t.Helper()
	catalog, cluster := tiebreakerCatalog(func(machine, spec api.Value) (api.Value, api.Value) { return machine, vary(spec) })
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		return fmt.Sprintf("refused %+v", diagnostics.Of(err))
	}
	locations := []string{}
	for _, host := range r.Hosts {
		locations = append(locations, host.Name+fmt.Sprint(host.Location))
	}
	return fmt.Sprintf("%+v %v", *r.Stretch, locations)
}

func withNode(spec api.Value, index int, name string, value api.Value) api.Value {
	nodes := spec.Get("topology", "nodes").Items()
	nodes[index] = nodes[index].With(name, value)
	return spec.WithPath(api.ListValue(nodes...), "topology", "nodes")
}

func identityLeaves(kind api.Kind) []string {
	var leaves []string
	var walk func(shape *api.Shape, path string)
	walk = func(shape *api.Shape, path string) {
		if shape == nil {
			return
		}
		if shape.Type == api.Mapping && len(shape.Fields) != 0 {
			for _, f := range shape.Fields {
				walk(f.Shape, path+"."+f.Name)
			}
			return
		}
		leaves = append(leaves, path)
	}
	for _, declared := range api.ClassifiedFields() {
		if declared.Kind != kind || declared.Class != api.FieldIdentity {
			continue
		}
		shape := api.Schema(kind)
		for _, segment := range declared.Path[1:] {
			if segment == api.ElementSegment {
				shape = shape.Element
				continue
			}
			f, _ := shape.Field(segment)
			shape = f.Shape
		}
		walk(shape, strings.Join(declared.Path, "."))
	}
	slices.Sort(leaves)
	return leaves
}

func TestTheStretchIntentReadsOnlyIdentityFields(t *testing.T) {
	identity := map[string]func(api.Value) api.Value{
		"spec.topology.nodes.[].site": func(spec api.Value) api.Value { return withNode(spec, 0, "site", api.StringValue("site-b")) },
		"spec.topology.stretch.dataSites": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringList("site-a", "site-b", "site-d"), "topology", "stretch", "dataSites")
		},
		"spec.topology.stretch.failureDomain": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("zone"), "topology", "stretch", "failureDomain")
		},
		"spec.topology.stretch.ruleName": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("other-rule"), "topology", "stretch", "ruleName")
		},
		"spec.topology.stretch.tiebreaker.node": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("node-1"), "topology", "stretch", "tiebreaker", "node")
		},
		"spec.topology.stretch.tiebreaker.site": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("site-e"), "topology", "stretch", "tiebreaker", "site")
		},
	}
	if leaves := identityLeaves(api.CephCluster); !slices.Equal(leaves, slices.Sorted(func(yield func(string) bool) {
		for path := range identity {
			if !yield(path) {
				return
			}
		}
	})) {
		t.Fatalf("the declared CephCluster identity leaves are %v; vary each of them here", leaves)
	}
	others := map[string]func(api.Value) api.Value{
		"spec.topology.nodes.[].location": func(spec api.Value) api.Value {
			return withNode(spec, 0, "location", requestMap("rack", "r1"))
		},
		"spec.managementGateway.fqdn": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("gateway.example.test"), "managementGateway", "fqdn")
		},
		"spec.networks.clusterCIDRs": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringList("203.0.113.0/24"), "networks", "clusterCIDRs")
		},
		"spec.mgrModules": func(spec api.Value) api.Value { return spec.WithPath(api.StringList("prometheus"), "mgrModules") },
		"spec.release":    func(spec api.Value) api.Value { return spec.WithPath(api.StringValue("19.2.3"), "release") },
	}
	same := func(spec api.Value) api.Value { return spec }
	base := stretchIntent(t, same)
	for path, vary := range identity {
		if stretchIntent(t, vary) == base {
			t.Errorf("varying the identity field %s leaves the stretch intent %s", path, base)
		}
	}
	for path, vary := range others {
		if got := stretchIntent(t, vary); got != base {
			t.Errorf("varying the undeclared field %s moves the stretch intent from %s to %s", path, base, got)
		}
	}
}
