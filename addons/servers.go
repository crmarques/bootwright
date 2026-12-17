package addons

import (
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var shipped = sync.OnceValue(func() map[string]map[string]bool { return grants(Catalog()) })

func grants(packages []Package, err error) map[string]map[string]bool {
	if err != nil {
		return nil
	}
	digests := map[string]map[string]bool{}
	grant := func(key, digest string) {
		if digests[key] == nil {
			digests[key] = map[string]bool{}
		}
		digests[key][digest] = true
	}
	for _, p := range packages {
		for _, c := range p.Descriptor.Spec.(*api.AddonSpec).Delivers {
			grant(c.Capability, p.Digest)
		}
		if role := api.RoleOf(p.Ref.Name); role != "" {
			grant(string(role), p.Digest)
		}
	}
	return digests
}

// Trusted reports whether the build ships this exact archive with the
// capability, or with the package role of that name (TRUST-46). The digest
// covers the descriptor and its name, so a matching name and version alone
// never grant the capability's privileges. An unreadable catalog grants none.
func (p Package) Trusted(capability string) bool {
	return p.Digest != "" && shipped()[capability][p.Digest]
}
