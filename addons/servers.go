package addons

import (
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var shippedServers = sync.OnceValue(func() map[api.AddonRef]string {
	packages, err := Catalog()
	if err != nil {
		return nil
	}
	digests := map[api.AddonRef]string{}
	for _, p := range packages {
		if p.Descriptor.Spec.(*api.AddonSpec).Provides("gitServer") {
			digests[p.Ref] = p.Digest
		}
	}
	return digests
})

// TrustedGitServer checks the immutable shipped descriptor and archive.
// Matching the name and version alone never grants management privileges.
func (p Package) TrustedGitServer() bool {
	return p.Digest != "" && p.Digest == shippedServers()[p.Ref]
}
