package listing

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

type Contact struct{ Host, Purpose string }

type Tools struct {
	SourceURL func(evidence.ToolRequest) (string, error)
	Contacts  func(evidence.ToolRequest) ([]Contact, error)
}

var openShiftReleaseRepositories = []string{infrastructureservices.OpenShiftReleaseRepository, infrastructureservices.OpenShiftComponentRepository}

func (t Tools) List(catalog api.Catalog) ([]acquisition.Fact, error) {
	declared := ListedOrigins(catalog)
	controllerFacts, controllerMachine, err := t.controllerAcquisitions(catalog, declared)
	if err != nil {
		return nil, err
	}
	fills, err := t.mirrorFillAcquisitions(catalog, declared)
	if err != nil {
		return nil, err
	}
	images, err := imageAcquisitions(catalog, declared)
	if err != nil {
		return nil, err
	}
	releases, err := t.mirrorReleaseAcquisitions(catalog, declared)
	if err != nil {
		return nil, err
	}
	acquired := append(append(append(controllerFacts, fills...), images...), releases...)
	acquired = append(acquired, clusterAcquisitions(catalog, controllerMachine, declared)...)
	acquired = append(acquired, storageAcquisitions(catalog, controllerMachine, declared)...)
	acquired = append(acquired, operatorAcquisitions(catalog, declared)...)
	acquired = append(acquired, machineRepositoryAcquisitions(catalog, declared)...)
	acquired = append(acquired, mediaAcquisitions(catalog, controllerMachine)...)
	return withRegistryHosts(acquired, declared), nil
}

func mediaAcquisitions(catalog api.Catalog, controllerMachine string) []acquisition.Fact {
	var facts []acquisition.Fact
	for _, image := range catalog.OfKind(api.MachineImage) {
		digest := strings.TrimPrefix(image.Spec().Get("checksum").Text(), "sha256:")
		facts = append(facts, acquisition.Fact{Kind: "installation media", Artifact: image.Spec().Get("bootMedia").Text(), Class: acquisition.ClassMediaStore,
			Route: acquisition.RouteDirect, Verification: pinnedOr(digest, acquisition.VerifyTLS),
			Origin: "the file or URL media add named", SHA256: digest, Machines: []string{controllerMachine}, Consumer: image.Identity()})
	}
	for _, profile := range catalog.OfKind(api.MachineInstallProfile) {
		if dvd := profile.Spec().Get("installer", "anaconda", "packageSource", "hostedTree", "fromMedia").Text(); dvd != "" {
			facts = append(facts, acquisition.Fact{Kind: "installation media", Artifact: dvd, Class: acquisition.ClassMediaStore, Route: acquisition.RouteDirect,
				Verification: acquisition.VerifyTLS, Origin: "the file or URL media add named", Machines: []string{controllerMachine}, Consumer: profile.Identity()})
		}
	}
	return facts
}

func pinnedOr(digest string, otherwise acquisition.Verification) acquisition.Verification {
	if digest != "" {
		return acquisition.VerifyDigest
	}
	return otherwise
}
