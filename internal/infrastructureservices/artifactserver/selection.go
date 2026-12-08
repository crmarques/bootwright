package artifactserver

import (
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Refusals reports unsupported artifact servers using the shared placement and
// reservation rules. The engine handles kinds no capability claims.
func Refusals(catalog api.Catalog) []lifecycle.Refusal {
	var found []lifecycle.Refusal
	for _, server := range catalog.OfKind(api.ArtifactServer) {
		if server.Spec().Get("management").Text() != "managed" {
			continue
		}
		found = append(found, managedservice.PlacementRefusals(catalog, server)...)
		found = append(found, managedservice.ReservationRefusals(catalog, server)...)
	}
	return lifecycle.SortRefusals(found)
}

// Requests derives one request per managed artifact server in canonical object
// order. A caller projecting listeners may supply the context name alone.
// Planning requires the ownership ID before freezing any request.
func Requests(catalog api.Catalog, controllerMachine string, identity lifecycle.ContextIdentity) ([]Request, error) {
	if !api.ValidLexical(api.LexicalName, identity.Name) {
		return nil, artifactContextInvalid.Fail("the lifecycle context identity is invalid", "")
	}
	servers := catalog.OfKind(api.ArtifactServer)
	slices.SortFunc(servers, func(x, y api.Object) int { return strings.Compare(x.Name(), y.Name()) })
	var requests []Request
	for _, server := range servers {
		if server.Spec().Get("management").Text() != "managed" {
			continue
		}
		request, err := requestFor(catalog, server, controllerMachine, identity)
		if err != nil {
			return nil, err
		}
		requests = append(requests, request)
	}
	return requests, nil
}

func requestFor(catalog api.Catalog, server api.Object, controllerMachine string, identity lifecycle.ContextIdentity) (Request, error) {
	contextName := identity.Name
	name := server.Name()
	if !managedservice.SafeSegment(name) {
		return Request{}, artifactNameUnsafe.Fail("the artifact server name is not a safe host identifier", "rename "+server.Identity())
	}
	spec := server.Spec()
	machine, found := catalog.Find(api.Machine, spec.Get("machineRef").Text())
	if !found {
		return Request{}, refusal("api.reference", "the artifact server's placement Machine is not in the selected graph", "declare "+spec.Get("machineRef").Text()+" or change the reference")
	}
	placement, err := machineref.ServicePlacementFor(machine, controllerMachine)
	if err != nil {
		return Request{}, err
	}
	image, err := managedservice.ImageFor(spec, server.Identity(), defaultImage)
	if err != nil {
		return Request{}, err
	}
	var source *managedservice.ImageSource
	if !spec.Get("image", "local").Present() {
		image, source = managedservice.MirroredImage(catalog, image, managedservice.ServiceConsumer(server))
	}
	egress, err := managedservice.EgressFor(catalog, machine)
	if err != nil {
		return Request{}, err
	}
	listeners, err := listenersFor(spec, server.Identity())
	if err != nil {
		return Request{}, err
	}
	endpoints, err := endpointsFor(spec, machine, listeners, server.Identity())
	if err != nil {
		return Request{}, err
	}
	request := Request{
		BindAddress: spec.Get("bindAddress").Text(),
		ContentRoot: ContentRoot(contextName, name),
		Egress:      egress,
		Endpoints:   endpoints,
		Identity:    Identity{Block: BlockID(name), Context: contextName, OwnershipID: identity.OwnershipID, Service: name},
		Image:       image,
		ImageSource: source,
		Listeners:   listeners,
		Placement:   placement,
		Unit:        managedservice.UnitName(contextName, unitSlug, name),
		Version:     RequestVersion,
	}
	if mirror, ok := infrastructureservices.ArtifactMirrorOf(catalog); ok && mirror.Managed && mirror.Server.Name() == name {
		environment := catalog.OfKind(api.Environment)[0].Name()
		if !managedservice.SafeSegment(environment) {
			return Request{}, artifactNameUnsafe.Fail("the mirror Environment is not a safe path segment", "rename Environment/"+environment)
		}
		request.MirrorEnvironment = environment
	}
	if request.BindAddress == "" {
		return Request{}, refusal("api.required", "the managed artifact server has no effective bind address", "set spec.bindAddress on "+server.Identity())
	}
	if _, err := netip.ParseAddr(request.BindAddress); err != nil {
		return Request{}, refusal("api.value", "the managed artifact server bind address is not an IP literal", "set spec.bindAddress on "+server.Identity())
	}
	if request.usesTLS() {
		reference := spec.Get("tls", "secretRef").Text()
		if reference == "" {
			return Request{}, refusal("api.required", "an HTTPS artifact listener requires a serving certificate", "set spec.tls.secretRef on "+server.Identity())
		}
		minimum := spec.Get("tls", "minVersion").Text()
		if minimum == "" {
			minimum = "TLSv1.2"
		}
		request.TLS = &TLS{MinVersion: minimum, Secret: reference}
	}
	return request, nil
}

func BlockID(service string) string { return reconciliation.BlockIdentity("artifact-server-", service) }

func listenersFor(spec api.Value, identity string) ([]Listener, error) {
	items := spec.Get("listeners").Items()
	if len(items) == 0 {
		return nil, refusal("api.required", "a managed artifact server requires at least one listener", "declare spec.listeners on "+identity)
	}
	listeners := make([]Listener, 0, len(items))
	for _, item := range items {
		port, ok := item.Get("port").Int64()
		if !ok || port < 1 || port > 65535 {
			return nil, refusal("api.value", "an artifact listener port is out of range", "correct spec.listeners on "+identity)
		}
		protocol := item.Get("protocol").Text()
		if protocol != "http" && protocol != "https" {
			return nil, refusal("api.value", "an artifact listener protocol is not recognized", "correct spec.listeners on "+identity)
		}
		listeners = append(listeners, Listener{Name: item.Get("name").Text(), Port: int(port), Protocol: protocol})
	}
	slices.SortFunc(listeners, func(x, y Listener) int { return strings.Compare(x.Name, y.Name) })
	return listeners, nil
}

func endpointsFor(spec api.Value, machine api.Object, listeners []Listener, identity string) ([]Endpoint, error) {
	items := spec.Get("endpoints").Items()
	endpoints := make([]Endpoint, 0, len(items))
	for _, item := range items {
		listener := item.Get("listenerRef").Text()
		if !slices.ContainsFunc(listeners, func(candidate Listener) bool { return candidate.Name == listener }) {
			return nil, refusal("api.reference", "an artifact endpoint names an unknown listener", "correct spec.endpoints on "+identity)
		}
		address, err := infrastructureservices.ResolveAddress(machine, item.Get("addressRef").Text())
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, Endpoint{Address: address, Listener: listener, Name: item.Get("name").Text()})
	}
	slices.SortFunc(endpoints, func(x, y Endpoint) int { return strings.Compare(x.Name, y.Name) })
	return endpoints, nil
}

func refusal(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
