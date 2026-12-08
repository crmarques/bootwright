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
	Signers                         PackageSigners  `json:"signers"`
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

func packageSources(c api.Catalog, r Request, contextName, ownershipID string) (*PackageRequest, error) {
	cluster, _ := c.Find(api.CephCluster, r.Cluster)
	entitlement, _ := c.Find(api.Entitlement, cluster.Spec().Get("entitlementRef").Text())
	accepted := entitlement.Spec().Get("license", "accept").Bool()
	if !accepted {
		return nil, cephLicenseUnaccepted.Fail("the frozen IBM package entitlement has no accepted license", "review the provider license and declare Entitlement.spec.license.accept")
	}
	signers, err := packageSigners(c, cluster)
	if err != nil {
		return nil, err
	}
	result := &PackageRequest{LicenseAccepted: accepted, PackageRepositoryTrustBundleRef: cluster.Spec().Get("packageRepositoryTrustBundleRef").Text(), Signers: signers, Version: PackageVersion, Sources: []PackageSource{}}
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
		origin := managedos.PackageOrigin(hostMachine, profile, c, packageRepositoryIDs(profile, r))
		var source PackageSource
		switch origin {
		case managedos.OriginDVD:
			source, err = treePackageSource(c, profile, contextName, ownershipID)
		case managedos.OriginSatellite:
			if own := machine.ProvidedSubscription(hostMachine); host.Provided && own != "" {
				source, err = subscriptionPackageSource(c, own, hostMachine.Identity(), "spec.os.provided.subscription.entitlementRef", "")
			} else {
				source, err = subscriptionPackageSource(c, profile.Spec().Get("subscription", "entitlementRef").Text(),
					profile.Identity(), "spec.subscription.entitlementRef", ", or select hostedTree")
			}
		default:
			err = packageOriginRefusal(hostMachine, profile, origin)
		}
		if err != nil {
			return nil, err
		}
		source.Host, source.Profile = host.Name, profile.Name()
		result.Sources = append(result.Sources, source)
	}
	return result, nil
}

func treePackageSource(c api.Catalog, profile api.Object, contextName, ownershipID string) (PackageSource, error) {
	lent, gap, err := artifactserver.LendTree(c, profile, contextName, ownershipID)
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

func packageOriginRefusal(host, profile api.Object, origin managedos.Origin) error {
	return cephPackageSourceUnsupported.Fail(host.Identity()+" uses "+profile.Identity()+
		" for Ceph package selection and its RHEL package origin is "+string(origin)+". Ceph dependencies require the DVD of the installed release or the managed Satellite that supplies its RHEL packages",
		"select subscription with a managed Satellite, update from a managed Satellite alone, or set spec.updates.policy to none with the DVD of the installed release. For a provided host declare its own spec.os.provided.subscription with a managed Satellite, or remove the provided update and use the bootstrap DVD of its installed release")
}

func packageRepositoryIDs(profile api.Object, request Request) []string {
	repository := strings.TrimRight(request.PackageRepository, "/")
	var ids []string
	for _, repo := range profile.Spec().Get("customizations", "repositories", "configure").Items() {
		if repository != "" &&
			strings.TrimRight(repo.Get("baseURL").Text(), "/") == repository &&
			(!repo.Has("gpgCheck") || repo.Get("gpgCheck").Bool()) {
			ids = append(ids, repo.Get("id").Text())
		}
	}
	return ids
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
			return nil, cephProofMismatch.Fail("the DVD package source differs from its original apply publication", "")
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
