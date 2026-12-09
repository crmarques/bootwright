package custody

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/secrets"
)

// Pins names what each binding pins and what is current without reading any
// material, and holds a version only where a hold would.
func TestPinsNameEachBindingsVersionsAndTheCurrentOnes(t *testing.T) {
	ctx := context.Background()
	service, access, _, _ := serviceFixture(t, declarationYAML("alpha", ""))
	if _, err := service.Set(ctx, SetRequest{Name: "alpha", Input: secrets.Input{ValueFile: "value"}}); err != nil {
		t.Fatal(err)
	}
	binding, err := service.Bind(ctx, BindRequest{ContextName: "fixture", Names: []string{"alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	pinned, _ := currentVersion(access.session.snapshot, "alpha")
	current := pinned
	current.ID = "version-next"
	access.session.snapshot.Versions = append(access.session.snapshot.Versions, current)
	for index := range access.session.snapshot.Current {
		if access.session.snapshot.Current[index].Name == "alpha" {
			access.session.snapshot.Current[index].Version = current.ID
		}
	}
	reads := access.session.reads
	pins, err := service.Pins(ctx, PinsRequest{ContextName: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if version, found := pins.Pinned(binding.ID, "alpha"); !found || version != pinned.ID || pinned.ID == current.ID {
		t.Fatalf("the binding pins %q (%t), want %s, the version before %s", version, found, pinned.ID, current.ID)
	}
	if pins.Current["alpha"].ID != current.ID || !pins.Held("alpha", pinned.ID) {
		t.Fatalf("pins = %+v, want alpha current at %s and its pinned version held", pins, current.ID)
	}
	if access.session.reads != reads {
		t.Fatalf("reading pins read material %d times", access.session.reads-reads)
	}
}
