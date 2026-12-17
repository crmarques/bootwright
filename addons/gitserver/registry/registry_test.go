package registry

import (
	"testing"

	"github.com/crmarques/bootwright/addons"
)

// Admission can verify trust without importing native drivers. Keep the
// controller build and the admitted capabilities in lockstep.
func TestServerCatalog(t *testing.T) {
	// Proves: GIT-60
	packages, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range packages {
		if !p.Trusted("gitServer") {
			continue
		}
		n++
		if Lookup(p) == nil {
			t.Errorf("%v has no factory", p.Ref)
		}
		bumped := p
		bumped.Ref.Version = "99.0.0"
		if Lookup(bumped) == nil {
			t.Errorf("%v needs a registry edit for a version bump", p.Ref)
		}
		p.Digest = "changed"
		if Lookup(p) != nil {
			t.Errorf("accepted substituted package %v", p.Ref)
		}
	}
	if n == 0 || n != len(serverAdapters) {
		t.Fatalf("%d servers and %d factories", n, len(serverAdapters))
	}
}
