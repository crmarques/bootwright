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

type endpoint struct {
	Address  string `json:"address"`
	Name     string `json:"name"`
	Listener string `json:"listener,omitempty"`
}

type Managed struct {
	runner       runner.LocalRunner
	remote       string
	kind         *kind
	expected     string
	tls          api.ServiceTLS
	login        string
	writer       string
	filling      bool
	imageLogin   string
	imageTrust   string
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

func NewManaged(local runner.LocalRunner, credentials Credentials, contextName, owner, operation string, o api.Object, objects []api.Object) (*Managed, error) {
	k := kinds[o.Kind]
	if k == nil {
		return nil, errors.New("unknown service")
	}
	binding, declared, ok := k.binding(o.Spec)
	if !ok {
		return nil, errors.New("unknown service")
	}
	if binding == nil {
		return nil, fmt.Errorf("external %s has no driver", k.external)
	}
	svc := *binding
	d := &Managed{runner: local, kind: k, creator: operation, credentials: credentials}
	name := o.Metadata.Name
	request := map[string]any{
		"identity": map[string]string{"context": contextName, "ownershipId": owner, "block": o.Identity(), "service": name},
		"kind":     string(o.Kind), "version": k.version,
	}
	d.request = request
	p := api.ServicePort(o.Kind, declared)
	if k.listener {
		d.listenerPort = p
		request["listeners"] = []map[string]any{{"name": "https", "protocol": "https", "port": p}}
	} else {
		request["implementation"], request["port"] = k.implementation, p
	}
	if err := k.configure(d, o.Spec, objects); err != nil {
		return nil, err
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
	image := k.image
	if svc.Image != "" && svc.Image != image {
		d.source = svc.Image
	}
	image = cmp.Or(svc.Image, image)
	if svc.ImageCredentialsRef != "" || svc.ImageTrustBundleRef != "" {
		d.imageLogin, d.imageTrust = svc.ImageCredentialsRef, svc.ImageTrustBundleRef
		request["imageSource"] = map[string]string{"host": registryHost(image)}
	}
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
	if k.listener {
		for i := range endpoints {
			endpoints[i].Listener = "https"
		}
	}
	unit := "bootwright-" + contextName + "-" + k.unit + "-" + name
	request["unit"] = unit
	var ports []string
	for _, transport := range k.transports {
		ports = append(ports, strconv.Itoa(p)+"/"+transport)
	}
	request["firewall"] = map[string]any{"service": unit, "ports": ports}
	if k.labelLevel {
		request["labelLevel"] = labelLevel(unit)
	}
	if d.tls.SecretRef != "" {
		d.tls.MinVersion = cmp.Or(d.tls.MinVersion, "TLSv1.2")
		request["tls"] = map[string]string{"secret": d.tls.SecretRef, "minVersion": d.tls.MinVersion}
	}
	request["contentRoot"] = ContentRoot(contextName, o.Kind, name)
	request["placement"] = map[string]string{"machine": svc.MachineRef}
	if k.clients {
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
		entries := make([]string, len(proxy.NoProxy))
		for i, entry := range proxy.NoProxy {
			entries[i] = api.NoProxyEntry(entry)
		}
		route["noProxy"] = unique(entries)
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
			address := "http://" + net.JoinHostPort(host, strconv.Itoa(api.ServicePort(api.Proxy, m.Port)))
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
		k := kinds[o.Kind]
		if k == nil || !k.destination {
			continue
		}
		binding, declared, ok := k.binding(o.Spec)
		if !ok || binding == nil {
			continue
		}
		svc, p := *binding, api.ServicePort(o.Kind, declared)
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

func (d *Managed) RemoteMachine() string      { return d.remote }
func (d *Managed) Place(r runner.LocalRunner) { d.runner = r }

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
	Settings *settings
}

type settings struct {
	UpstreamSources, AllowedDestinations, Forwarders []string
	ForwardZones                                     []api.DNSForwardZone
	MinVersion                                       string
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
	Firewall *struct {
		Active, Opened bool
		Zones          []string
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
	if d.filling {
		values["fill"] = "1"
	}
	retiring := s.Action == "destroy" && r.Outcome == "retiring"
	if verb == "observe" {
		if retiring {
			values["retiring"] = "1"
		} else {
			values["projection"] = "1"
		}
	}
	prefix := d.kind.prefix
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
	if verb == "apply" && !retiring {
		lent, err := d.imageMaterial()
		if err != nil {
			return evidence{}, err
		}
		if len(lent) > 0 && parts == nil {
			parts = map[string][]byte{}
		}
		maps.Copy(parts, lent)
	}
	material, cleanup, err := runner.Lend(parts)
	if err != nil {
		return evidence{}, err
	}
	defer cleanup()
	if d.runner == nil {
		return evidence{}, diagnostics.ErrAccessNotReady
	}
	book, err := runner.BookFor("infrastructureservices/" + d.kind.play + "_" + verb + ".yml")
	if err != nil {
		return evidence{}, err
	}
	raw, err := d.runner.Local(ctx, book, map[string]any{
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
	if e.Firewall == nil || e.Firewall.Active && !e.Firewall.Opened {
		return engine.Observation{State: "partial"}, nil
	}
	for _, endpoint := range d.endpoints {
		ready := false
		for _, l := range e.Listeners {
			if d.kind.listener && l.Address == endpoint.Address && l.Name == "https" && l.Protocol == "https" && l.Port == d.listenerPort && l.Fingerprint != "" && l.Fingerprint == e.ExpectedCertificate && httpStatus.MatchString(l.Status) {
				ready = true
			}
		}
		for _, a := range e.Answers {
			if a.Address == endpoint.Address && a.Port == d.request["port"] && d.kind.answered(d, a.Answer) && (d.login == "" || a.Fingerprint != "" && a.Fingerprint == e.ExpectedCertificate) {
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
	known, err := d.kind.compare(d, e.Projection.Settings, actual)
	if err != nil {
		return engine.Observation{}, err
	}
	if !known {
		return engine.Observation{State: "unknown"}, nil
	}
	digest, err := fingerprint(actual)
	if err != nil {
		return engine.Observation{}, err
	}
	o := engine.Observation{State: "present", Verified: digest == s.Request, LiveDrift: digest != s.Request && digest == r.Request, Identity: fmt.Sprint(d.request["unit"]) + "@" + r.Creator}
	firewall := d.request["firewall"].(map[string]any)
	if e.Firewall.Active {
		o.Receipts = []engine.Receipt{{Kind: "FirewallService", Name: firewall["service"].(string), UID: strings.Join(e.Firewall.Zones, ","), Basis: strings.Join(firewall["ports"].([]string), ",")}}
	} else {
		o.Note = "services.firewall-inactive: firewalld does not run on " + d.request["placement"].(map[string]string)["machine"] + ", so no port was opened"
	}
	return o, nil
}

func (d *Managed) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	_, err := d.invoke(ctx, s, r, "apply")
	return err
}

var httpStatus = regexp.MustCompile(`^HTTP/1\.[01] [1-5][0-9]{2}( |$)`)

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
