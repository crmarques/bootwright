package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/plan"
)

// The plan's Update column bounds what a Ceph resource may change in place;
// objectChange is the driver that performs the change. The two must name the
// same kinds and the same kind of change.
func TestCephUpdateRowsMatchObjectChange(t *testing.T) {
	units := map[api.Kind]struct{ action, field string }{
		api.CephPlacementPolicy: {"policy", "rule"},
		api.CephPool:            {"pool", "size"},
		api.CephRBDImage:        {"rbd", "sizeBytes"},
		api.CephClient:          {"client", "access"},
		api.CephFilesystem:      {"filesystem", "name"},
		api.CephSubvolume:       {"subvolume", "sizeBytes"},
		api.CephObjectGateway:   {"gateway", "realm"},
		api.CephObjectUser:      {"object-user", "displayName"},
		api.CephObjectBucket:    {"object-bucket", "policy"},
		api.CephNFSExport:       {"nfs-export", "path"},
		api.CephSMBResource:     {"smb", "id"},
		api.CephNVMeoFSubsystem: {"nvmeof", "nqn"},
	}
	changeKinds := map[plan.Update]string{plan.UpdateGrowth: "CephCapacity", plan.UpdateScopedSettings: "CephObjectConfig"}
	for kind, unit := range units {
		contract, ok := plan.Contract(kind)
		if !ok {
			t.Fatal("no lifecycle row for", kind)
		}
		layout := cephLayout{core: object{"fsid": "fsid"}}
		job := cephJob{units: []nativeUnit{layout.unit(unit.action, object{unit.field: "1", "gateway": "store"})}}
		change := job.objectChange()
		if contract.Update == plan.UpdateCredentialRotation {
			u := job.units[0]
			u.bindings["rgwSTSKey"] = secretLeaf{"sts", "token"}
			if change.member != "" || len(gatewayLeaves(u)) != 1 {
				t.Fatalf("%s: plan row %q but no credential renewal driver", kind, contract.Update)
			}
			continue
		}
		switch want, changes := changeKinds[contract.Update]; {
		case changes && change.config.Kind != want:
			t.Fatalf("%s: plan row %q but the driver changes %q", kind, contract.Update, change.config.Kind)
		case !changes && contract.Update != plan.UpdateUnsupported:
			t.Fatalf("%s: plan row %q is not a change the driver knows", kind, contract.Update)
		case !changes && change.member != "":
			t.Fatalf("%s: the driver changes %q in place but the plan row says %q", kind, change.member, contract.Update)
		}
	}
	for _, kind := range api.Kinds() {
		if contract, _ := plan.Contract(kind); strings.HasPrefix(string(kind), "Ceph") && contract.Update != plan.UpdateUnsupported {
			if _, listed := units[kind]; !listed && kind != api.CephCluster && kind != api.CephReplication {
				t.Fatalf("%s has an in-place change row and no driver unit in this test", kind)
			}
		}
	}
}
