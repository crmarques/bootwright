package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

func oidcFixture(o *api.CephOIDC) cephInstall {
	spec := &api.CephClusterSpec{Access: api.CephAccess{Dashboard: api.CephDashboard{AdminRef: "dash", OIDC: o}}}
	return cephInstall{storage: storage{runtime: &runtime{index: map[string]api.Object{"CephCluster/store": {Spec: spec}}}, cluster: "store"}}
}

// Proves: CEPH-52, CEPH-95, CEPH-S24
func TestCephAppliedSignOnCannotChange(t *testing.T) {
	applied := &api.CephOIDC{ProviderRef: "idp", ClientID: "dashboard"}
	built := engine.Record{Outcome: "done", Identity: "fsid-1", Receipts: []engine.Receipt{
		{Kind: signOnReceipt, Name: "store", UID: "active/1", Basis: "fsid-1"},
		oidcFixture(applied).signOnDeclaredReceipt("fsid-1"),
	}}
	if _, err := oidcFixture(applied).signOnChange(built); err != nil {
		t.Fatal("an unchanged sign-on blocked", err)
	}
	suspended := true
	if _, err := oidcFixture(&api.CephOIDC{ProviderRef: "idp", ClientID: "dashboard", Suspended: &suspended}).signOnChange(built); err != nil {
		t.Fatal("suspending the sign-on is a live change", err)
	}
	for name, o := range map[string]*api.CephOIDC{
		"client id": {ProviderRef: "idp", ClientID: "other"},
		"removed":   nil,
	} {
		obs, err := oidcFixture(o).signOnChange(built)
		if code, _ := diagnostics.RefusalCode(err); code != "ceph.change-unsupported" || !strings.HasPrefix(obs.Note, "spec.access.dashboard.oidc of CephCluster/store") {
			t.Errorf("%s: a change of an applied sign-on must block and name it: %v %q", name, err, obs.Note)
		}
	}
	unsigned := engine.Record{Outcome: "done", Identity: "fsid-1"}
	if _, err := oidcFixture(applied).signOnChange(unsigned); err != nil {
		t.Fatal("adding a sign-on to a built cluster blocked", err)
	}
	bare := engine.Record{Outcome: "done", Identity: "fsid-1", Receipts: built.Receipts[:1]}
	if _, err := oidcFixture(applied).signOnChange(bare); err != unverifiedCeph {
		t.Fatal("a recorded sign-on without its declaration digest was accepted", err)
	}
}
