package agentinstall

import (
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestAnErasingPhysicalNodeOrdersTheClusterInstallationAfterItsErase(t *testing.T) {
	const wwn = "0x5000c500a1b2c3d4"
	retaining := physicalWithRoot(text("wwn", wwn), text("serialNumber", "EXAMPLE-RAID"), number("sizeBytes", "8192"))
	objects := retaining.Objects()
	for index, object := range objects {
		if object.Kind() == api.Machine && object.Name() == "metal-01" {
			objects[index] = object.WithSpec(object.Spec().WithPath(api.StringValue("metadataClear"), "hardware", "rootDisk", "onRemoval"))
		}
	}
	erasing := api.NewCatalog(objects)
	erase := reconciliation.ObjectRef{Kind: "Machine", Object: "metal-01", Family: reconciliation.PhysicalEraseFamily}
	if _, _, needs := onlyRequests(t, retaining); len(needs.ErasingMachines) != 0 || slices.Contains(eraseRequires(needs), erase) {
		t.Fatalf("a retaining node orders an erase: %+v", needs.ErasingMachines)
	}
	_, _, needs := onlyRequests(t, erasing)
	if !slices.Equal(needs.ErasingMachines, []string{"metal-01"}) || !slices.Equal(eraseRequires(needs), []reconciliation.ObjectRef{erase}) {
		t.Fatalf("an erasing node orders no erase: %+v", needs.ErasingMachines)
	}
}
