package plan

import (
	"crypto/sha256"
	"fmt"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestProviderArmFailsClosed(t *testing.T) {
	// Proves: PROVIDERS-25
	g := graph{index: map[string]api.Object{}}
	provider := func(spec *api.MachineProviderSpec) api.Object {
		return api.Object{Kind: api.MachineProvider, Metadata: api.Metadata{Name: "host"}, Spec: spec}
	}
	got, err := g.immutable(provider(&api.MachineProviderSpec{Baremetal: &api.BaremetalProvider{}}))
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(`["baremetal",[]]`))); err != nil || got != want {
		t.Fatalf("baremetal identity moved: %q %v", got, err)
	}
	unknown := provider(&api.MachineProviderSpec{})
	if _, err := g.immutable(unknown); err == nil {
		t.Fatal("an unknown arm was hashed")
	}
	if err := g.builtin(unknown); err == nil {
		t.Fatal("an unknown arm was planned")
	}
}
