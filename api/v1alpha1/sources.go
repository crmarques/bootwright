package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

type RegistryLocation struct {
	RegistryRef      string `json:"registryRef"`
	EndpointRef      string `json:"endpointRef,omitempty"`
	RepositoryPrefix string `json:"repositoryPrefix,omitempty"`
}

type ImageSource struct {
	RegistryLocation
	SourcePolicy string             `json:"sourcePolicy,omitempty" enum:"AllowContactingSource,NeverContactSource"`
	Mirrors      []RegistryLocation `json:"mirrors,omitzero"`
}

var repositoryPath = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+|/)[a-z0-9]+)*$`)
var imageVersion = regexp.MustCompile(`^(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})$`)
var packageVersion = regexp.MustCompile(`^[0-9][A-Za-z0-9._+~^]*-[A-Za-z0-9._+~^]+$`)

func relativeImage(image string) bool {
	i := strings.IndexAny(image, ":@")
	return i > 0 && repositoryPath.MatchString(image[:i]) && imageVersion.MatchString(image[i:]) && image[i:] != ":latest"
}

func (r CephRelease) valid() bool {
	return relativeImage(r.DaemonImage) && packageVersion.MatchString(r.HostPackageVersion)
}
func (r CephRelease) validate() error {
	if !r.valid() {
		return errors.New("expected a relative daemonImage with a pinned tag or digest and an exact hostPackageVersion")
	}
	return nil
}

func (r PackageRepository) validate() error {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(r.URL, "?#") {
		return errors.New("expected an HTTPS package repository without credentials, query or fragment")
	}
	return nil
}

func (g *infrastructure) validateSources(owner string, sources []ImageSource) error {
	if len(sources) == 0 {
		return errors.New("at least one image source is required")
	}
	origins := map[string]bool{}
	for i, src := range sources {
		if src.SourcePolicy == "NeverContactSource" && len(src.Mirrors) == 0 {
			return errors.New("NeverContactSource requires a mirror")
		}
		seen := map[RegistryLocation]bool{}
		for _, location := range append([]RegistryLocation{src.RegistryLocation}, src.Mirrors...) {
			if seen[location] || location.RepositoryPrefix != "" && !repositoryPath.MatchString(location.RepositoryPrefix) {
				return fmt.Errorf("image source %d has a duplicate or invalid registry path", i)
			}
			seen[location] = true
			if err := g.server(Registry, ServerReference{location.RegistryRef, location.EndpointRef}); err != nil {
				return fmt.Errorf("image source %d: %w", i, err)
			}
		}
		route, err := src.route(g.objects, g.index)
		if err != nil {
			return fmt.Errorf("image source %d: %w", i, err)
		}
		if origins[route.Origin] {
			return fmt.Errorf("image source %d repeats a registry path", i)
		}
		origins[route.Origin] = true
		g.imageSources[owner] = append(g.imageSources[owner], route)
	}
	if strings.HasPrefix(owner, string(OpenShiftCluster)+"/") {
		return releaseComponentsMapped(g.imageSources[owner])
	}
	return nil
}

// The pinned release metadata needs the network, so validation decides by
// the vendor's documented pair of repositories.
const (
	ReleaseRepository          = "quay.io/openshift-release-dev/ocp-release"
	ReleaseComponentRepository = "quay.io/openshift-release-dev/ocp-v4.0-art-dev"
)

func coversRepository(origin, repository string) bool {
	return origin == repository || strings.HasPrefix(repository, origin+"/")
}

// A route that names the release repository alone leaves the components,
// which live beside it, to the origin or to a failed pull at bootstrap.
func releaseComponentsMapped(routes []ImageRoute) error {
	var release, components bool
	for _, route := range routes {
		release = release || route.Origin == ReleaseRepository
		components = components || coversRepository(route.Origin, ReleaseComponentRepository)
	}
	if release && !components {
		return &codedError{"openshift.release-components-unmapped", fmt.Errorf("a route for %s requires a route that covers %s, or one route for their common prefix", ReleaseRepository, ReleaseComponentRepository)}
	}
	return nil
}

// NoProxyEntry is a bypass entry as proxies and installers write it: a
// wildcard domain `*.example.test` is the suffix `.example.test`.
func NoProxyEntry(entry string) string {
	if rest, ok := strings.CutPrefix(entry, "*."); ok {
		return "." + rest
	}
	return entry
}

func (e EgressProfileSpec) validate() error {
	seen := map[string]bool{}
	for i, s := range e.NoProxy {
		entry := NoProxyEntry(s)
		_, cidrErr := netip.ParsePrefix(entry)
		if seen[entry] || s == "" || s != "*" && cidrErr != nil && !validHost(strings.TrimPrefix(entry, ".")) {
			return fmt.Errorf("spec.noProxy[%d] requires a distinct host, domain, wildcard domain, CIDR or a lone *; a host with a port is refused", i)
		}
		seen[entry] = true
	}
	return nil
}
