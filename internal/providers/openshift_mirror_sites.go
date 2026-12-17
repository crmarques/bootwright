package providers

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type mirrorSite struct {
	origin string
	where  api.PullLocation
}

func (s mirrorSite) path(repository string) (string, bool) {
	if !api.CoversRepository(s.origin, repository) {
		return "", false
	}
	return s.where.Repository + strings.TrimPrefix(repository, s.origin), true
}

// destination is the location of the Registry without the path of the
// origin, which the tool appends itself.
func (s mirrorSite) destination() (string, bool) {
	_, path, _ := strings.Cut(s.origin, "/")
	if path == "" {
		return s.where.Repository, true
	}
	return strings.CutSuffix(s.where.Repository, "/"+path)
}

type mirrorSites []mirrorSite

func (sites mirrorSites) path(repository string) (string, bool) {
	for _, s := range sites {
		if p, ok := s.path(repository); ok {
			return p, true
		}
	}
	return "", false
}

func (p *runtime) managedMirrors(object string) map[string]mirrorSites {
	found := map[string]mirrorSites{}
	if p.b == nil {
		return found
	}
	for _, route := range p.b.ImageSources[object] {
		for _, where := range route.Attempts {
			if where.Repository == route.Origin {
				continue
			}
			if r, ok := p.index["Registry/"+where.RegistryRef].Spec.(*api.RegistrySpec); ok && r.Managed != nil {
				found[where.RegistryRef] = append(found[where.RegistryRef], mirrorSite{route.Origin, where})
			}
		}
	}
	for ref, sites := range found {
		if _, ok := sites.path(api.ReleaseRepository); !ok {
			delete(found, ref)
		}
	}
	return found
}

// Only release planning selects releases (SERVICES-51); the value is its pinned digest or "".
func (p *runtime) mirroredReleases(object, name string, spec *api.OpenShiftClusterSpec) map[string]string {
	releases := map[string]string{}
	if len(p.managedMirrors(object)) == 0 {
		return releases
	}
	pin := func(version, image string) {
		if version == "" {
			return
		}
		_, digest, _ := strings.Cut(image, "@")
		if digest != "" || releases[version] == "" {
			releases[version] = digest
		}
	}
	pin(p.installationVersion(name, spec.Release.Version), "")
	target := p.releaseTarget(name)
	pin(target.Version, target.Image)
	build := p.op.Rebuilds[name]
	pin(build.Version, build.Image)
	for _, hop := range build.Steps {
		pin(hop.To, hop.Image)
	}
	return releases
}
