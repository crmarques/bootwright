package listing

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
)

func (t Tools) MirrorReleases(catalog api.Catalog) ([]mirrorfill.Release, error) {
	if mirror, declared := infrastructureservices.ImageMirrorOf(catalog); !declared || !mirror.Managed {
		return nil, nil
	}
	tools, err := controller.SelectTools(catalog)
	if err != nil {
		return nil, err
	}
	var releases []mirrorfill.Release
	for _, cluster := range catalog.OfKind(api.OpenShiftCluster) {
		digest, managed := agentinstall.MirroredRelease(catalog, cluster)
		if !managed {
			continue
		}
		version := cluster.Spec().Get("distribution", "release", "version").Text()
		index := slices.IndexFunc(tools, func(tool evidence.ToolRequest) bool {
			return tool.Kind == "openshift-clients" && tool.Compatibility == "openshift" && tool.Version == version
		})
		location := ""
		if index >= 0 {
			if location, err = t.SourceURL(tools[index]); err != nil {
				return nil, err
			}
		}
		signers, err := mirrorfill.ReleaseSigners(catalog, cluster)
		if err != nil {
			return nil, err
		}
		releases = append(releases, mirrorfill.Release{Client: mirrorfill.ReleaseClientFor(version, location), Cluster: cluster.Name(), Digest: digest,
			PullSecretRef: cluster.Spec().Get("install", "pullSecretRef").Text(), Signers: signers, Version: version})
	}
	return releases, nil
}

func (t Tools) mirrorReleaseAcquisitions(catalog api.Catalog, declared acquisition.Declared) ([]acquisition.Fact, error) {
	releases, err := t.MirrorReleases(catalog)
	if err != nil || len(releases) == 0 {
		return nil, err
	}
	mirror, _ := infrastructureservices.ImageMirrorOf(catalog)
	host := []string{mirror.Registry.Spec().Get("machineRef").Text()}
	var facts []acquisition.Fact
	for _, release := range releases {
		if err := release.Refusal(); err != nil {
			return nil, err
		}
		consumer := api.NewObject(api.OpenShiftCluster, release.Cluster, api.Value{}, api.Value{}).Identity()
		fact := func(kind, artifact, origin string, verification acquisition.Verification) acquisition.Fact {
			return acquisition.Fact{Kind: kind, Artifact: artifact, Version: release.Version, Origin: origin, Class: acquisition.ClassifyLocation(origin, declared),
				Route: acquisition.RouteDirect, Verification: verification, Machines: host, Consumer: consumer}
		}
		for _, repository := range openShiftReleaseRepositories {
			copied := fact("mirror release", repository, repository, acquisition.VerifyPublisherSignature)
			copied.Registry, _, _ = strings.Cut(repository, "/")
			facts = append(facts, copied)
		}
		facts = append(facts,
			fact("mirror release client", "openshift-clients", release.Client.URL, acquisition.VerifyPublisherChecksum),
			fact("mirror release client checksums", "openshift-clients", release.Client.Checksums, acquisition.VerifyTLS))
		if mirrorfill.SignsWith(release.Signers, mirrorfill.SignerSigstore) {
			attached := fact("mirror release signatures", infrastructureservices.OpenShiftReleaseRepository, infrastructureservices.OpenShiftReleaseRepository, acquisition.VerifyPublisherSignature)
			attached.Registry, _, _ = strings.Cut(infrastructureservices.OpenShiftReleaseRepository, "/")
			facts = append(facts, attached)
		}
		if mirrorfill.SignsWith(release.Signers, mirrorfill.SignerOpenPGP) {
			for _, store := range mirrorfill.ReleaseSignatureStores() {
				facts = append(facts, fact("mirror release signatures", infrastructureservices.OpenShiftReleaseRepository, store, acquisition.VerifyPublisherSignature))
			}
		}
	}
	return facts, nil
}

func clusterAcquisitions(catalog api.Catalog, controllerMachine string, declared acquisition.Declared) []acquisition.Fact {
	var facts []acquisition.Fact
	for _, cluster := range catalog.OfKind(api.OpenShiftCluster) {
		machines := append([]string{controllerMachine}, clusterNodes(cluster)...)
		distribution := cluster.Spec().Get("distribution")
		version := distribution.Get("release", "version").Text()
		if distribution.Get("type").Text() == "openshift" {
			for _, repository := range openShiftReleaseRepositories {
				if agentinstall.NeverContacted(catalog, cluster, repository) {
					continue
				}
				registry, _, _ := strings.Cut(repository, "/")
				facts = append(facts, acquisition.Fact{Kind: "release", Artifact: repository, Version: version, Origin: repository, Class: acquisition.ClassifyLocation(repository, declared),
					Route: acquisition.RouteDirect, Verification: acquisition.VerifyDigest, Registry: registry, Machines: machines, Consumer: cluster.Identity()})
			}
		} else {
			facts = append(facts, acquisition.Fact{Kind: "release", Artifact: "the release image its installer names", Version: version, Origin: "quay.io", Class: acquisition.ClassPublic,
				Route: acquisition.RouteDirect, Verification: acquisition.VerifyDigest, Registry: "quay.io", Machines: machines, Consumer: cluster.Identity()})
		}
		for _, source := range agentinstall.ImageDigestSources(catalog, cluster) {
			entry, _ := source.(map[string]any)
			mirrors, _ := entry["mirrors"].([]any)
			for _, mirror := range mirrors {
				location, _ := mirror.(string)
				origin, _ := entry["source"].(string)
				registry, _, _ := strings.Cut(location, "/")
				facts = append(facts, acquisition.Fact{Kind: "release mirror", Artifact: origin, Origin: location, Class: acquisition.ClassifyLocation(location, declared),
					Route: acquisition.RouteImageMirror, Verification: acquisition.VerifyDigest, Registry: registry, Machines: machines, Consumer: cluster.Identity()})
			}
		}
	}
	return facts
}
