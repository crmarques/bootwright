package managedservice

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

type ImageSource struct {
	CredentialsRef  string `json:"credentialsRef,omitempty"`
	CredentialsType string `json:"credentialsType,omitempty"`
	Host            string `json:"host"`
	TrustBundleRef  string `json:"trustBundleRef,omitempty"`
}

func ImageMirror(catalog api.Catalog) (api.Object, bool) {
	environments := catalog.OfKind(api.Environment)
	if len(environments) != 1 {
		return api.Object{}, false
	}
	reference := environments[0].Spec().Get("mirror", "registry", "registryRef")
	if !reference.Present() {
		return api.Object{}, false
	}
	return catalog.Find(api.Registry, reference.Text())
}

type ImageConsumer struct {
	Identity string
	Machine  string
}

func ServiceConsumer(service api.Object) ImageConsumer {
	return ImageConsumer{Identity: service.Identity(), Machine: service.Spec().Get("machineRef").Text()}
}

func EmulatedBMCConsumer(machine api.Object, host string) ImageConsumer {
	return ImageConsumer{Identity: machine.Identity(), Machine: host}
}

func MirroredImage(catalog api.Catalog, reference string, consumer ImageConsumer) (string, *ImageSource) {
	mirror, found := infrastructureservices.ImageMirrorOf(catalog)
	image := acquisition.ParseImageReference(reference).Qualified()
	if rest, ok := strings.CutPrefix(image.Repository, "registry-1.docker.io/"); ok {
		image.Repository = "docker.io/" + rest
	}
	qualified := image.String()
	if origin, _, _ := strings.Cut(qualified, "/"); !found || acquisition.ClassifyLocation(origin, infrastructureservices.DeclaredOrigins(catalog)) != acquisition.ClassPublic {
		return reference, nil
	}
	if mirror.Location == "" || mirror.Managed && (consumer.Machine == mirror.Registry.Spec().Get("machineRef").Text() || OriginConsumers(catalog, mirror)[consumer.Identity]) {
		return reference, nil
	}
	source := MirrorSource(catalog, mirror)
	source.Host, _, _ = strings.Cut(mirror.Location, "/")
	return mirror.Location + "/" + qualified, &source
}

func MirrorSource(catalog api.Catalog, mirror infrastructureservices.ImageMirror) ImageSource {
	source := ImageSource{Host: mirror.Location, CredentialsRef: mirror.CredentialsRef, TrustBundleRef: mirror.TrustBundleRef}
	if source.CredentialsRef != "" {
		if declaration, found := catalog.Find(api.Secret, source.CredentialsRef); found {
			source.CredentialsType = declaration.Spec().Get("type").Text()
		}
	}
	return source
}

func OriginConsumers(catalog api.Catalog, mirror infrastructureservices.ImageMirror) map[string]bool {
	consumers, visited := map[string]bool{}, map[string]bool{}
	pending := []string{mirror.Registry.Spec().Get("machineRef").Text()}
	for len(pending) != 0 {
		name := pending[0]
		pending = pending[1:]
		machine, found := catalog.Find(api.Machine, name)
		if visited[name] || !found || !machineref.Installed(machine) {
			continue
		}
		visited[name] = true
		consumers[machine.Identity()] = true
		servers, hosts := installationWaits(catalog, machine)
		for _, server := range servers {
			consumers[server.Identity()] = true
		}
		pending = append(pending, hosts...)
	}
	return consumers
}

func installationWaits(catalog api.Catalog, machine api.Object) ([]api.Object, []string) {
	var servers []api.Object
	var hosts []string
	if provider, realized := machineref.Provider(machine, catalog); realized {
		hosts = append(hosts, substrate.HostMachine(provider))
	}
	place := func(kind api.Kind, selections []api.Value) {
		for _, selection := range selections {
			if server, found := catalog.Find(kind, selection.Get("serverRef").Text()); found && server.Spec().Get("management").Text() == "managed" {
				servers = append(servers, server)
				hosts = append(hosts, server.Spec().Get("machineRef").Text())
			}
		}
	}
	profile, _ := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	place(api.ArtifactServer, artifactEndpoints(profile.Spec()))
	ntp := profile.Spec().Get("ntp")
	if override := machine.Spec().Get("os", "install", "ntp"); override.Present() {
		ntp = override
	}
	place(api.NTPServer, ntp.Items())
	if network, err := substrate.NetworkSpec(catalog, machine); err == nil {
		place(api.DNSServer, network.Get("dns").Items())
	}
	return servers, hosts
}

func artifactEndpoints(value api.Value) []api.Value {
	var endpoints []api.Value
	for _, field := range value.Fields() {
		if field.Name == "artifactServerEndpoint" {
			endpoints = append(endpoints, field.Value)
		} else {
			endpoints = append(endpoints, artifactEndpoints(field.Value)...)
		}
	}
	for _, item := range value.Items() {
		endpoints = append(endpoints, artifactEndpoints(item)...)
	}
	return endpoints
}

func MirrorRequirements(catalog api.Catalog, source *ImageSource) []reconciliation.ObjectRef {
	mirror, found := infrastructureservices.ImageMirrorOf(catalog)
	if source == nil || !found || !mirror.Managed {
		return nil
	}
	return []reconciliation.ObjectRef{
		{Kind: string(api.Registry), Object: mirror.Registry.Name(), Family: infrastructureservices.ManagedServiceFamily},
		{Kind: string(api.Registry), Object: mirror.Registry.Name(), Family: infrastructureservices.MirrorFillFamily},
	}
}

func (s *ImageSource) SecretReferences() []string {
	if s == nil {
		return nil
	}
	var references []string
	for _, reference := range []string{s.CredentialsRef, s.TrustBundleRef} {
		if reference != "" {
			references = append(references, reference)
		}
	}
	return references
}

func (r Request) Materials(operation string) []lifecycle.MaterialFile {
	var files []lifecycle.MaterialFile
	if operation == "apply" {
		files = append(files, r.ImageSource.Materials()...)
	}
	if operation == "apply" && r.TLS != nil {
		files = append(files,
			lifecycle.MaterialFile{Name: "tls.crt", Part: secrets.CertificatePart, Secret: r.TLS.Secret, Variable: "certificate"},
			lifecycle.MaterialFile{Name: "tls.key", Part: secrets.PrivateKeyPart, Secret: r.TLS.Secret, Variable: "privateKey"})
	}
	if operation != "destroy" && r.CredentialsRef != "" {
		files = append(files,
			lifecycle.MaterialFile{Name: "client-username", Part: secrets.UsernamePart, Secret: r.CredentialsRef, Variable: "clientUsername"},
			lifecycle.MaterialFile{Name: "client-password", Part: secrets.PasswordPart, Secret: r.CredentialsRef, Variable: "clientPassword"})
	}
	return files
}

func (s *ImageSource) SecretClasses() secrets.Classes {
	if s == nil {
		return secrets.Classes{}
	}
	return secrets.Classes{}.Add(secrets.AccessCredential, s.CredentialsRef).Add(secrets.TrustAnchor, s.TrustBundleRef)
}

func (s *ImageSource) Materials() []lifecycle.MaterialFile {
	if s == nil {
		return nil
	}
	var files []lifecycle.MaterialFile
	switch {
	case s.CredentialsRef == "":
	case s.CredentialsType == "dockerConfigJson":
		files = append(files, lifecycle.MaterialFile{Name: "image-auth", Part: secrets.ValuePart, Secret: s.CredentialsRef, Variable: "imageAuth"})
	default:
		files = append(files,
			lifecycle.MaterialFile{Name: "image-username", Part: secrets.UsernamePart, Secret: s.CredentialsRef, Variable: "imageUsername"},
			lifecycle.MaterialFile{Name: "image-password", Part: secrets.PasswordPart, Secret: s.CredentialsRef, Variable: "imagePassword"})
	}
	if s.TrustBundleRef != "" {
		files = append(files, lifecycle.MaterialFile{Name: "image-trust", Part: secrets.CertificatePart, Secret: s.TrustBundleRef, Variable: "imageTrust"})
	}
	return files
}
