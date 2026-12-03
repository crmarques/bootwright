package mirrorfill

import (
	"reflect"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var _ lifecycle.Hosts = Files{}

func TestFillIsPlacedOnItsPlacementMachineUnlessLocal(t *testing.T) {
	request, block := filesRequest(t)
	got, err := NewFiles(nil, clientArtifacts).Hosts(block)
	if err != nil {
		t.Fatal(err)
	}
	want := []capability.HostUse{}
	if !request.Placement.Local() {
		want = []capability.HostUse{{Machine: request.Placement.Machine, Use: capability.Placed}}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hosts = %v, want %v", got, want)
	}
	plan := planned(t, installedMirrorCatalog(), clientArtifacts)
	digest, err := reconciliation.RequestDigest(plan.Definitions[0])
	if err != nil {
		t.Fatal(err)
	}
	installed := reconciliation.Block{BlockDefinition: plan.Definitions[0], RequestDigest: digest}
	got, err = NewFiles(nil, clientArtifacts).Hosts(installed)
	if err != nil {
		t.Fatal(err)
	}
	want = []capability.HostUse{{Machine: "mirror", Use: capability.Placed}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("installed Hosts = %v, want %v", got, want)
	}
}
