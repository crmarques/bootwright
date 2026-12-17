package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

func TestManagedBootstrapFollowsHostCapabilitiesPerTarget(t *testing.T) {
	objects, packages := exampleDocuments(t)
	plan, err := PlanBindings(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	var bootstrap []string
	for _, run := range plan {
		if run.Delivery == "bootstrap" {
			bootstrap = append(bootstrap, run.BindingRef+"/"+run.TargetName)
			if run.RepositoryRef == "" {
				t.Fatal("bootstrap lost the destination")
			}
		}
	}
	if len(bootstrap) == 0 || bootstrap[len(bootstrap)-1] != "git-server/hub-east" {
		t.Fatal(bootstrap)
	}
	slices.Sort(bootstrap)
	want := []string{"cert-manager/hub-east", "data-foundation/hub-east", "data-foundation/ocp-east", "git-server/hub-east", "gitlab-services/hub-east", "guest-bridge/ocp-east", "nmstate/ocp-east", "node-networks/ocp-east", "secondary-networks/ocp-east", "virtualization/ocp-east"}
	if !slices.Equal(bootstrap, want) {
		t.Fatalf("unexpected bootstrap set %v", bootstrap)
	}
}

func TestImagePinRequiresFullDigest(t *testing.T) {
	image := MachineImageSpec{Artifact: "live.iso"}
	for _, pin := range []string{strings.Repeat("f", 64), "", "bad", strings.Repeat("A", 64)} {
		image.SHA256 = pin
		if (image.validate() == nil) != (pin == "" || pin == strings.Repeat("f", 64)) {
			t.Errorf("unexpected digest admission %q", pin)
		}
	}
}

func TestOSDSerialSelection(t *testing.T) {
	machine := &MachineSpec{Hardware: &MachineHardware{DataDisks: []DataDisk{{SerialNumber: "D01", SizeBytes: 4096}}}}
	g := cephValidation{claimed: map[[4]string]bool{}}
	selectDisk := func(s string) bool {
		_, ok := g.osdDevices(machine, "host", map[string]any{"data_devices": map[string]any{"paths": []any{"/dev/disk/by-serial/" + s}}})
		return ok
	}
	if selectDisk("xD01") || selectDisk("../D01") || !selectDisk("D01") || selectDisk("D01") {
		t.Fatal("a serial selector must claim one whole disk exactly once")
	}
}
