package ceph

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

func nvmeCatalog() api.Catalog {
	return planCatalog(3, 3, func(spec api.Value) api.Value {
		service := requestMap("service_type", "nvmeof", "service_id", "config.primary", "placement", requestMap("hosts", api.StringList("node-1", "node-2")), "spec", requestMap("pool", "config", "group", "primary", "enable_auth", false))
		spec = spec.WithPath(api.ListValue(append(spec.Get("services").Items(), service)...), "services")
		return spec.WithPath(requestMap("base", PinnedRegistry+"/cp/ibm-ceph/nvmeof-synthetic", "version", "synthetic"), "images", "nvmeof")
	}, replicatedPool("config"), replicatedPool("volumes"), imageOf("disk", "volumes"), childOf(api.CephNVMeoFSubsystem, "subsystem",
		"serviceRef", "nvmeof.config.primary", "nqn", "nqn.2026-01.test.example:subsystem",
		"hosts", api.StringList("nqn.2026-01.test.example:initiator"),
		"listeners", api.ListValue(requestMap("host", "node-2"), requestMap("host", "node-1")),
		"namespaces", api.ListValue(requestMap("nsid", 1, "imageRef", "disk"))))
}

func TestNVMeOFRequestAndDependencies(t *testing.T) {
	catalog := nvmeCatalog()
	r, err := planned(t, catalog, api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if r.NVMeOF == nil || r.Action != "nvmeof" || r.NVMeOF.MTLS != "enable_mtls" || r.NVMeOF.Gateways[0].Port != 5500 || r.NVMeOF.Listeners[0].Port != 4420 || r.NVMeOF.Namespaces[0].Image.Name != "disk" {
		t.Fatalf("request %+v", r.NVMeOF)
	}
	data, err := r.Canonical()
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	matchesGolden(t, "request-nvmeof", data, false)
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	plan, err := New(api.CephNVMeoFSubsystem, nil).Plan(context.Background(), input)
	if err != nil || len(plan.Definitions) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	block := plan.Definitions[0]
	if !slices.Contains(block.Dependencies, ServiceUnitBlockID("example", ServiceUnit{Type: "nvmeof", ID: "config.primary"})) || !slices.Equal(block.Requires, []reconciliation.ObjectRef{{Kind: string(api.CephRBDImage), Object: "disk", Family: CoreFamily}, clusterNeed("example", ImageFamily)}) {
		t.Fatalf("dependencies %+v", block)
	}
	r.Owner = "attempt"
	r.FSID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	identity := nvmeofSerial(r)
	if identity == "" || identity != nvmeofSerial(r) {
		t.Fatal("unstable identity")
	}
	r.Owner = "other"
	if identity == nvmeofSerial(r) {
		t.Fatal("identity crossed original attempt")
	}
}

func TestNVMeOFGatewayIdentityHashesALongCluster(t *testing.T) {
	cluster, _ := nvmeCatalog().Find(api.CephCluster, "example")
	serviceID := strings.Repeat("native.", 10) + "gateway"
	services := cluster.Spec().Get("services").Items()
	services[len(services)-1] = services[len(services)-1].With("service_id", api.StringValue(serviceID))
	for _, length := range []int{26, 27, 63} {
		candidate := api.NewObject(api.CephCluster, strings.Repeat("c", length), cluster.Labels(), cluster.Spec().WithPath(api.ListValue(services...), "services"))
		issues := cephcluster.ValidatePartial(candidate, api.Catalog{})
		units, err := nvmeofUnits(candidate)
		if err != nil || len(units) != 1 || len(issues) != 0 {
			t.Fatalf("gateway units %+v %v issues %+v", units, err, issues)
		}
		id := ServiceUnitBlockID(candidate.Name(), units[0])
		if !reconciliation.ValidSegment(id) || (length == 26) != (len(id) == length+37) {
			t.Fatalf("gateway name length %d: ID %q", length, id)
		}
		if units[0].ID != serviceID || !bytes.Contains(units[0].Documents[0], []byte(`"service_id":"`+serviceID+`"`)) {
			t.Fatalf("native service ID changed: %+v", units[0])
		}
	}
}

func TestNVMeOFSubsystemPlansALongName(t *testing.T) {
	for _, length := range []int{51, 63} {
		objects := nvmeCatalog().Objects()
		var subsystem api.Object
		for i, object := range objects {
			if object.Kind() == api.CephNVMeoFSubsystem {
				subsystem = api.NewObject(object.Kind(), strings.Repeat("s", length), object.Labels(), object.Spec())
				objects[i] = subsystem
			}
		}
		catalog := api.NewCatalog(objects)
		issues := cephcluster.Validate(subsystem, catalog)
		input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
		plan, err := New(api.CephNVMeoFSubsystem, nil).Plan(context.Background(), input)
		if len(issues) != 0 || err != nil || len(plan.Definitions) != 1 {
			t.Fatalf("a %d-character subsystem: issues %+v plan %+v error %v", length, issues, plan, err)
		}
		if id := plan.Definitions[0].ID; len(id) != 63 || !reconciliation.ValidSegment(id) || (length == 51) != (id == "ceph-nvmeof-"+subsystem.Name()) {
			t.Fatalf("a %d-character subsystem planned the identity %q", length, id)
		}
	}
}

func TestNVMeOFEvidenceRequiresOriginalSubsystemIdentity(t *testing.T) {
	r := runtimeRequest()
	r.Action = "nvmeof"
	r.NVMeOF = &NVMeOFSubsystem{Name: "subsystem", NQN: "nqn.2026-01.test.example:subsystem"}
	ready := readyEvidence(r)
	ready.Resource = ResourceEvidence{ID: nvmeofSerial(r)}
	if effect, err := EvaluateEvidence(evidenceBytes(t, ready), r, "digest", false); err != nil || effect != reconciliation.EffectCompleted {
		t.Fatalf("ready %s %v", effect, err)
	}
	for _, resource := range []ResourceEvidence{{}, {ID: "bw000000000000000000"}, {ID: ready.Resource.ID, Path: "foreign"}} {
		altered := ready
		altered.Resource = resource
		if effect, err := EvaluateEvidence(evidenceBytes(t, altered), r, "digest", false); err == nil || effect != reconciliation.EffectUnknown {
			t.Fatalf("foreign evidence %s %v", effect, err)
		}
	}
	r.Owner = "another-attempt"
	if effect, err := EvaluateEvidence(evidenceBytes(t, ready), r, "digest", false); err == nil || effect != reconciliation.EffectUnknown {
		t.Fatalf("cross-attempt evidence %s %v", effect, err)
	}
}

func TestNVMeOFExplicitSingleDaemonPerHost(t *testing.T) {
	cluster, _ := nvmeCatalog().Find(api.CephCluster, "example")
	for _, svc := range cluster.Spec().Get("services").Items() {
		if svc.Get("service_type").Text() != "nvmeof" {
			continue
		}
		implicit, err := unitDocumentOf(cluster, svc, nvmeofSpecOf)
		if err != nil {
			t.Fatal(err)
		}
		explicit, err := unitDocumentOf(cluster, svc.WithPath(api.IntegerValue("1"), "placement", "count_per_host"), nvmeofSpecOf)
		if err != nil || !bytes.Equal(implicit, explicit) {
			t.Fatalf("explicit single daemon changed document: %s %v", explicit, err)
		}
	}
}

// An oversized subsystem derives its bound unclamped and names its
// namespaces, so the engine refuses it at planning past the ceiling.
func TestAnOversizedNVMeOFSubsystemBoundsPastTheCeilingNamingItsNamespaces(t *testing.T) {
	r, err := planned(t, nvmeCatalog(), api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(err)
	}
	for len(r.NVMeOF.Namespaces) < 128 {
		r.NVMeOF.Namespaces = append(r.NVMeOF.Namespaces, r.NVMeOF.Namespaces[0])
	}
	r.NVMeOF.Budgets = nvmeofBudgets(r.NVMeOF)
	bound, err := coreBound(r, "apply")
	if err != nil || bound.Deadline() != time.Duration(r.NVMeOF.Budgets.Apply)*time.Second || bound.Deadline() <= bound.Ceiling || bound.Ceiling != lifecycle.MaxDeadline ||
		bound.Count != 128 || bound.Unit != "namespaces" || bound.Each <= 0 {
		t.Fatalf("an oversized subsystem bounds its run with %+v (%v)", bound, err)
	}
}

func TestNVMeOFRequestFreezesItsBudgetsAndRefusesOthers(t *testing.T) {
	r, err := planned(t, nvmeCatalog(), api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(err)
	}
	if want := (NVMeOFBudgets{Apply: 5024, NVMeOF: 1680, NVMeOFObserve: 1024, Observation: 1704}); r.NVMeOF.Budgets != want {
		t.Fatalf("the request froze budgets %+v, want %+v", r.NVMeOF.Budgets, want)
	}
	for _, stale := range []NVMeOFBudgets{{}, {Apply: 5024, NVMeOF: 1680, NVMeOFObserve: 1024, Observation: 1705}} {
		r.NVMeOF.Budgets = stale
		if _, err := cephDeadline(r, "apply"); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != cephOtherBuild.Code {
			t.Errorf("budgets %+v were not refused: %v", stale, err)
		}
	}
}

func TestNVMeOFExecutionBound(t *testing.T) {
	r, err := planned(t, nvmeCatalog(), api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cephDeadline(r, "apply"); err != nil || got != 5024*time.Second {
		t.Fatalf("apply %s %v", got, err)
	}
	if got, err := cephDeadline(r, "observe"); err != nil || got != 1764*time.Second {
		t.Fatalf("observe %s %v", got, err)
	}
	// Each namespace adds four identity/snapshot/write commands on apply,
	// three on observe, and one held cache probe; a data pool adds two reads.
	baseline, _ := cephDeadline(r, "apply")
	n := r.NVMeOF.Namespaces[0]
	n.Image.DataPool = "data"
	r.NVMeOF.Namespaces = append(r.NVMeOF.Namespaces, n)
	r.NVMeOF.Budgets = nvmeofBudgets(r.NVMeOF)
	grown, _ := cephDeadline(r, "apply")
	if grown-baseline != 570*time.Second {
		t.Fatalf("namespace increment %s", grown-baseline)
	}
}

func TestNVMeOFExecutionCeilingBoundary(t *testing.T) {
	r, err := planned(t, nvmeCatalog(), api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(err)
	}
	for len(r.NVMeOF.Namespaces) < 37 {
		r.NVMeOF.Namespaces = append(r.NVMeOF.Namespaces, r.NVMeOF.Namespaces[0])
	}
	r.NVMeOF.Budgets = nvmeofBudgets(r.NVMeOF)
	if got, err := cephDeadline(r, "apply"); err != nil || got != 21224*time.Second {
		t.Fatalf("largest shape %s %v", got, err)
	}
	r.NVMeOF.Namespaces = append(r.NVMeOF.Namespaces, r.NVMeOF.Namespaces[0])
	r.NVMeOF.Budgets = nvmeofBudgets(r.NVMeOF)
	if bound, err := coreBound(r, "apply"); err != nil || bound.Deadline() <= bound.Ceiling || bound.Count != len(r.NVMeOF.Namespaces) {
		t.Fatalf("the oversized apply bound is %+v (%v)", bound, err)
	}
}

func TestNVMeOFRetirementNeverContactsDestroyedHosts(t *testing.T) {
	r, err := planned(t, nvmeCatalog(), api.CephNVMeoFSubsystem, "subsystem")
	if err != nil {
		t.Fatal(err)
	}
	e := executionFor(t, r)
	e.Block.ID, e.Block.Kind, e.Block.Object = "ceph-nvmeof-subsystem", string(api.CephNVMeoFSubsystem), "subsystem"
	e.Operation, e.RetiredWithHosts, e.ApplyProved = "destroy-later", true, nil
	runner := &recordingRunner{}
	capability := New(api.CephNVMeoFSubsystem, runner)
	if _, err := capability.Destroy(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if observation, err := capability.ObserveRemoval(context.Background(), e); err != nil || observation.Effect != reconciliation.EffectCompleted {
		t.Fatalf("retirement %+v %v", observation, err)
	}
	if runner.calls != 0 {
		t.Fatalf("contacted retired hosts %d times", runner.calls)
	}
}

func TestNVMeOFServiceObservationBudget(t *testing.T) {
	cluster, _ := nvmeCatalog().Find(api.CephCluster, "example")
	units, err := nvmeofUnits(cluster)
	if err != nil {
		t.Fatal(err)
	}
	r := Request{Action: "service", Budgets: coreBudgets, Service: &units[0]}
	for operation, want := range map[string]time.Duration{"apply": 3780 * time.Second, "observe": 900 * time.Second, "destroy": 900 * time.Second} {
		if got, err := cephDeadline(r, operation); err != nil || got != want {
			t.Fatalf("%s got %s want %s: %v", operation, got, want, err)
		}
	}
}

func TestNVMeOFNativePoolNamesKeepLogicalDependencies(t *testing.T) {
	objects := nvmeCatalog().Objects()
	for i, object := range objects {
		if object.Kind() == api.CephPool {
			objects[i] = object.WithSpec(object.Spec().With("nativeName", api.StringValue("native-"+object.Name())))
		}
	}
	catalog := api.NewCatalog(objects)
	input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
	found := map[string]bool{}
	for _, kind := range []api.Kind{api.CephCluster, api.CephRBDImage, api.CephNVMeoFSubsystem} {
		plan, err := New(kind, nil).Plan(context.Background(), input)
		if err != nil {
			t.Fatal(diagnostics.Of(err))
		}
		for _, block := range plan.Definitions {
			request, err := DecodeRequest(block.Request)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case request.Service != nil && request.Service.Type == "nvmeof":
				found["service"] = true
				documents := unitDocuments(request)
				spec, _ := documents[0].Spec.(map[string]any)
				if spec["pool"] != "native-config" {
					t.Errorf("gateway config pool = %v", spec["pool"])
				}
				if !slices.Contains(block.Dependencies, "ceph-pool-config") || slices.Contains(block.Dependencies, "ceph-pool-native-config") {
					t.Errorf("gateway dependencies %v", block.Dependencies)
				}
			case request.NVMeOF != nil:
				found["subsystem"] = true
				if request.NVMeOF.Pool != "native-config" || request.NVMeOF.Namespaces[0].Image.Pool != "native-volumes" {
					t.Errorf("native subsystem pools %+v", request.NVMeOF)
				}
				if !slices.Equal(block.Requires, []reconciliation.ObjectRef{{Kind: string(api.CephRBDImage), Object: "disk", Family: CoreFamily}, clusterNeed("example", ImageFamily)}) {
					t.Errorf("subsystem references %v", block.Requires)
				}
			case request.RBD != nil:
				found["image"] = true
				if request.RBD.Pool != "native-volumes" || !slices.Contains(block.Requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: "volumes", Family: CoreFamily}) {
					t.Errorf("image pool/reference %+v %v", request.RBD, block.Requires)
				}
			}
		}
	}
	if len(found) != 3 {
		t.Fatalf("missing native consumers: %v", found)
	}
}

func TestNVMeOFServiceUnitRefusesAnUnresolvedDerivedName(t *testing.T) {
	for name, service := range map[string]api.Value{
		"empty service_id":    requestMap("service_type", "nvmeof", "placement", requestMap("hosts", api.StringList("node-1", "node-2")), "spec", requestMap("pool", "config", "group", "other", "enable_auth", false)),
		"repeated service_id": requestMap("service_type", "nvmeof", "service_id", "config.primary", "placement", requestMap("hosts", api.StringList("node-1", "node-2")), "spec", requestMap("pool", "config", "group", "primary", "enable_auth", false)),
	} {
		t.Run(name, func(t *testing.T) {
			objects := nvmeCatalog().Objects()
			for i, object := range objects {
				if object.Kind() == api.CephCluster {
					objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(append(object.Spec().Get("services").Items(), service)...), "services"))
				}
			}
			catalog := api.NewCatalog(objects)
			input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
			_, err := New(api.CephCluster, nil).Plan(context.Background(), input)
			d := diagnostics.Of(err)
			if len(d) != 1 || d[0].Code != "api.invariant" || !strings.HasPrefix(d[0].Message, "CephCluster example declares no single NVMe-oF service nvmeof.") ||
				!strings.HasSuffix(d[0].Message, ", the name the service_id of its nvmeof service in spec.services derives") ||
				d[0].Remediation != "give each nvmeof service in spec.services of CephCluster example its own non-empty service_id" {
				t.Fatalf("an unresolved NVMe-oF service name refused as %+v", d)
			}
		})
	}
}

func TestNVMeOFDependenciesRefuseAnUnresolvedDerivedName(t *testing.T) {
	cluster, _ := nvmeCatalog().Find(api.CephCluster, "example")
	if _, err := nvmeofDependencies(cluster, ServiceUnit{Type: "nvmeof", ID: "absent"}); err == nil {
		t.Fatal("an NVMe-oF unit whose service is not declared has dependencies")
	} else if d := diagnostics.Of(err); len(d) != 1 || d[0].Code != "api.invariant" || !strings.Contains(d[0].Message, "nvmeof.absent") {
		t.Fatalf("an unresolved NVMe-oF dependency refused as %+v", d)
	}
}

func TestNVMeOFClusterPlanRefusesAGatewayPoolItCannotResolve(t *testing.T) {
	for name, test := range map[string]struct {
		pool, code, message, remedy string
	}{
		"empty pool": {"", "api.required", "the nvmeof service config.primary of CephCluster example declares no spec.pool, the CephPool that keeps its gateway state",
			"set spec.pool of that nvmeof service to a replicated CephPool with role rbd of this cluster"},
		"undeclared pool": {"absent", "api.reference", "the nvmeof service config.primary of CephCluster example names spec.pool absent, which is not a declared CephPool",
			"declare a replicated CephPool absent with role rbd for this cluster, or set spec.pool to the name of one"},
	} {
		t.Run(name, func(t *testing.T) {
			objects := nvmeCatalog().Objects()
			for i, object := range objects {
				if object.Kind() != api.CephCluster {
					continue
				}
				services := object.Spec().Get("services").Items()
				for j, service := range services {
					if service.Get("service_type").Text() == "nvmeof" {
						services[j] = service.WithPath(api.StringValue(test.pool), "spec", "pool")
					}
				}
				objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(services...), "services"))
			}
			catalog := api.NewCatalog(objects)
			input := lifecycle.PlanInput{Verb: reconciliation.Apply, Context: lifecycle.ContextIdentity{Name: "synthetic"}, State: compilation.NewState(catalog, catalog, nil), Controller: "controller"}
			_, err := New(api.CephCluster, nil).Plan(context.Background(), input)
			refusedWith(t, err, test.code, test.message, test.remedy)
		})
	}
}

func nvmeofCatalogWithGatewayPool(pool string) api.Catalog {
	objects := nvmeCatalog().Objects()
	for i, object := range objects {
		if object.Kind() != api.CephCluster {
			continue
		}
		services := object.Spec().Get("services").Items()
		for j, service := range services {
			if service.Get("service_type").Text() == "nvmeof" {
				services[j] = service.WithPath(api.StringValue(pool), "spec", "pool")
			}
		}
		objects[i] = object.WithSpec(object.Spec().WithPath(api.ListValue(services...), "services"))
	}
	return api.NewCatalog(objects)
}

func TestNVMeOFSubsystemPlanRefusesAGatewayPoolItCannotResolve(t *testing.T) {
	for name, test := range map[string]struct {
		pool, code, message, remedy string
	}{
		"empty pool": {"", "api.required", "the nvmeof service config.primary of CephCluster example declares no spec.pool, the CephPool that keeps its gateway state",
			"set spec.pool of that nvmeof service to a replicated CephPool with role rbd of this cluster"},
		"undeclared pool": {"absent", "api.reference", "the nvmeof service config.primary of CephCluster example names spec.pool absent, which is not a declared CephPool",
			"declare a replicated CephPool absent with role rbd for this cluster, or set spec.pool to the name of one"},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := nvmeofCatalogWithGatewayPool(test.pool)
			_, err := planned(t, catalog, api.CephNVMeoFSubsystem, "subsystem")
			refusedWith(t, err, test.code, test.message, test.remedy)
		})
	}
}

func TestNVMeOFDependenciesRefuseAGatewayServiceWithoutAPool(t *testing.T) {
	cluster, _ := nvmeofCatalogWithGatewayPool("").Find(api.CephCluster, "example")
	_, err := nvmeofDependencies(cluster, ServiceUnit{Type: "nvmeof", ID: "config.primary"})
	refusedWith(t, err, "api.required", "the nvmeof service config.primary of CephCluster example declares no spec.pool, the CephPool that keeps its gateway state",
		"set spec.pool of that nvmeof service to a replicated CephPool with role rbd of this cluster")
}

func TestNVMeOFServiceUnitFreezesItsObservationBound(t *testing.T) {
	catalog := nvmeCatalog()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	base, err := New(api.CephCluster, nil).request(catalog, cluster, contextDerivation("synthetic"))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	units, err := serviceUnitRequests(base, cluster)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	index := slices.IndexFunc(units, func(r Request) bool { return r.Service.Type == "nvmeof" })
	if index < 0 {
		t.Fatalf("no NVMe-oF unit among %v", unitTypesOf(units))
	}
	unit := units[index]
	if unit.Service.ObserveBudget != 640+60*2+60 {
		t.Fatalf("the unit froze an observation bound of %d", unit.Service.ObserveBudget)
	}
	if got, err := cephDeadline(unit, "observe"); err != nil || got != 900*time.Second {
		t.Fatalf("observe %s %v", got, err)
	}
	for _, other := range units {
		if other.Service.Type != "nvmeof" && other.Service.ObserveBudget != 0 {
			t.Fatalf("the %s unit froze an observation bound", other.Service.Type)
		}
	}
	stale := *unit.Service
	stale.ObserveBudget++
	unit.Service = &stale
	if _, err := cephDeadline(unit, "observe"); len(diagnostics.Of(err)) != 1 || diagnostics.Of(err)[0].Code != cephOtherBuild.Code {
		t.Fatalf("a stale observation bound was not refused: %v", err)
	}
}
