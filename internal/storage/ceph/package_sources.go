package ceph

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const PackageVersion = "ceph-packages-v1"

type PackageSource struct {
	CertificateRef  string              `json:"certificateRef"`
	Host            string              `json:"host"`
	Media           string              `json:"media,omitempty"`
	MediaSHA256     string              `json:"mediaSHA256,omitempty"`
	MediaSize       int64               `json:"mediaSize,omitempty"`
	Profile         string              `json:"profile"`
	PublicationPath string              `json:"publicationPath,omitempty"`
	Subscription    *SubscriptionSource `json:"subscription,omitempty"`
	URL             string              `json:"url,omitempty"`
}

type SubscriptionSource struct {
	ContentBaseURL string `json:"contentBaseURL"`
	Hostname       string `json:"hostname"`
}

type PackageRequest struct {
	LicenseAccepted                 bool            `json:"licenseAccepted"`
	PackageRepositoryTrustBundleRef string          `json:"packageRepositoryTrustBundleRef,omitempty"`
	RepositoryProxy                 string          `json:"repositoryProxy"`
	Sources                         []PackageSource `json:"sources"`
	Version                         string          `json:"version"`
}

func (p *PackageRequest) secretReferences() []string {
	if p == nil {
		return nil
	}
	references := []string{p.PackageRepositoryTrustBundleRef}
	for _, source := range p.Sources {
		references = append(references, source.CertificateRef)
	}
	return references
}

type PackageTree struct {
	Context, Media, MediaSHA256, Path string
	MediaSize                         int64
}

func packageSources(c api.Catalog, r Request, contextName string) (*PackageRequest, error) {
	cluster, _ := c.Find(api.CephCluster, r.Cluster)
	entitlement, _ := c.Find(api.Entitlement, cluster.Spec().Get("entitlementRef").Text())
	accepted := entitlement.Spec().Get("license", "accept").Bool()
	if !accepted {
		return nil, cephLicenseUnaccepted.Fail("the frozen IBM package entitlement has no accepted license", "review the provider license and declare Entitlement.spec.license.accept")
	}
	result := &PackageRequest{LicenseAccepted: accepted, PackageRepositoryTrustBundleRef: cluster.Spec().Get("packageRepositoryTrustBundleRef").Text(), Version: PackageVersion, Sources: []PackageSource{}}
	proxy, err := packageRepositoryProxy(c, cluster, r.PackageRepository)
	if err != nil {
		return nil, err
	}
	result.RepositoryProxy = proxy
	for _, host := range r.Hosts {
		hostMachine, _ := c.Find(api.Machine, host.Machine)
		m := hostMachine
		if host.Provided {
			m = bootstrapMachine(c, r)
		}
		profile, ok := c.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(m))
		if !ok || profile.Spec().Get("os", "family").Text() != "rhel" || profile.Spec().Get("os", "architecture").Text() != "x86_64" {
			return nil, cephPackageSourceUnsupported.Fail("Ceph package acquisition requires the owned RHEL x86_64 installation profile", "select the hosted DVD or subscription profile used to install each Ceph Machine")
		}
		var source PackageSource
		own := ""
		if host.Provided {
			own = machine.ProvidedSubscription(hostMachine)
		}
		if own != "" {
			source, err = subscriptionPackageSource(c, own, hostMachine.Identity(), "spec.os.provided.subscription.entitlementRef", "")
		} else if profile.Spec().Has("installer", "anaconda", "packageSource", "subscription") || !host.Provided && updatesFromSatellite(c, profile) {
			source, err = subscriptionPackageSource(c, profile.Spec().Get("subscription", "entitlementRef").Text(), profile.Identity(), "spec.subscription.entitlementRef", ", or select hostedTree")
		} else if host.Provided && machine.ProvidedUpdatesToLatest(hostMachine) && profile.Spec().Has("installer", "anaconda", "packageSource", "hostedTree") {
			err = providedLatestTreeRefusal(hostMachine, profile)
		} else if (managedos.UpdatesToRelease(profile) || managedos.UpdatesToLatest(profile)) && profile.Spec().Has("installer", "anaconda", "packageSource", "hostedTree") {
			err = updatedTreeRefusal(hostMachine, profile, host.Provided)
		} else {
			source, err = treePackageSource(c, profile, contextName)
		}
		if err != nil {
			return nil, err
		}
		source.Host, source.Profile = host.Name, profile.Name()
		result.Sources = append(result.Sources, source)
	}
	return result, nil
}

func treePackageSource(c api.Catalog, profile api.Object, contextName string) (PackageSource, error) {
	lent, gap, err := artifactserver.LendTree(c, profile, contextName)
	switch {
	case err != nil:
		return PackageSource{}, err
	case gap == artifactserver.TreeNotStoreMedia || gap == artifactserver.TreeLendable && !managedos.ValidMediaName(lent.Media):
		return PackageSource{}, cephPackageSourceUnsupported.Fail("Ceph dependencies require the installed Machine's pinned hosted DVD or its Satellite subscription", "import the provider DVD and select hostedTree, or select subscription to take them from the Satellite the Machine registers with")
	case gap == artifactserver.TreeNoHTTPSEndpoint:
		return PackageSource{}, cephPackageSourceUnsupported.Fail("the hosted DVD has no unique HTTPS endpoint at its declared address", "declare one HTTPS endpoint for the hostedTree server and address; package downloads require verified TLS")
	case gap == artifactserver.TreeNoCertificate:
		return PackageSource{}, failure("api.required", "the DVD package source requires its managed server's TLS certificate", "declare ArtifactServer.spec.tls.secretRef and its HTTPS endpoint")
	}
	return PackageSource{Media: lent.Media, PublicationPath: lent.PublicationPath, URL: lent.URL, CertificateRef: lent.CertificateRef}, nil
}

func providedLatestTreeRefusal(host, profile api.Object) error {
	return cephPackageSourceUnsupported.Fail(host.Identity()+" updates to the newest release of its major and would take its Ceph dependencies from the hosted DVD of the bootstrap profile "+profile.Identity()+
		", which a solve against the updated host would find older than the installed release",
		"declare spec.os.provided.subscription on "+host.Identity()+" with a managed Entitlement that declares spec.rhsm.satellite, or set spec.os.provided.updates.policy to toRelease on "+host.Identity()+" with the DVD's exact release")
}

func updatedTreeRefusal(host, profile api.Object, provided bool) error {
	updates, dvd, release := "updates to its release from an earlier minor's DVD", "so a solve against that DVD would be a downgrade", "with the DVD of its release"
	if managedos.UpdatesToLatest(profile) {
		updates, dvd, release = "updates to the newest release of its major from the DVD's minor", "so a solve against that DVD would not match the installed release", "and spec.os.version to the DVD's exact release"
	}
	if provided {
		return cephPackageSourceUnsupported.Fail(host.Identity()+" would take its Ceph dependencies from the hosted DVD of the bootstrap profile "+profile.Identity()+
			", which "+updates+", "+dvd,
			"declare spec.os.provided.subscription on "+host.Identity()+" with a managed Entitlement that declares spec.rhsm.satellite, or set spec.updates.policy to withinRelease on "+profile.Identity()+" "+release)
	}
	return cephPackageSourceUnsupported.Fail(host.Identity()+" installs from the hosted DVD of "+profile.Identity()+
		", which "+updates+" without a managed Satellite, so Ceph dependencies have no source at the installed release",
		"name a managed Entitlement that declares spec.rhsm.satellite in spec.subscription.entitlementRef on "+profile.Identity()+
			", or set spec.updates.policy to withinRelease there "+release+", or select subscription")
}

func subscriptionPackageSource(c api.Catalog, reference, owner, field, alternative string) (PackageSource, error) {
	entitlement, found := c.Find(api.Entitlement, reference)
	satellite := entitlement.Spec().Get("rhsm", "satellite")
	source := PackageSource{CertificateRef: satellite.Get("trustBundleRef").Text(),
		Subscription: &SubscriptionSource{ContentBaseURL: satellite.Get("contentBaseURL").Text(), Hostname: satellite.Get("hostname").Text()}}
	if !found || entitlement.Spec().Get("rhsm", "management").Text() == "external" || source.CertificateRef == "" || source.Subscription.ContentBaseURL == "" || source.Subscription.Hostname == "" {
		return PackageSource{}, cephPackageSourceUnsupported.Fail("Ceph dependencies from a subscription package source come from the Satellite of a managed registration, and "+owner+" declares none",
			"name a managed Entitlement that declares spec.rhsm.satellite with its trustBundleRef in "+field+" on "+owner+alternative)
	}
	if dottedPath(source.Subscription.ContentBaseURL) {
		return PackageSource{}, cephPackageSourceUnsupported.Fail("the Satellite content root of "+entitlement.Identity()+" holds a '.', '..' or backslash path segment, which package acquisition refuses",
			"set spec.rhsm.satellite.contentBaseURL on "+entitlement.Identity()+" to the content root without such a segment")
	}
	return source, nil
}

func updatesFromSatellite(c api.Catalog, profile api.Object) bool {
	if !managedos.UpdatesAtInstallation(profile) {
		return false
	}
	entitlement, found := c.Find(api.Entitlement, profile.Spec().Get("subscription", "entitlementRef").Text())
	return found && entitlement.Spec().Get("type").Text() == "redhatRhel" && entitlement.Spec().Get("rhsm", "management").Text() != "external" && entitlement.Spec().Has("rhsm", "satellite")
}

func dottedPath(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return true
	}
	decoded, err := url.PathUnescape(parsed.EscapedPath())
	return err != nil || strings.Contains(decoded, `\`) || slices.ContainsFunc(strings.Split(decoded, "/"), func(part string) bool { return part == "." || part == ".." })
}

func bindPackageSources(e lifecycle.Execution, packages *PackageRequest, readers DependencyProofs) (*PackageRequest, error) {
	if packages == nil {
		return nil, cephRequestInvalid.Fail("cluster apply has no frozen package source", "")
	}
	if readers == nil {
		return nil, cephUnconfigured.Fail("Ceph DVD proof reader is not bound", "")
	}
	proofs := e.ApplyProved
	if len(proofs) == 0 {
		proofs = e.Proved
	}
	bound := *packages
	bound.Sources = slices.Clone(bound.Sources)
	for i, source := range bound.Sources {
		if source.Subscription != nil {
			continue
		}
		tree, err := readers.PackageTree(proofs, source.Profile)
		if err != nil {
			return nil, err
		}
		if tree.Context == "" || tree.Media != source.Media || tree.Path != source.PublicationPath || tree.MediaSize <= 0 || len(tree.MediaSHA256) != 64 || strings.Trim(tree.MediaSHA256, "0123456789abcdef") != "" {
			return nil, cephProofMismatch.Fail("the DVD package source differs from its original apply publication", "restore the frozen hosted DVD publication")
		}
		bound.Sources[i].MediaSHA256, bound.Sources[i].MediaSize = tree.MediaSHA256, tree.MediaSize
	}
	return &bound, nil
}

func packageCertificateVariable(index int) string { return "packageCA" + strconv.Itoa(index) }

func bootstrapMachine(c api.Catalog, r Request) api.Object {
	for _, host := range r.Hosts {
		if host.Name == r.Bootstrap {
			m, _ := c.Find(api.Machine, host.Machine)
			return m
		}
	}
	return api.Object{}
}
