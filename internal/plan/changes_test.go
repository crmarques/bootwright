package plan

import (
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

func specOf[T any](t *testing.T, b *blueprint.Admission, id string) *T {
	t.Helper()
	for _, o := range b.Objects {
		if o.Identity() == id {
			if s, ok := o.Spec.(*T); ok {
				return s
			}
		}
	}
	t.Fatalf("no %s", id)
	return nil
}

// Proves: PLAN-71, PLAN-27, PLAN-29
func TestExplainNamesChangedFieldsWithTheirClass(t *testing.T) {
	before, after := example(t, "cloud-platform"), example(t, "cloud-platform")
	const machine = "Machine/ceph-dc1-01"
	if got := Explain(before, after, machine); len(got) != 0 {
		t.Fatal("an unchanged input reports changes", got)
	}
	m := specOf[api.MachineSpec](t, after, machine)
	m.SiteRef = "dc2"
	m.OS.Install.ProfileRef = "rhel-ceph-other"
	m.Network.Addresses[0].Address = "198.51.100.99"
	m.Hardware.DataDisks[0].OnRemoval = "retain"
	for i := range after.Objects {
		if after.Objects[i].Identity() == machine {
			after.Objects[i].Metadata.Labels = map[string]string{"role": "other"}
		}
	}
	specOf[api.BareMetalHostSpec](t, after, "BareMetalHost/ceph-dc1-01").BMC.Address = "https://bmc-other.example.test/redfish/v1/Systems/1"
	specOf[api.MachineInstallProfileSpec](t, after, "MachineInstallProfile/rhel-ceph-node").OS.Version = "9.7"
	got := map[string]map[string]string{}
	for _, change := range Explain(before, after, machine) {
		if change.Change != ObjectChanged {
			t.Fatal(change)
		}
		got[change.Object] = map[string]string{}
		for _, f := range change.Fields {
			got[change.Object][f.Path] = f.Class
		}
	}
	want := map[string]map[string]string{
		machine: {
			"spec.siteRef":                         ClassImmutable,
			"spec.os.install.profileRef":           ClassInitial,
			"spec.network.addresses[ssh].address":  ClassImmutable,
			"spec.hardware.dataDisks[0].onRemoval": "",
			"metadata.labels.cluster":              "",
			"metadata.labels.component":            "",
			"metadata.labels.node-role":            "",
			"metadata.labels.platform":             "",
			"metadata.labels.provider":             "",
			"metadata.labels.role":                 "",
			"metadata.labels.site":                 "",
		},
		"BareMetalHost/ceph-dc1-01":            {"spec.bmc.address": ClassImmutable},
		"MachineInstallProfile/rhel-ceph-node": {"spec.os.version": ClassInitial},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// Proves: PLAN-71
func TestExplainNeverComparesSecretFields(t *testing.T) {
	b := example(t, "cloud-platform")
	got := Explain(b, b, "Secret/gitlab-owner-token")
	if len(got) != 1 || got[0].Change != SecretVersionChanged || got[0].Fields != nil {
		t.Fatal(got)
	}
}

func TestBoundedPaths(t *testing.T) {
	fields := []FieldChange{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}, {Path: "e"}}
	if got := Bounded(fields, 3); got != "a, b, c and 2 more" {
		t.Fatal(got)
	}
	if got := Bounded(fields[:2], 3); got != "a, b" {
		t.Fatal(got)
	}
}
