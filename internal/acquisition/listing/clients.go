package listing

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/tooltable"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

func (t Tools) controllerAcquisitions(catalog api.Catalog, declared acquisition.Declared) ([]acquisition.Fact, string, error) {
	selection, err := controller.Select(catalog)
	if err != nil {
		return nil, "", err
	}
	tools, err := controller.SelectTools(catalog)
	if err != nil {
		return nil, "", err
	}
	machine, consumer := selection.MachineName(), ""
	if environments := catalog.OfKind(api.Environment); len(environments) == 1 {
		consumer = environments[0].Identity()
	}
	var facts []acquisition.Fact
	for _, requirement := range clients.NewRequest(selection, tools).Packages {
		facts = append(facts, acquisition.Fact{Kind: "host package", Artifact: requirement, Class: acquisition.ClassHostRepositories, Route: acquisition.RouteHostRepositories,
			Verification: acquisition.VerifyPackageSigner, Origin: "the controller's dnf repositories", Machines: []string{machine}, Consumer: consumer})
	}
	for _, tool := range tools {
		source, err := t.SourceURL(tool)
		if err != nil {
			return nil, "", err
		}
		version := strings.TrimPrefix(tool.Version, "v")
		facts = append(facts, acquisition.Fact{Kind: "client", Artifact: tool.Kind, Version: version, Origin: source, Class: acquisition.ClassifyLocation(source, declared),
			Route: ToolRoute(tool), Verification: toolVerification(tool), SHA256: tool.SHA256, Bytes: tool.Bytes, Machines: []string{machine}, Consumer: consumer})
		contacts, err := t.Contacts(tool)
		if err != nil {
			return nil, "", err
		}
		for _, contact := range contacts {
			if contact.Purpose == "download" {
				continue
			}
			class, _ := acquisition.Classify(contact.Host, declared)
			facts = append(facts, acquisition.Fact{Kind: "client " + contact.Purpose, Artifact: tool.Kind, Version: version, Origin: contact.Host, Class: class,
				Route: acquisition.RouteDirect, Verification: acquisition.VerifyTLS, Machines: []string{machine}, Consumer: consumer})
		}
	}
	return facts, machine, nil
}

func ToolRoute(tool evidence.ToolRequest) acquisition.Route {
	if tool.Mirror != "" {
		return acquisition.RouteArtifactMirror
	}
	return acquisition.RouteDirect
}

func toolVerification(tool evidence.ToolRequest) acquisition.Verification {
	if tool.SHA256 != "" {
		return acquisition.VerifyDigest
	}
	if descriptor, known := tooltable.DescriptorOf(tool.Kind); known && descriptor.Checksum != "" {
		return acquisition.VerifyPublisherChecksum
	}
	return acquisition.VerifyTLS
}

func (t Tools) mirrorFillAcquisitions(catalog api.Catalog, declared acquisition.Declared) ([]acquisition.Fact, error) {
	mirror, configured := infrastructureservices.ArtifactMirrorOf(catalog)
	if !configured || !mirror.Managed {
		return nil, nil
	}
	tools, err := controller.SelectTools(catalog)
	if err != nil {
		return nil, err
	}
	mirrored, err := t.MirroredClients(tools)
	if err != nil {
		return nil, err
	}
	applyCatalogSources(catalog, mirrored)
	host := []string{mirror.Server.Spec().Get("machineRef").Text()}
	var facts []acquisition.Fact
	for _, client := range mirrored {
		artifact, version, _ := strings.Cut(client.Tool, " ")
		origin, class := client.Source, acquisition.ClassifyLocation(client.Source, declared)
		if client.CatalogArtifact != "" {
			origin, class = client.CatalogArtifact, acquisition.ClassArtifactCatalog
		}
		facts = append(facts, acquisition.Fact{Kind: "mirror file", Artifact: artifact, Version: version, Origin: origin, Class: class, Route: acquisition.RouteDirect,
			Verification: acquisition.VerifyDigest, SHA256: client.SHA256, Bytes: client.Bytes, Machines: host, Consumer: mirror.Server.Identity()})
	}
	return facts, nil
}
