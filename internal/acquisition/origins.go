package acquisition

import (
	"net/url"
	"slices"
	"strings"
)

type Class string

const (
	ClassVendor           Class = "vendor"
	ClassPublic           Class = "public"
	ClassDeclared         Class = "declared"
	ClassVendorDelivery   Class = "vendor delivery"
	ClassHostRepositories Class = "host repositories"
	ClassMediaStore       Class = "media store"
	ClassArtifactCatalog  Class = "artifact catalog"
)

type Route string

const (
	RouteDirect           Route = "direct"
	RouteImageMirror      Route = "image mirror"
	RouteArtifactMirror   Route = "artifact mirror"
	RouteHostRepositories Route = "host repositories"
)

type Verification string

const (
	VerifyDigest             Verification = "digest"
	VerifyPublisherChecksum  Verification = "publisher checksum"
	VerifyPublisherSignature Verification = "publisher signature"
	VerifyPackageSigner      Verification = "package signer"
	VerifyTLS                Verification = "tls"
)

type Fact struct {
	Kind         string
	Artifact     string
	Version      string
	Origin       string
	Class        Class
	Route        Route
	Verification Verification
	Registry     string
	SHA256       string
	Bytes        int64
	Machines     []string
	Consumer     string
}

var vendorHosts = []string{
	"access.redhat.com", "api.openshift.com", "cdn.redhat.com", "cp.icr.io", "dd2.icr.io", "icr.io", "mirror.openshift.com", "public.dhe.ibm.com",
	"registry.access.redhat.com", "registry.connect.redhat.com", "registry.redhat.io", "subscription.rhsm.redhat.com",
}

var publicHosts = []string{
	"api.github.com", "auth.docker.io", "cdn.dl.k8s.io", "cdn.quay.io", "cdn01.quay.io", "cdn02.quay.io", "cdn03.quay.io", "cdn04.quay.io", "cdn05.quay.io", "cdn06.quay.io",
	"dl.k8s.io", "docker.io", "files.pythonhosted.org", "gcr.io", "get.helm.sh", "ghcr.io", "github.com", "objects.githubusercontent.com",
	"production.cloudfront.docker.com", "quay.io", "registry-1.docker.io", "registry.gitlab.com", "registry.k8s.io", "release-assets.githubusercontent.com",
	"storage.googleapis.com",
}

type Declared struct{ hosts []string }

func NewDeclared(hosts ...string) Declared {
	var declared Declared
	for _, host := range hosts {
		if host = normalHost(host); host != "" && !slices.Contains(declared.hosts, host) {
			declared.hosts = append(declared.hosts, host)
		}
	}
	slices.Sort(declared.hosts)
	return declared
}

func (d Declared) Has(host string) bool { return slices.Contains(d.hosts, normalHost(host)) }

func (d Declared) Hosts() []string { return slices.Clone(d.hosts) }

func Classify(host string, declared Declared) (Class, bool) {
	host = normalHost(host)
	switch {
	case slices.Contains(vendorHosts, host):
		return ClassVendor, false
	case slices.Contains(publicHosts, host):
		return ClassPublic, declared.Has(host)
	case declared.Has(host):
		return ClassDeclared, false
	}
	return ClassPublic, false
}

func ClassifyLocation(location string, declared Declared) Class {
	class, _ := Classify(LocationHost(location), declared)
	return class
}

func LocationHost(location string) string {
	if !strings.Contains(location, "://") {
		location = "https://" + location
	}
	parsed, err := url.Parse(location)
	if err != nil {
		return ""
	}
	return parsed.Host
}

func normalHost(host string) string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if index := strings.LastIndex(host, ":"); index >= 0 && !strings.Contains(host[index:], "]") {
		host = host[:index]
	}
	return strings.TrimSuffix(host, ".")
}
