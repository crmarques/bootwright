package v1alpha1

import (
	"net/url"
	"strings"
)

// PlatformRepositories are the BaseOS and AppStream repositories that a
// MachineInstallProfile configures for the installed system.
type PlatformRepositories struct {
	BaseOS, AppStream string
}

// ConfiguredPlatformRepositories selects the one BaseOS and the one AppStream
// entry of the profile's configured repositories. Another count is no source.
func (s *MachineInstallProfileSpec) ConfiguredPlatformRepositories() (PlatformRepositories, bool) {
	var found PlatformRepositories
	if s.Customizations == nil || s.Customizations.Repositories == nil {
		return found, false
	}
	var baseos, appstream int
	for _, r := range s.Customizations.Repositories.Configure {
		switch platformRepositoryKind(r.BaseURL) {
		case "baseos":
			found.BaseOS = strings.TrimRight(r.BaseURL, "/")
			baseos++
		case "appstream":
			found.AppStream = strings.TrimRight(r.BaseURL, "/")
			appstream++
		}
	}
	return found, baseos == 1 && appstream == 1 && found.BaseOS != found.AppStream
}

func platformRepositoryKind(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	parts := strings.Split(strings.Trim(strings.ToLower(u.Path), "/"), "/")
	if n := len(parts); n > 1 && parts[n-1] == "os" {
		parts = parts[:n-1]
	}
	switch parts[len(parts)-1] {
	case "baseos", "appstream":
		return parts[len(parts)-1]
	}
	return ""
}

// CephPlatformSource names where an installed Ceph host's platform packages
// come from: the Satellite that its Entitlement declares, else its configured
// repositories. ok is false when the profile offers neither.
func CephPlatformSource(profile *MachineInstallProfileSpec, entitlement *EntitlementSpec) (*Satellite, PlatformRepositories, bool) {
	if profile.Subscription != nil && entitlement != nil && entitlement.RHSM.Satellite != nil {
		return entitlement.RHSM.Satellite, PlatformRepositories{}, true
	}
	repositories, ok := profile.ConfiguredPlatformRepositories()
	return nil, repositories, ok
}
