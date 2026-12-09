package ceph

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

func withRGW(spec api.Value) api.Value {
	return spec.WithPath(api.ListValue(append(spec.Get("services").Items(), rgwService("objects"))...), "services")
}

func withPairAndRGW(spec api.Value) api.Value { return withRGW(withCorePair(spec)) }

func objectGateway(name string, pairs ...any) api.Object {
	return childOf(api.CephObjectGateway, name, append([]any{"serviceRef", "rgw.objects", "realm", "objects", "zoneGroup", "objects", "zone", "objects"}, pairs...)...)
}

func rgwPool(name string) api.Object {
	return childOf(api.CephPool, name, "role", "rgw", "replicated", requestMap("size", 2, "minSize", 2))
}

func kindPlan(kind api.Kind, catalog api.Catalog) (lifecycle.CapabilityPlan, error) {
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	return New(kind, nil).Plan(context.Background(), input)
}

func gatewayBlocks(t *testing.T, catalog api.Catalog) []reconciliation.BlockDefinition {
	t.Helper()
	plan, err := kindPlan(api.CephObjectGateway, catalog)
	if err != nil {
		t.Fatalf("the gateway did not plan: %v", diagnostics.Of(err))
	}
	return plan.Definitions
}

func blockIDs(definitions []reconciliation.BlockDefinition) []string {
	ids := []string{}
	for _, d := range definitions {
		ids = append(ids, d.ID)
	}
	return ids
}

func poolBlocks(definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	out := []reconciliation.BlockDefinition{}
	for _, d := range definitions {
		if strings.HasPrefix(d.ID, "ceph-gateway-"+d.Object+"-pool-") {
			out = append(out, d)
		}
	}
	return out
}

func zonePool(suffix string, size int) Pool {
	return Pool{Name: "objects.rgw." + suffix, Type: "replicated", Role: "rgw", Application: "rgw", CrushRule: "replicated_rule", Autoscale: PoolAutoscale{Mode: "on"}, PGNum: 32, Size: size, MinSize: 2}
}

func TestGatewayDerivedPoolsAreFrozenSuffixSet(t *testing.T) {
	suffixes := []string{"meta", "control", "dedup", "log", "otp", "buckets-index", "buckets-non-ec", "buckets-data"}
	native := []string{"meta", "control", "dedup", "log", "otp", "buckets.index", "buckets.non-ec", "buckets.data"}
	blocks := gatewayBlocks(t, planCatalog(3, 3, withPairAndRGW, objectGateway("objects", "placementPolicyRef", "fast")))
	want := []string{}
	for _, suffix := range suffixes {
		want = append(want, "ceph-gateway-objects-pool-"+suffix)
	}
	if got := blockIDs(blocks); !reflect.DeepEqual(got, append(slices.Clone(want), "ceph-gateway-objects")) {
		t.Fatalf("derived blocks %v, want %v and the gateway", got, want)
	}
	definitions := poolBlocks(blocks)
	for i, d := range definitions {
		if !reconciliation.ValidSegment(d.ID) || d.Kind != string(api.CephObjectGateway) || d.Object != "objects" || !reflect.DeepEqual(d.Requires, []reconciliation.ObjectRef{clusterNeed("example", ImageFamily)}) || d.Stage != reconciliation.StageClusters ||
			!reflect.DeepEqual(d.Dependencies, []string{"ceph-cluster-example"}) || len(d.Exclusive) != 0 || d.Throttle != "ceph-orchestrator/example" {
			t.Fatalf("derived block %+v", d)
		}
		if d.Description != "realize Ceph zone pool objects.rgw."+native[i]+" of object gateway objects" {
			t.Fatalf("derived block description %q", d.Description)
		}
		r, err := DecodeRequest(d.Request)
		if err != nil || r.Action != "pool" || r.Pool == nil || !reflect.DeepEqual(*r.Pool, zonePool(native[i], 2)) || r.Controller != "controller" {
			t.Fatalf("derived request %+v (%v)", r.Pool, err)
		}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(blockIDs(definitions))))) != len(ZonePoolSuffixes) {
		t.Fatal("derived block identities collide")
	}
	for _, d := range poolBlocks(gatewayBlocks(t, planCatalog(4, 4, withRGW, objectGateway("objects")))) {
		if r, err := DecodeRequest(d.Request); err != nil || r.Pool.Size != 3 || r.Pool.MinSize != 2 {
			t.Fatalf("default pair froze %+v (%v)", r.Pool, err)
		}
	}
	_, err := kindPlan(api.CephObjectGateway, planCatalog(3, 3, withRGW, objectGateway("objects")))
	refusedWith(t, err, "api.invariant", "CephObjectGateway objects derives its zone pools with the cluster's default replica size 3, which needs more than 3 OSD-bearing hosts; 3 are declared",
		"add OSD-bearing hosts to CephCluster example, or set osd_pool_default_size and osd_pool_default_min_size to \"2\" under its spec.config.global")
	_, err = kindPlan(api.CephObjectGateway, planCatalog(3, 2, withPairAndRGW, objectGateway("objects")))
	refusedWith(t, err, "api.invariant", "CephObjectGateway objects derives its zone pools with the cluster's default replica size 2, which needs more than 2 OSD-bearing hosts; 2 are declared",
		"add OSD-bearing hosts to CephCluster example")
	long := strings.Repeat("g", 63)
	planned := blockIDs(gatewayBlocks(t, planCatalog(3, 3, withPairAndRGW, objectGateway(long))))
	if len(planned) != 9 || len(slices.Compact(slices.Sorted(slices.Values(planned)))) != 9 {
		t.Fatalf("a 63-character gateway planned %v", planned)
	}
	for _, id := range planned {
		if !reconciliation.ValidSegment(id) {
			t.Fatalf("a 63-character gateway planned the identity %q", id)
		}
	}
	if got := blockIDs(gatewayBlocks(t, planCatalog(3, 3, withPairAndRGW, objectGateway(long[:30])))); !slices.Contains(got, "ceph-gateway-"+long[:30]+"-pool-buckets-non-ec") {
		t.Fatalf("a 30-character gateway moved its 63-character identities: %v", got)
	}
}

func TestDeclaredPoolRefReplacesDerivedBlock(t *testing.T) {
	catalog := planCatalog(3, 3, withPairAndRGW, objectGateway("objects", "pools", requestMap("indexPoolRef", "index")), rgwPool("index"))
	definitions := gatewayBlocks(t, catalog)
	if len(definitions) != 8 || slices.Contains(blockIDs(definitions), "ceph-gateway-objects-pool-buckets-index") {
		t.Fatalf("a declared index pool planned %v", blockIDs(definitions))
	}
	for _, d := range poolBlocks(definitions) {
		if r, _ := DecodeRequest(d.Request); r.Pool.Name == "objects.rgw.buckets.index" {
			t.Fatal("a declared index pool is still derived")
		}
	}
	plan, err := kindPlan(api.CephPool, catalog)
	if err != nil || !reflect.DeepEqual(blockIDs(plan.Definitions), []string{"ceph-pool-index"}) {
		t.Fatalf("the declared pool planned %v (%v)", blockIDs(plan.Definitions), err)
	}
	all := planCatalog(3, 3, withPairAndRGW, objectGateway("objects", "pools", requestMap("indexPoolRef", "index", "dataPoolRef", "data", "dataExtraPoolRef", "extra")),
		rgwPool("index"), rgwPool("data"), rgwPool("extra"))
	want := []string{"ceph-gateway-objects-pool-meta", "ceph-gateway-objects-pool-control", "ceph-gateway-objects-pool-dedup", "ceph-gateway-objects-pool-log", "ceph-gateway-objects-pool-otp", "ceph-gateway-objects"}
	if got := blockIDs(gatewayBlocks(t, all)); !reflect.DeepEqual(got, want) {
		t.Fatalf("three declared refs planned %v", got)
	}
}

func TestPGBudgetCountsDerivedZonePools(t *testing.T) {
	const remedy = "add OSDs, lower pgNumMin, or declare fewer pools on that rule"
	for _, gateway := range []api.Object{objectGateway("objects"), objectGateway("objects", "pools", requestMap("indexPoolRef", "index"))} {
		catalogFor := func(n int, others ...api.Object) api.Catalog {
			children := append([]api.Object{gateway, replicatedPool("volumes", "autoscale", requestMap("pgNumMin", n))}, others...)
			if gateway.Spec().Has("pools") {
				children = append(children, rgwPool("index"))
			}
			return planCatalog(3, 3, withPairAndRGW, children...)
		}
		elsewhere := api.NewObject(api.CephObjectGateway, "elsewhere", api.Value{}, requestMap("clusterRef", "other", "serviceRef", "rgw.objects", "zone", "elsewhere"))
		if _, err := planned(t, catalogFor(86, elsewhere), api.CephPool, "volumes"); err != nil {
			t.Fatalf("750 placement groups did not plan: %v", diagnostics.Of(err))
		}
		if _, err := kindPlan(api.CephObjectGateway, catalogFor(86)); err != nil {
			t.Fatalf("the gateway at 750 placement groups did not plan: %v", diagnostics.Of(err))
		}
		_, err := planned(t, catalogFor(87), api.CephPool, "volumes")
		refusedWith(t, err, "api.invariant", "pool placement groups for CRUSH rule replicated_rule exceed the per-OSD bound (752 > 250 × 3)", remedy)
		_, err = kindPlan(api.CephObjectGateway, catalogFor(87))
		refusedWith(t, err, "api.invariant", "pool placement groups for CRUSH rule replicated_rule exceed the per-OSD bound (752 > 250 × 3)", remedy)
	}
}

func TestDerivedZonePoolBlockIdentityIsBoundToItsGateway(t *testing.T) {
	definitions := gatewayBlocks(t, planCatalog(3, 3, withPairAndRGW, objectGateway("objects")))
	execution := func(d reconciliation.BlockDefinition, change func(*Request)) lifecycle.Execution {
		r, err := DecodeRequest(d.Request)
		if err != nil {
			t.Fatal(err)
		}
		if change != nil {
			change(&r)
		}
		data, err := r.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		return lifecycle.Execution{ApplyOperation: "apply-original", Operation: "apply-original", Context: "example",
			Block: reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: d.ID, Kind: d.Kind, Object: d.Object, Request: data}, RequestDigest: strings.Repeat("b", 64)}}
	}
	gateway := New(api.CephObjectGateway, nil)
	r, err := gateway.identity(context.Background(), execution(definitions[0], nil))
	if err != nil || r.Owner != "apply-original" || r.FSID != FSIDFor("apply-original", "example") {
		t.Fatalf("the derived block identity %+v (%v)", r, err)
	}
	other := definitions[0]
	other.ID = definitions[1].ID
	foreign := definitions[0]
	foreign.Object = "other"
	for name, e := range map[string]lifecycle.Execution{
		"another suffix": execution(other, nil), "another gateway": execution(foreign, nil),
		"rbd role":  execution(definitions[0], func(r *Request) { r.Pool.Role = "rbd" }),
		"bare name": execution(definitions[0], func(r *Request) { r.Pool.Name = "objects-meta" }),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := gateway.identity(context.Background(), e)
			refusedStop(t, err, cephRequestInvalid, "Ceph request does not match its frozen resource identity", "")
		})
	}
	_, err = New(api.CephPool, nil).identity(context.Background(), execution(definitions[0], nil))
	refusedStop(t, err, cephRequestInvalid, "Ceph request does not match its frozen resource identity", "")
	pools, err := kindPlan(api.CephPool, planCatalog(3, 3, withPairAndRGW, rgwPool("index")))
	if err != nil || len(pools.Definitions) != 1 {
		t.Fatalf("the declared pool planned %v (%v)", pools.Definitions, err)
	}
	if _, err := New(api.CephPool, nil).identity(context.Background(), execution(pools.Definitions[0], nil)); err != nil {
		t.Fatalf("a declared pool block lost its identity: %v", err)
	}
}

// A gateway's derived zone pools take the cluster's default pair from
// cephcluster.DefaultReplicas, the one derivation admission also reads.
func TestAGatewaysZonePoolsTakeTheClustersDefaultPair(t *testing.T) {
	for _, test := range []struct {
		name          string
		change        func(api.Value) api.Value
		size, minSize int
	}{
		{"provider defaults", withRGW, 3, 2},
		{"declared core pair", withPairAndRGW, 2, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := objectGateway("objects")
			catalog := planCatalog(4, 4, test.change, gateway)
			requests, err := gatewayRequests(catalog, gateway, contextDerivation("synthetic"))
			if err != nil {
				t.Fatal(diagnostics.Of(err))
			}
			cluster, _ := catalog.Find(api.CephCluster, "example")
			size, minSize := cephcluster.DefaultReplicas(cluster)
			for _, r := range requests[:len(requests)-1] {
				if r.Pool.Size != test.size || r.Pool.MinSize != test.minSize || int64(r.Pool.Size) != size || int64(r.Pool.MinSize) != minSize {
					t.Fatalf("zone pool %s = %d/%d, want %d/%d", r.Pool.Name, r.Pool.Size, r.Pool.MinSize, test.size, test.minSize)
				}
			}
		})
	}
}

// Request planning reads the cluster's default replica pair only through
// cephcluster.DefaultReplicas, so no second derivation drifts from admission.
func TestNoRequestPlanningReadsThePoolDefaultSizeDirectly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), `["osd_pool_default_size"]`) {
			t.Errorf("%s reads osd_pool_default_size directly; take the pair from cephcluster.DefaultReplicas", file)
		}
	}
}
