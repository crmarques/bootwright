package v1alpha1

import (
	"cmp"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ServiceAddress resolves a selected endpoint without DNS or controller access.
// The caller passes the admitted managed service and its hosting Machine.
func ServiceAddress(objects []Object, svc ManagedService, endpoint string) (string, error) {
	if len(svc.Endpoints) == 0 && endpoint == "" && svc.BindAddress != "" {
		return svc.BindAddress, nil
	}
	var ref string
	for _, e := range svc.Endpoints {
		if e.Name == endpoint || endpoint == "" && len(svc.Endpoints) == 1 {
			ref = e.AddressRef
			break
		}
	}
	var domain string
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *EnvironmentSpec:
			domain = cmp.Or(s.Domains.Machines, s.Domains.Base)
		case *MachineSpec:
			if o.Metadata.Name != svc.MachineRef || s.Network == nil {
				continue
			}
			for _, c := range s.Network.Contacts {
				if c.Name == ref {
					return c.Address, nil
				}
			}
			for _, a := range s.Network.Addresses {
				if a.Name == ref {
					return a.Address, nil
				}
			}
		}
	}
	if ref == "fqdn" && domain != "" {
		return svc.MachineRef + "." + domain, nil
	}
	return "", fmt.Errorf("unresolved endpoint on Machine/%s", svc.MachineRef)
}

type EgressSelection struct {
	ProfileRef string             `json:"profileRef,omitempty"`
	Policy     *EgressProfileSpec `json:"policy,omitempty"`
	File       string             `json:"file"`
	Field      string             `json:"field"`
	Inherited  bool               `json:"inherited"`
	Suppressed bool               `json:"suppressed"`
}

func (b *ResolvedBlueprint) EgressSelections() map[string]EgressSelection {
	index := objectIndex(b.Objects)
	out := map[string]EgressSelection{}
	for _, o := range b.Objects {
		field := "spec.egressProfileRef"
		var ref string
		switch s := o.Spec.(type) {
		case *MachineSpec:
			ref = s.EgressProfileRef
		case *MachineInstallProfileSpec:
			ref = s.EgressProfileRef
		case *OpenShiftClusterSpec:
			ref = s.Install.EgressProfileRef
			field = "spec.install.egressProfileRef"
		case *CephClusterSpec:
			ref = s.Networking.EgressProfileRef
			field = "spec.networking.egressProfileRef"
		default:
			continue
		}
		origin, ok := b.Origin(o.Identity(), field)
		if !ok {
			continue
		}
		profile, _ := lookup[EgressProfileSpec](index, EgressProfile, ref)
		out[o.Identity()] = EgressSelection{ref, profile, origin.File, origin.Path, origin.Inherited, origin.Suppressed}
	}
	return out
}

// ImageRoute retains origin identity even if the source may never be contacted.
// Attempts are ordered, and only carry the location's own read credentials.
type ImageRoute struct {
	Origin   string         `json:"origin"`
	Attempts []PullLocation `json:"attempts"`
}
type PullLocation struct {
	RegistryRef    string `json:"registryRef"`
	Repository     string `json:"repository"`
	CredentialsRef string `json:"credentialsRef,omitempty"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
	Verification   string `json:"verification"`
}

func (l RegistryLocation) resolve(objects []Object, index map[string]Object) (PullLocation, error) {
	r, ok := lookup[RegistrySpec](index, Registry, l.RegistryRef)
	if !ok {
		return PullLocation{}, fmt.Errorf("unknown Registry/%s", l.RegistryRef)
	}
	out := PullLocation{RegistryRef: l.RegistryRef, Verification: "verified"}
	if x := r.External; x != nil {
		u, err := url.Parse(x.URL)
		if err != nil {
			return out, err
		}
		out.Repository = strings.ToLower(u.Host)
		out.CredentialsRef = x.CredentialsRef
		if x.TLS != nil {
			out.TrustBundleRef = x.TLS.TrustBundleRef
			out.Verification = cmp.Or(x.TLS.Verification, "verified")
		}
	} else {
		m := r.Managed
		host, err := ServiceAddress(objects, m.ManagedService, l.EndpointRef)
		if err != nil {
			return out, err
		}
		port := 5000
		if m.Port != nil {
			port = *m.Port
		}
		out.Repository = net.JoinHostPort(strings.ToLower(host), strconv.Itoa(port))
		out.CredentialsRef = m.PullCredentialsRef
		out.TrustBundleRef = m.TrustBundleRef
	}
	if l.RepositoryPrefix != "" {
		out.Repository += "/" + l.RepositoryPrefix
	}
	return out, nil
}

func (s ImageSource) route(objects []Object, index map[string]Object) (ImageRoute, error) {
	origin, err := s.RegistryLocation.resolve(objects, index)
	if err != nil {
		return ImageRoute{}, err
	}
	route := ImageRoute{Origin: origin.Repository}
	used := map[string]bool{origin.Repository: true}
	for _, m := range s.Mirrors {
		pull, err := m.resolve(objects, index)
		if err != nil {
			return route, err
		}
		if used[pull.Repository] {
			return route, fmt.Errorf("duplicate registry route %s", pull.Repository)
		}
		used[pull.Repository] = true
		route.Attempts = append(route.Attempts, pull)
	}
	if s.SourcePolicy != "NeverContactSource" {
		route.Attempts = append(route.Attempts, origin)
	}
	if len(route.Attempts) == 0 {
		return route, fmt.Errorf("missing mirror for %s", route.Origin)
	}
	return route, nil
}
