package addons

import (
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var shipped = sync.OnceValue(func() map[string]map[string]bool {
	packages, err := Catalog()
	if err != nil {
		return nil
	}
	digests := map[string]map[string]bool{}
	for _, p := range packages {
		for _, c := range p.Descriptor.Spec.(*api.AddonSpec).Delivers {
			if digests[c.Capability] == nil {
				digests[c.Capability] = map[string]bool{}
			}
			digests[c.Capability][p.Digest] = true
		}
	}
	return digests
})

// Trusted reports whether the build ships this exact archive with the
// capability. The digest covers the descriptor and its name, so a matching
// name and version alone never grant the capability's privileges.
func (p Package) Trusted(capability string) bool {
	return p.Digest != "" && shipped()[capability][p.Digest]
}
