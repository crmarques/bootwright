package plan

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"slices"
	"testing"
)

// Proves: PLAN-9
func TestLifecycleContracts(t *testing.T) {
	for _, k := range api.Kinds() {
		c, ok := Contract(k)
		if !ok || c.Create == "" || c.Observe == "" || c.Update == 0 || c.Replace == 0 || c.Remove == 0 || c.Recovery == 0 || c.Recover == "" {
			t.Fatal(k)
		}
	}
	for _, s := range []Step{{Object: "CephCluster/a", Action: "configure"}, {Object: "Machine/m", Action: "join"}, {Object: "Unknown/x", Action: "verify"}} {
		if (&Plan{Steps: []Step{s}}).CheckLifecycle() == nil {
			t.Fatal(s)
		}
	}
	for _, s := range []Step{{Object: "GitServer/g", Action: "configure"}, {Object: "CephObjectUser/a", Action: "configure"}, {Object: "OpenShiftCluster/a", Action: "join"}} {
		if s.CheckRemoval() == nil {
			t.Fatal(s)
		}
	}
	if err := (Step{Object: "CephCluster/a", Action: "install"}).CheckRemoval(); err != nil {
		t.Fatal(err)
	}
}

// Proves: CEPH-RESOURCES-55
func TestReplicationRemovesOnItsOwn(t *testing.T) {
	if err := (Step{Object: "CephReplication/mirror", Action: "configure"}).CheckRemoval(); err != nil {
		t.Fatal(err)
	}
	if c, _ := Contract(api.CephReplication); !c.DataLoss || c.Remove.String() != "verified withdrawal" {
		t.Fatal("a withdrawal ends the protection of the images and must be consented as data loss")
	}
}

// A zero enum prints as invalid, so an unset column cannot pass as a value.
func TestLifecycleEnumZeroIsInvalid(t *testing.T) {
	for _, text := range []string{Update(0).String(), Replace(0).String(), Remove(0).String(), RecoveryEvidence(0).String(), Update(200).String()} {
		if text != "invalid" {
			t.Fatal(text)
		}
	}
	if Update(UpdateUnsupported).String() != "unsupported" || Remove(RemoveWithCluster).String() != "with cluster" {
		t.Fatal("enum text moved")
	}
}

// Proves: SECRETS-22
//
// A reserved part that no operator can set or recover would strand the
// credential it names.
func TestPinnedPartsAreSettable(t *testing.T) {
	pinned := 0
	for _, k := range api.Kinds() {
		c, _ := Contract(k)
		for _, part := range c.PinnedParts() {
			pinned++
			if !slices.Contains(c.SettableParts(), part) {
				t.Errorf("%s pins %q but 'secrets set --of' refuses it", k, part)
			}
		}
	}
	if pinned == 0 {
		t.Fatal("no kind pins a part")
	}
}
