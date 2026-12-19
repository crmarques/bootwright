package providers

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

const stretchStep = "CephCluster/ceph-stretch"

func stretchSpec(rt *runtime) *api.CephClusterSpec {
	return rt.index[stretchStep].Spec.(*api.CephClusterSpec)
}

func stretchService(s *api.CephClusterSpec, typ string) map[string]any {
	i := slices.IndexFunc(s.Orchestration.Services, func(doc map[string]any) bool { return doc["service_type"] == typ })
	return s.Orchestration.Services[i]
}

func rebuilt(t *testing.T, rt *runtime) plan.Step {
	t.Helper()
	p, err := plan.Build(rt.b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(p.Steps, func(s plan.Step) bool { return s.ID == stretchStep })
	if i < 0 {
		t.Fatal("no cluster step")
	}
	return p.Steps[i]
}

func blocked(t *testing.T, before plan.Step, after *runtime) string {
	t.Helper()
	p, err := plan.Build(after.b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	record := engine.Record{Object: stretchStep, Outcome: "done", Identity: "fsid", Creator: "op", Request: before.Request, Immutable: before.Immutable, Initial: before.Initial}
	e := engine.Execution{State: &engine.State{Records: map[string]engine.Record{stretchStep: record}}, Operation: &engine.Operation{ID: "op", Plan: p}}
	for i, d := range e.Preview(t.Context(), false) {
		if p.Steps[i].ID == stretchStep && d.Decision == "blocked" {
			return d.Reason
		}
	}
	return ""
}

// Proves: CEPH-96, CEPH-S24, PLAN-71
func TestCephFixedFieldsBlockAsImmutable(t *testing.T) {
	base := platformRuntime(t)
	before := rebuilt(t, base)
	for path, change := range map[string]func(*api.CephClusterSpec){
		"spec.sources.images.repositoryPrefix":               func(s *api.CephClusterSpec) { s.Sources.Images.RepositoryPrefix = "cp/other" },
		"spec.auxiliaryImages.grafana":                       func(s *api.CephClusterSpec) { s.AuxiliaryImages["grafana"] = "grafana-rhel10:12.0.0" },
		"spec.networking.egressProfileRef":                   func(s *api.CephClusterSpec) { s.Networking.EgressProfileRef = "other" },
		"spec.access.ssh.user":                               func(s *api.CephClusterSpec) { s.Access.SSH.User = "other" },
		"spec.access.grafanaRef":                             func(s *api.CephClusterSpec) { s.Access.GrafanaRef = "other" },
		"spec.topology.hosts[machineRef=ceph-dc1-03].labels": func(s *api.CephClusterSpec) { s.Topology.Hosts[2].Labels = append(s.Topology.Hosts[2].Labels, "mds") },
		"spec.orchestration.services[service=mgmt-gateway].spec.port": func(s *api.CephClusterSpec) {
			stretchService(s, "mgmt-gateway")["spec"].(map[string]any)["port"] = 8443
		},
		"spec.orchestration.serviceSecrets[binding=ingress.rgw.default:/spec/ssl_cert].part": func(s *api.CephClusterSpec) { s.Orchestration.ServiceSecrets[0].Part = "tls.other" },
	} {
		after := platformRuntime(t)
		change(stretchSpec(after))
		if rebuilt(t, after).Immutable == before.Immutable {
			t.Errorf("%s: the immutable digest did not move", path)
			continue
		}
		if got := blocked(t, before, after); got != "apply.immutable-field-changed" {
			t.Errorf("%s: blocked with %q", path, got)
		}
		var named []string
		for _, object := range plan.Explain(base.b, after.b, stretchStep) {
			for _, f := range object.Fields {
				if object.Object == stretchStep && f.Class == plan.ClassImmutable && strings.HasPrefix(f.Path, path) {
					named = append(named, f.Path)
				}
			}
		}
		if len(named) == 0 {
			t.Errorf("%s: the plan does not name the path as immutable: %+v", path, plan.Explain(base.b, after.b, stretchStep))
		}
	}
}

// Proves: CEPH-96, CEPH-95, CEPH-S23, CEPH-S24
func TestCephFixedFieldsIgnoreOrderAndLiveChanges(t *testing.T) {
	before := rebuilt(t, platformRuntime(t))
	suspended := true
	for name, change := range map[string]func(*api.CephClusterSpec){
		"host order": func(s *api.CephClusterSpec) {
			s.Topology.Hosts[0], s.Topology.Hosts[1] = s.Topology.Hosts[1], s.Topology.Hosts[0]
		},
		"label order": func(s *api.CephClusterSpec) { slices.Reverse(s.Topology.Hosts[0].Labels) },
		"service order": func(s *api.CephClusterSpec) {
			s.Orchestration.Services[0], s.Orchestration.Services[1] = s.Orchestration.Services[1], s.Orchestration.Services[0]
		},
		"secret order": func(s *api.CephClusterSpec) {
			s.Orchestration.ServiceSecrets[0], s.Orchestration.ServiceSecrets[3] = s.Orchestration.ServiceSecrets[3], s.Orchestration.ServiceSecrets[0]
		},
		"provided host name": func(s *api.CephClusterSpec) { s.Topology.Hosts[2].Hostname = "storage-3.example.test" },
		"suspended sign-on":  func(s *api.CephClusterSpec) { s.Access.Dashboard.OIDC.Suspended = &suspended },
		"sign-on client":     func(s *api.CephClusterSpec) { s.Access.Dashboard.OIDC.ClientID = "other" },
		"release":            func(s *api.CephClusterSpec) { s.Release.HostPackageVersion = "20.2.1-500.el9cp" },
	} {
		after := platformRuntime(t)
		change(stretchSpec(after))
		if rebuilt(t, after).Immutable != before.Immutable {
			t.Errorf("%s moved the immutable digest", name)
		}
	}
	unsigned := platformRuntime(t)
	spec := stretchSpec(unsigned)
	spec.Access.Dashboard.OIDC = nil
	delete(stretchService(spec, "mgmt-gateway")["spec"].(map[string]any), "enable_auth")
	built := rebuilt(t, unsigned)
	if built.Immutable != before.Immutable {
		t.Fatal("adding the sign-on moved the immutable digest")
	}
	if got := blocked(t, built, platformRuntime(t)); got != "" {
		t.Fatal("adding the sign-on to a built cluster blocked the plan", got)
	}
}
