// Package services compiles managed service requests and verifies the
// evidence returned by the embedded Ansible collection.
package services

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type LocalRunner interface {
	Local(context.Context, string, any) ([]byte, error)
}

type endpoint struct {
	Address  string `json:"address"`
	Name     string `json:"name"`
	Listener string `json:"listener,omitempty"`
}

type Managed struct {
	runner       LocalRunner
	remote       string
	play         string
	expected     string
	tls          api.ServiceTLS
	login        string
	credentials  Credentials
	listenerPort int
	creator      string
	source       string
	request      map[string]any
	endpoints    []endpoint
}

// The pinned build image runs chronyd with -x so it never sets the host clock.
const chrony = "docker.io/dockurr/chrony@sha256:f584829f268b26b26b351000b60aa7c3507933873b6a6d77ffe9dcabcfdc7025"

var pinnedImage = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*|\[[0-9a-f:]+\])(?::[0-9]+)?/[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}$`)

const (
	distribution = "docker.io/library/registry@sha256:38907510915c3f1604c7e83d6ab602ab3020d092f73bdaed8696773693ff768c"
	nginx        = "registry.access.redhat.com/ubi9/nginx-124@sha256:bff0f204cfef8af0b21a2e683a9d1231da98a429d856ee29ebd0e2691d919b56"
	squid        = "docker.io/ubuntu/squid@sha256:6a097f68bae708cedbabd6188d68c7e2e7a38cedd05a176e1cc0ba29e3bbe029"
	dnsmasq      = "docker.io/4km3/dnsmasq@sha256:52e25fb2601156ab66f6a0872c180b285df7cafaa41267d8d65689f066490641"
)

func NewManaged(runner LocalRunner, credentials Credentials, contextName, owner, operation string, o api.Object, objects []api.Object) (*Managed, error) {
	d := &Managed{runner: runner, creator: operation, credentials: credentials}
	name := o.Metadata.Name
	request := map[string]any{
		"identity": map[string]string{"context": contextName, "ownershipId": owner, "block": o.Identity(), "service": name},
		"kind":     string(o.Kind), "version": "managed-service-v1",
	}
	d.request = request
	var svc api.ManagedService
	var slug, image string
	switch spec := o.Spec.(type) {
	case *api.RegistrySpec:
		if spec.Managed == nil {
			return nil, errors.New("external registry has no driver")
		}
		svc, slug, image, d.play = spec.Managed.ManagedService, "registry", distribution, "registry"
		request["implementation"], request["port"] = "registry-distribution-v1", port(spec.Managed.Port, 5000)
		d.tls, d.login = spec.Managed.TLS, spec.Managed.PullCredentialsRef
		request["credentialsRef"] = d.login
	case *api.ArtifactServerSpec:
		svc = api.ManagedService{MachineRef: spec.MachineRef, Image: spec.Image, BindAddress: spec.BindAddress, Endpoints: spec.Endpoints}
		slug, image, d.play = "artifact-server", nginx, "artifact_server"
		d.tls, d.listenerPort = spec.TLS, port(spec.Port, 8443)
		request["version"] = "artifact-server-nginx-v1"
		request["listeners"] = []map[string]any{{"name": "https", "protocol": "https", "port": d.listenerPort}}
	case *api.NTPServerSpec:
		if spec.Managed == nil {
			return nil, errors.New("external NTP has no driver")
		}
		svc, slug, image, d.play = spec.Managed.ManagedService, "ntp", chrony, "ntp_server"
		request["implementation"], request["port"] = "ntp-server-chrony-v1", 123
		if sources := spec.Managed.UpstreamSources; len(sources) > 0 {
			request["sources"] = unique(sources)
		}
	case *api.ProxySpec:
		if spec.Managed == nil {
			return nil, errors.New("external proxy has no driver")
		}
		svc, slug, image, d.play = spec.Managed.ManagedService, "proxy", squid, "proxy"
		request["implementation"], request["port"] = "proxy-squid-v1", port(spec.Managed.Port, 3128)
		if spec.Managed.AllowedDestinations != nil {
			destinations, err := allowedDestinations(spec.Managed.AllowedDestinations, objects)
			if err != nil {
				return nil, err
			}
			request["destinations"] = destinations
		}
	case *api.DNSServerSpec:
		if spec.Managed == nil {
			return nil, errors.New("external DNS has no driver")
		}
		svc, slug, image, d.play = spec.Managed.ManagedService, "dns", dnsmasq, "dns_server"
		request["implementation"], request["port"] = "dns-server-dnsmasq-v1", 53
		if err := d.configureDNS(spec.Managed, objects); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unknown service")
	}
	host, clients := clientSet(svc.MachineRef, objects)
	if host == nil || host.OS.Install == nil && (host.Access == nil || host.Access.Local == nil) {
		return nil, errors.New("services.host-not-supported")
	}
	if host.OS.Install != nil {
		d.remote = svc.MachineRef
		d.runner = nil
	}
	endpoints, bind, err := addresses(svc, objects)
	if err != nil {
		return nil, err
	}
	d.endpoints = endpoints
	if svc.Image != "" && svc.Image != image {
		d.source = svc.Image
	}
	image = cmp.Or(svc.Image, image)
	profile := host.EgressProfileRef
	if host.OS.Install != nil {
		found := false
		for _, item := range objects {
			if p, ok := item.Spec.(*api.MachineInstallProfileSpec); ok && item.Metadata.Name == host.OS.Install.ProfileRef {
				profile = p.EgressProfileRef
				found = true
			}
		}
		if !found {
			return nil, errors.New("unknown installation profile")
		}
	}
	route, err := egress(profile, objects)
	if err != nil {
		return nil, err
	}
	request["egress"] = route
	unitSlug := slug
	if d.play == "artifact_server" {
		unitSlug = "artifacts"
		for i := range endpoints {
			endpoints[i].Listener = "https"
		}
	}
	unit := "bootwright-" + contextName + "-" + unitSlug + "-" + name
	request["unit"] = unit
	if d.play == "registry" {
		request["labelLevel"] = labelLevel(unit)
	}
	if d.tls.SecretRef != "" {
		d.tls.MinVersion = cmp.Or(d.tls.MinVersion, "TLSv1.2")
		request["tls"] = map[string]string{"secret": d.tls.SecretRef, "minVersion": d.tls.MinVersion}
	}
	request["contentRoot"] = "/var/lib/bootwright-hosted/" + contextName + "/services/" + slug + "/" + name
	request["placement"] = map[string]string{"machine": svc.MachineRef}
	if slug == "proxy" || slug == "ntp" {
		request["clients"] = clients
	}
	request["image"], request["bindAddress"], request["endpoints"] = image, bind, endpoints
	return d, nil
}

func unique(items []string) []string {
	result := slices.Clone(items)
	slices.Sort(result)
	return slices.Compact(result)
}

func port(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

func egress(profile string, objects []api.Object) (map[string]any, error) {
	route := map[string]any{"noProxy": []string{}}
	if profile == "" {
		return route, nil
	}
	var proxy *api.EgressProfileSpec
	for _, o := range objects {
		if o.Kind == api.EgressProfile && o.Metadata.Name == profile {
			proxy = o.Spec.(*api.EgressProfileSpec)
			break
		}
	}
	if proxy == nil {
		return nil, errors.New("unknown egress profile")
	}
	if len(proxy.NoProxy) > 0 {
		route["noProxy"] = unique(proxy.NoProxy)
	}
	if proxy.ProxyRef == "" {
		return route, nil
	}
	for _, o := range objects {
		s, ok := o.Spec.(*api.ProxySpec)
		if !ok || o.Metadata.Name != proxy.ProxyRef {
			continue
		}
		if m := s.Managed; m != nil {
			host, err := api.ServiceAddress(objects, m.ManagedService, proxy.EndpointRef)
			if err != nil {
				return nil, err
			}
			address := "http://" + net.JoinHostPort(host, strconv.Itoa(port(m.Port, 3128)))
			route["httpProxy"], route["httpsProxy"] = address, address
			return route, nil
		}
		if x := s.External; x != nil && x.CredentialsRef == "" && x.TLS == nil {
			if x.HTTPProxy != "" {
				route["httpProxy"] = x.HTTPProxy
			}
			if x.HTTPSProxy != "" {
				route["httpsProxy"] = x.HTTPSProxy
			}
			return route, nil
		}
	}
	return nil, errors.New("unresolved image acquisition route")
}

func destinations(entries []string) ([]api.ProxyDestination, error) {
	result := []api.ProxyDestination{}
	for _, entry := range unique(entries) {
		dest, err := api.ParseProxyDestination(entry)
		if err != nil {
			return nil, err
		}
		result = append(result, dest)
	}
	if len(result) == 0 || len(result) > 256 {
		return nil, errors.New("cannot attest destination list")
	}
	return result, nil
}

func allowedDestinations(entries []string, objects []api.Object) ([]api.ProxyDestination, error) {
	entries = slices.Clone(entries)
	for _, o := range objects {
		var svc api.ManagedService
		var p int
		switch s := o.Spec.(type) {
		case *api.RegistrySpec:
			if s.Managed == nil {
				continue
			}
			svc, p = s.Managed.ManagedService, port(s.Managed.Port, 5000)
		case *api.ArtifactServerSpec:
			svc, p = api.ManagedService{MachineRef: s.MachineRef, Endpoints: s.Endpoints, BindAddress: s.BindAddress}, port(s.Port, 8443)
		default:
			continue
		}
		m, _ := clientSet(svc.MachineRef, objects)
		if m == nil {
			return nil, errors.New("missing destination machine")
		}
		endpoints, _, err := addresses(svc, objects)
		if err != nil {
			return nil, err
		}
		for _, e := range endpoints {
			entries = append(entries, net.JoinHostPort(e.Address, strconv.Itoa(p)))
		}
	}
	return destinations(entries)
}

func clientSet(name string, objects []api.Object) (*api.MachineSpec, []string) {
	clients := []string{"127.0.0.1/32", "::1/128"}
	var host *api.MachineSpec
	var subnets []netip.Prefix
	for _, o := range objects {
		if n, ok := o.Spec.(*api.NetworkSpec); ok {
			for _, subnet := range []*api.Subnet{n.IPv4, n.IPv6} {
				if subnet != nil {
					if p, err := netip.ParsePrefix(subnet.CIDR); err == nil {
						subnets = append(subnets, p.Masked())
					}
				}
			}
		}
	}
	for _, o := range objects {
		m, ok := o.Spec.(*api.MachineSpec)
		if !ok {
			continue
		}
		if o.Metadata.Name == name {
			host = m
		}
		if m.Network == nil {
			continue
		}
		add := func(raw string) {
			ip, err := netip.ParseAddr(raw)
			if err != nil {
				return
			}
			clients = append(clients, netip.PrefixFrom(ip, ip.BitLen()).String())
			for _, p := range subnets {
				if p.Contains(ip) {
					clients = append(clients, p.String())
				}
			}
		}
		for _, a := range m.Network.Addresses {
			add(a.Address)
		}
		for _, a := range m.Network.Contacts {
			add(a.Address)
		}
	}
	slices.Sort(clients)
	return host, slices.Compact(clients)
}

func addresses(s api.ManagedService, objects []api.Object) ([]endpoint, string, error) {
	resolved, bind, err := api.ServiceListener(objects, s)
	if err != nil {
		return nil, "", err
	}
	var endpoints []endpoint
	for i, address := range resolved {
		endpoints = append(endpoints, endpoint{Address: address, Name: s.Endpoints[i].Name})
	}
	if len(endpoints) == 0 {
		endpoints = append(endpoints, endpoint{Address: bind, Name: "bind"})
	}
	return endpoints, bind, nil
}

func (d *Managed) RemoteMachine() string { return d.remote }
func (d *Managed) Place(r LocalRunner)   { d.runner = r }

func (d *Managed) Digest() (string, error) { return fingerprint(d.request) }

func fingerprint(request map[string]any) (string, error) {
	data, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

type projection struct {
	Image    string
	Settings *struct {
		UpstreamSources, AllowedDestinations, Forwarders []string
		ForwardZones                                     []api.DNSForwardZone
		MinVersion                                       string
	}
}

type evidence struct {
	Projection          projection `json:"-"`
	ExpectedCertificate string     `json:"-"`
	Listeners           []struct {
		Address, Name, Protocol, Status, Fingerprint string
		Port                                         int
	}
	Request                                                          string
	Absent, Postcondition, ClaimHeld, ContentRoot, StartedAfterFiles bool
	Unit, Container                                                  string
	Answers                                                          []struct {
		Address, Answer, Fingerprint string
		Port                         int
	}
}

func (d *Managed) invoke(ctx context.Context, s plan.Step, r engine.Record, verb string) (evidence, error) {
	if !pinnedImage.MatchString(d.request["image"].(string)) {
		return evidence{}, diagnostics.ErrContentUnavailable
	}
	creator := r.Creator
	if creator == "" {
		creator = d.creator
	}
	values := map[string]string{"creator": creator}
	retiring := s.Action == "destroy" && r.Outcome == "retiring"
	if verb == "observe" {
		if retiring {
			values["retiring"] = "1"
		} else {
			values["projection"] = "1"
		}
	}
	prefix := "bootwright_managed_service_"
	if d.play == "artifact_server" {
		prefix = "bootwright_artifact_server_"
	}
	var parts map[string][]byte
	if d.tls.SecretRef != "" && !retiring {
		var err error
		parts, values["fingerprint"], err = d.servingMaterial(verb == "apply")
		// On first preview a generated credential may still be a pending
		// prerequisite. Only a positive absence is usable without it.
		if err != nil && !(verb == "observe" && r.Creator == "" && errors.Is(err, PendingCredential)) {
			return evidence{}, err
		}
	}
	material, cleanup, err := runner.Lend(parts)
	if err != nil {
		return evidence{}, err
	}
	defer cleanup()
	if d.runner == nil {
		return evidence{}, diagnostics.ErrAccessNotReady
	}
	raw, err := d.runner.Local(ctx, "infrastructureservices/"+d.play+"_"+verb+".yml", map[string]any{
		prefix + "request":  d.request,
		prefix + "digest":   s.Request,
		prefix + "material": material,
		prefix + "values":   values,
	})
	if err != nil {
		return evidence{}, err
	}
	var result struct {
		Evidence   evidence
		Projection projection
	}
	if json.Unmarshal(raw, &result) != nil || result.Evidence.Request != s.Request {
		return evidence{}, errors.New("invalid service evidence")
	}
	result.Evidence.Projection = result.Projection
	result.Evidence.ExpectedCertificate = values["fingerprint"]
	return result.Evidence, nil
}

func (d *Managed) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	e, err := d.invoke(ctx, s, r, "observe")
	if err != nil {
		if _, known := diagnostics.RefusalCode(err); !known && !errors.Is(err, PendingCredential) {
			return engine.Observation{Note: "Could not verify managed service ownership and readiness on the target host."}, err
		}
		return engine.Observation{}, err
	}
	if e.Absent && e.Postcondition && !e.ClaimHeld && !e.ContentRoot && e.Unit == "" && e.Container == "" && len(e.Listeners)+len(e.Answers) == 0 {
		return engine.Observation{State: "absent", Stopped: r.Outcome != "unknown" || s.Action == "destroy"}, nil
	}
	if r.Creator == "" || !e.ClaimHeld {
		return engine.Observation{State: "foreign"}, nil
	}
	// A stopped unit cannot pass a readiness probe. Only the original
	// retiring request may resume on a freshly proved, still-held claim.
	if s.Action == "destroy" && r.Outcome == "retiring" && !e.Absent && r.Request == s.Request {
		identity := fmt.Sprint(d.request["unit"]) + "@" + r.Creator
		if r.Identity != identity {
			return engine.Observation{State: "foreign"}, nil
		}
		return engine.Observation{State: "present", Verified: true, Identity: identity}, nil
	}
	if e.Absent || !e.Postcondition || !e.StartedAfterFiles || !e.ContentRoot || e.Unit != "active" || e.Container != d.request["image"] && (r.ServiceImage == "" || e.Container != r.ServiceImage) {
		return engine.Observation{State: "partial"}, nil
	}
	for _, endpoint := range d.endpoints {
		ready := false
		for _, l := range e.Listeners {
			if d.play == "artifact_server" && l.Address == endpoint.Address && l.Name == "https" && l.Protocol == "https" && l.Port == d.listenerPort && l.Fingerprint != "" && l.Fingerprint == e.ExpectedCertificate && httpStatus.MatchString(l.Status) {
				ready = true
			}
		}
		for _, a := range e.Answers {
			if a.Address == endpoint.Address && a.Port == d.request["port"] && d.answered(a.Answer) && (d.login == "" || a.Fingerprint != "" && a.Fingerprint == e.ExpectedCertificate) {
				ready = true
			}
		}
		if !ready {
			return engine.Observation{State: "partial"}, nil
		}
	}
	if e.Projection.Image != e.Container || e.Projection.Settings == nil {
		return engine.Observation{State: "unknown"}, nil
	}
	actual := maps.Clone(d.request)
	actual["image"] = e.Container
	settings := e.Projection.Settings
	switch d.play {
	case "registry", "artifact_server":
		if settings.MinVersion != d.tls.MinVersion {
			return engine.Observation{State: "unknown"}, nil
		}
	case "ntp_server":
		if settings.UpstreamSources == nil {
			return engine.Observation{State: "unknown"}, nil
		}
		delete(actual, "sources")
		if len(settings.UpstreamSources) > 0 {
			actual["sources"] = settings.UpstreamSources
		}
	case "dns_server":
		if settings.Forwarders == nil || settings.ForwardZones == nil {
			return engine.Observation{State: "unknown"}, nil
		}
		delete(actual, "forwarders")
		delete(actual, "forwardZones")
		if len(settings.Forwarders) > 0 {
			actual["forwarders"] = settings.Forwarders
		}
		if len(settings.ForwardZones) > 0 {
			actual["forwardZones"] = settings.ForwardZones
		}
	case "proxy":
		if settings.AllowedDestinations == nil {
			return engine.Observation{State: "unknown"}, nil
		}
		delete(actual, "destinations")
		if len(settings.AllowedDestinations) > 0 {
			list, err := destinations(settings.AllowedDestinations)
			if err != nil {
				return engine.Observation{}, err
			}
			actual["destinations"] = list
		}
	}
	digest, err := fingerprint(actual)
	if err != nil {
		return engine.Observation{}, err
	}
	return engine.Observation{State: "present", Verified: digest == s.Request, LiveDrift: digest != s.Request && digest == r.Request, Identity: fmt.Sprint(d.request["unit"]) + "@" + r.Creator}, nil
}

func (d *Managed) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	_, err := d.invoke(ctx, s, r, "apply")
	return err
}

var httpStatus = regexp.MustCompile(`^HTTP/1\.[01] [1-5][0-9]{2}( |$)`)

func (d *Managed) answered(answer string) bool {
	switch d.play {
	case "ntp_server":
		value, ok := strings.CutPrefix(answer, "stratum=")
		n, err := strconv.ParseUint(value, 10, 8)
		return ok && err == nil && strconv.Itoa(int(n)) == value
	case "registry":
		return httpStatus.MatchString(answer) && strings.HasPrefix(answer[9:], "200")
	case "proxy":
		return httpStatus.MatchString(answer)
	case "dns_server":
		return d.expected != "" && answer == d.expected
	}
	return false
}

func (d *Managed) ExclusiveResource() string {
	return "service-host/" + d.request["placement"].(map[string]string)["machine"]
}

// TrustSource identifies an operator-selected image outside the build pins.
func (d *Managed) TrustSource() string { return d.source }

func (d *Managed) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if r.Creator == "" || r.Identity == "" {
		return errors.New("safety.unknown-state")
	}
	_, err := d.invoke(ctx, s, r, "destroy")
	return err
}
