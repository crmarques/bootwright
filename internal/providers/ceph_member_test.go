package providers

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// The driver switch took every Ceph kind with a cluster reference except
// CephReplication, which has its own driver.
func TestBindCephMembership(t *testing.T) {
	e := bindExample(t, "cloud-platform", fullRunner{}, exampleEdit{})
	seen := map[api.Kind]bool{}
	for _, o := range e.b.Objects {
		member, ok := o.Spec.(api.CephMember)
		if !ok {
			continue
		}
		seen[o.Kind] = true
		d := e.bound[o.Identity()]
		if o.Kind == api.CephReplication {
			if _, ok := d.(replication); !ok {
				t.Errorf("%s bound %T, want replication", o.Identity(), d)
			}
			continue
		}
		install, ok := d.(cephInstall)
		if !ok || install.cluster != member.CephClusterRef() {
			t.Errorf("%s bound %T, want cephInstall on %s", o.Identity(), d, member.CephClusterRef())
		}
	}
	for _, kind := range []api.Kind{api.CephPool, api.CephFilesystem, api.CephObjectGateway, api.CephObjectUser, api.CephObjectBucket} {
		if !seen[kind] {
			t.Errorf("cloud-platform no longer exercises %s", kind)
		}
	}
}

// Proves: CEPH-RESOURCES-1
func TestCredentialConsumerClassification(t *testing.T) {
	for id, want := range map[string]bool{
		"CephCluster/east": true, "CephPool/gone": true, "CephReplication/pair": true,
		"GitServer/git": false, "Machine/ceph-1": false,
	} {
		if got := servesService(id, engine.Record{}); got != want {
			t.Errorf("servesService(%s) = %v, want %v", id, got, want)
		}
	}
	if !servesService("AddonBinding/x", engine.Record{Recipe: &plan.Step{}}) {
		t.Error("a recipe record must still count as a service consumer")
	}
}
