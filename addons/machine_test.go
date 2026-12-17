package addons

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: OS-63, OS-64, OS-65
func TestDayTwoHostAddOnsAreShippedMachinePackages(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"rhel-time-sync": "timeSync", "rhel-hostname": "hostName", "rhel-ssh-sources": "sshSources"}
	for _, p := range catalog {
		capability, ok := want[p.Ref.Name]
		if !ok {
			continue
		}
		delete(want, p.Ref.Name)
		spec := p.Descriptor.Spec.(*api.AddonSpec)
		if spec.Target.Kind != api.Machine || !spec.Provides(capability) || len(spec.Flow) != 1 {
			t.Fatalf("%s: wrong target, capability or flow", p.Ref.Name)
		}
		step := spec.Flow[0].Ansible
		if step == nil || step.Retry != "safe" || step.Undo != "" || !slices.Equal(step.Values, []string{spec.Inputs.Values[0].Name}) {
			t.Fatalf("%s: step must be a safe retry without undo that takes its one value", p.Ref.Name)
		}
		library := 0
		for name := range p.Tree("ansible/library") {
			if name != "" {
				library++
			}
		}
		if library != 1 {
			t.Fatalf("%s: expected one module, found %d", p.Ref.Name, library)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing add-ons: %v", want)
	}
}
