package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

func fixedFixture(change func(*api.CephClusterSpec)) cephInstall {
	spec := &api.CephClusterSpec{
		Topology: api.CephTopology{BootstrapMachineRef: "a", Hosts: []api.CephHost{{MachineRef: "a", Labels: []string{"mon", "mgr"}}, {MachineRef: "b", Labels: []string{"osd"}}}},
		Access:   api.CephAccess{SSH: api.CephSSH{KeyPairRef: "keys"}, Dashboard: api.CephDashboard{AdminRef: "dash"}},
		Orchestration: api.CephOrchestration{Services: []map[string]any{
			{"service_type": "mon", "placement": map[string]any{"label": "mon"}},
			{"service_type": "mgmt-gateway", "placement": map[string]any{"label": "mgr"}, "spec": map[string]any{"port": 9443}},
		}},
	}
	if change != nil {
		change(spec)
	}
	return cephInstall{storage: storage{runtime: &runtime{index: map[string]api.Object{"CephCluster/store": {Spec: spec}}}, cluster: "store"}}
}

// Proves: CEPH-52, CEPH-96, CEPH-S24
func TestCephFixedFieldsNameTheirChange(t *testing.T) {
	built := engine.Record{Outcome: "done", Identity: "fsid-1", Receipts: fixedFixture(nil).fixedReceipts("fsid-1")}
	for name, change := range map[string]func(*api.CephClusterSpec){
		"host order": func(s *api.CephClusterSpec) {
			s.Topology.Hosts[0], s.Topology.Hosts[1] = s.Topology.Hosts[1], s.Topology.Hosts[0]
		},
		"label order": func(s *api.CephClusterSpec) { s.Topology.Hosts[0].Labels = []string{"mgr", "mon"} },
		"service order": func(s *api.CephClusterSpec) {
			s.Orchestration.Services[0], s.Orchestration.Services[1] = s.Orchestration.Services[1], s.Orchestration.Services[0]
		},
		"gateway enable_auth": func(s *api.CephClusterSpec) {
			s.Orchestration.Services[1]["spec"].(map[string]any)["enable_auth"] = true
		},
		"adminRef":      func(s *api.CephClusterSpec) { s.Access.Dashboard.AdminRef = "another" },
		"sign-on added": func(s *api.CephClusterSpec) { s.Access.Dashboard.OIDC = &api.CephOIDC{ProviderRef: "idp"} },
		"provided name": func(s *api.CephClusterSpec) { s.Topology.Hosts[1].Hostname = "b.example.test" },
	} {
		if _, err := fixedFixture(change).fixedChange(built); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for field, change := range map[string]func(*api.CephClusterSpec){
		"spec.topology.hosts": func(s *api.CephClusterSpec) {
			s.Topology.Hosts[1].Labels = append(s.Topology.Hosts[1].Labels, "mds")
		},
		"spec.orchestration.services": func(s *api.CephClusterSpec) {
			s.Orchestration.Services[1]["spec"].(map[string]any)["port"] = 8443
		},
		"spec.access.ssh":        func(s *api.CephClusterSpec) { s.Access.SSH.User = "other" },
		"spec.access.grafanaRef": func(s *api.CephClusterSpec) { s.Access.GrafanaRef = "other" },
		"spec.auxiliaryImages":   func(s *api.CephClusterSpec) { s.AuxiliaryImages = map[string]string{"grafana": "grafana:next"} },
	} {
		o, err := fixedFixture(change).fixedChange(built)
		if code, _ := diagnostics.RefusalCode(err); code != "ceph.change-unsupported" || !strings.HasPrefix(o.Note, field+" of CephCluster/store") {
			t.Errorf("%s: %v %q", field, err, o.Note)
		}
	}
}

// Proves: CEPH-96, CEPH-S24
func TestCephFixedFieldsTakeTheirBaseline(t *testing.T) {
	installed := engine.Record{Outcome: "done", Identity: "fsid-1", Receipts: []engine.Receipt{{Kind: "CephCluster", Name: "store", UID: "incarnation-1", Basis: "fsid-1"}}}
	d := fixedFixture(func(s *api.CephClusterSpec) { s.Access.SSH.User = "other" })
	if _, err := d.fixedChange(installed); err != nil {
		t.Fatal("a cluster recorded by an earlier build takes its baseline", err)
	}
	if len(d.fixedReceipts("fsid-1")) != 9 {
		t.Fatal("each fixed group records its digest")
	}
}

// Proves: CEPH-52, CEPH-96
func TestCephAppliedSignOnCannotChange(t *testing.T) {
	signed := func(s *api.CephClusterSpec) {
		s.Access.Dashboard.OIDC = &api.CephOIDC{ProviderRef: "idp", ClientID: "dashboard"}
	}
	built := engine.Record{Outcome: "done", Identity: "fsid-1", Receipts: append(fixedFixture(signed).fixedReceipts("fsid-1"), engine.Receipt{Kind: signOnReceipt, Name: "store", UID: "active/1", Basis: "fsid-1"})}
	o, err := fixedFixture(func(s *api.CephClusterSpec) {
		s.Access.Dashboard.OIDC = &api.CephOIDC{ProviderRef: "idp", ClientID: "other"}
	}).fixedChange(built)
	if code, _ := diagnostics.RefusalCode(err); code != "ceph.change-unsupported" || !strings.HasPrefix(o.Note, signOnGroup) {
		t.Fatal("a change of an applied sign-on must block and name it", err, o.Note)
	}
	suspended := true
	if _, err := fixedFixture(func(s *api.CephClusterSpec) {
		s.Access.Dashboard.OIDC = &api.CephOIDC{ProviderRef: "idp", ClientID: "dashboard", Suspended: &suspended}
	}).fixedChange(built); err != nil {
		t.Fatal("suspending the sign-on is a live change", err)
	}
	if _, err := fixedFixture(nil).fixedChange(built); err == nil {
		t.Fatal("removing an applied sign-on must block")
	}
}
