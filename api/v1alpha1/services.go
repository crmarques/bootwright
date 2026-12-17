package v1alpha1

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var defaultPorts = map[Kind]int{DNSServer: 53, NTPServer: 123, Proxy: 3128, Registry: 5000, ArtifactServer: 8443}

// DefaultPort is the listener port of a managed service of kind k whose
// spec names none.
func DefaultPort(k Kind) int { return defaultPorts[k] }

// ServicePort returns the declared port, or the default port of kind k.
func ServicePort(k Kind, declared *int) int {
	if declared != nil {
		return *declared
	}
	return DefaultPort(k)
}

// EgressProfileSpec and ServerReference are explicit selections by consumers.
type EgressProfileSpec struct {
	ProxyRef    string   `json:"proxyRef"`
	EndpointRef string   `json:"endpointRef,omitempty"`
	NoProxy     []string `json:"noProxy,omitzero"`
}

type ServerReference struct {
	ServerRef   string `json:"serverRef"`
	EndpointRef string `json:"endpointRef,omitempty"`
}

type ServiceEndpoint struct {
	Name       string `json:"name"`
	AddressRef string `json:"addressRef"`
}

type ServiceTLS struct {
	SecretRef  string `json:"secretRef"`
	MinVersion string `json:"minVersion,omitempty" enum:"TLSv1.2,TLSv1.3"`
}

// ManagedService is shared by services deployed on a Machine.
type ManagedService struct {
	MachineRef          string            `json:"machineRef" explicit:"*"`
	Image               string            `json:"image,omitempty" explicit:"*"`
	ImageCredentialsRef string            `json:"imageCredentialsRef,omitempty"`
	ImageTrustBundleRef string            `json:"imageTrustBundleRef,omitempty"`
	BindAddress         string            `json:"bindAddress,omitempty"`
	Endpoints           []ServiceEndpoint `json:"endpoints,omitzero"`
}

// ServiceMember is a service kind that Bootwright can deploy on a Machine.
// ManagedBinding returns the deployment binding, or nil for an external
// declaration. A managed variant's binding points into the spec.
type ServiceMember interface {
	ManagedBinding() *ManagedService
}

func (s *ProxySpec) ManagedBinding() *ManagedService {
	if s.Managed == nil {
		return nil
	}
	return &s.Managed.ManagedService
}

func (s *DNSServerSpec) ManagedBinding() *ManagedService {
	if s.Managed == nil {
		return nil
	}
	return &s.Managed.ManagedService
}

func (s *NTPServerSpec) ManagedBinding() *ManagedService {
	if s.Managed == nil {
		return nil
	}
	return &s.Managed.ManagedService
}

func (s *RegistrySpec) ManagedBinding() *ManagedService {
	if s.Managed == nil {
		return nil
	}
	return &s.Managed.ManagedService
}

// ManagedBinding returns a copy: the artifact server has no nested binding.
func (s *ArtifactServerSpec) ManagedBinding() *ManagedService {
	b := s.binding()
	return &b
}

// ClientTLS controls verification of an external service.
type ClientTLS struct {
	Verification   string `json:"verification,omitempty" enum:"verified,unverified" explicit:"unverified"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type ProxySpec struct {
	Managed  *ManagedProxy  `json:"managed,omitempty" arm:"true"`
	External *ExternalProxy `json:"external,omitempty" arm:"true"`
}

type ManagedProxy struct {
	ManagedService
	Port                *int     `json:"port,omitempty"`
	AllowedDestinations []string `json:"allowedDestinations,omitzero"`
}

type ExternalProxy struct {
	HTTPProxy      string     `json:"httpProxy,omitempty" explicit:"*"`
	HTTPSProxy     string     `json:"httpsProxy,omitempty" explicit:"*"`
	CredentialsRef string     `json:"credentialsRef,omitempty"`
	TLS            *ClientTLS `json:"tls,omitempty"`
}

type DNSServerSpec struct {
	Managed  *ManagedDNSServer `json:"managed,omitempty" arm:"true"`
	External *ExternalServer   `json:"external,omitempty" arm:"true"`
}

type ExternalServer struct {
	Address string `json:"address" explicit:"*"`
}

type ManagedDNSServer struct {
	ManagedService
	Forwarders   []string         `json:"forwarders,omitzero"`
	ForwardZones []DNSForwardZone `json:"forwardZones,omitzero"`
}

type DNSForwardZone struct {
	Domain     string   `json:"domain"`
	Forwarders []string `json:"forwarders"`
}

type NTPServerSpec struct {
	Managed  *ManagedNTPServer `json:"managed,omitempty" arm:"true"`
	External *ExternalServer   `json:"external,omitempty" arm:"true"`
}

type ManagedNTPServer struct {
	ManagedService
	UpstreamSources []string `json:"upstreamSources,omitzero"`
}

// ArtifactServerSpec is always managed and must have a serving certificate.
type ArtifactServerSpec struct {
	MachineRef          string            `json:"machineRef" explicit:"*"`
	Image               string            `json:"image,omitempty" explicit:"*"`
	ImageCredentialsRef string            `json:"imageCredentialsRef,omitempty"`
	ImageTrustBundleRef string            `json:"imageTrustBundleRef,omitempty"`
	BindAddress         string            `json:"bindAddress,omitempty"`
	Endpoints           []ServiceEndpoint `json:"endpoints"`
	TLS                 ServiceTLS        `json:"tls"`
	Port                *int              `json:"port,omitempty"`
}

type RegistrySpec struct {
	Managed  *ManagedRegistry  `json:"managed,omitempty" arm:"true"`
	External *ExternalRegistry `json:"external,omitempty" arm:"true"`
}

type ManagedRegistry struct {
	PullCredentialsRef string `json:"pullCredentialsRef"`
	ManagedService
	Port           *int       `json:"port,omitempty"`
	TLS            ServiceTLS `json:"tls"`
	CredentialsRef string     `json:"credentialsRef"`
	TrustBundleRef string     `json:"trustBundleRef,omitempty"`
}

type ExternalRegistry struct {
	URL            string     `json:"url" explicit:"*"`
	CredentialsRef string     `json:"credentialsRef,omitempty"`
	TLS            *ClientTLS `json:"tls,omitempty"`
}

type LoadBalancerSpec struct {
	BindAddresses []BindAddress `json:"bindAddresses" explicit:"*"`
}

type BindAddress struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

type OIDCProviderSpec struct {
	IssuerURL      string `json:"issuerURL" explicit:"*"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type LDAPServerSpec struct {
	URLs           []string `json:"urls" explicit:"*"`
	TrustBundleRef string   `json:"trustBundleRef,omitempty"`

	ActiveDirectory *ActiveDirectory `json:"activeDirectory,omitempty"`
}

type LDAPUsers struct {
	BaseDN        string `json:"baseDN"`
	NameAttribute string `json:"nameAttribute"`
	Filter        string `json:"filter,omitempty"`
}

type ActiveDirectory struct {
	Realm string `json:"realm"`
}

func (s ClientTLS) validate() error {
	if s.Verification == "unverified" && s.TrustBundleRef != "" {
		return errors.New("trustBundleRef requires verified TLS")
	}
	return nil
}

func validateImageReference(ref string) error {
	host, image, ok := strings.Cut(ref, "/")
	endpoint, err := url.Parse("https://" + host)
	if !ok || err != nil || endpoint.Host != host || endpoint.User != nil || !validHost(endpoint.Hostname()) || !strings.ContainsAny(host, ".:") || strings.ContainsAny(host, "?#%") || strings.HasSuffix(host, ":") || !relativeImage(image) {
		return errors.New("image requires a registry, repository and explicit non-latest tag or sha256 digest")
	}
	if raw := endpoint.Port(); raw != "" {
		if n, e := strconv.ParseUint(raw, 10, 16); e != nil || n == 0 {
			return errors.New("invalid registry port")
		}
	}

	return nil
}

func (s ManagedService) validateBinding(port *int) error {
	if s.Image != "" {
		if err := validateImageReference(s.Image); err != nil {
			return err
		}
	}
	if s.Image == "" && (s.ImageCredentialsRef != "" || s.ImageTrustBundleRef != "") {
		return errors.New("imageCredentialsRef and imageTrustBundleRef require image")
	}
	if port != nil && (*port < 1 || *port > 65535) {
		return errors.New("port must be in 1..65535")
	}
	names := make(map[string]bool)
	for i, e := range s.Endpoints {
		if names[e.Name] {
			return fmt.Errorf("endpoints[%d] repeats an endpoint name", i)
		}
		names[e.Name] = true
	}
	var ip netip.Addr
	if s.BindAddress != "" {
		var err error
		ip, err = netip.ParseAddr(s.BindAddress)
		if err != nil || ip.Zone() != "" || ip.Is4In6() || ip.IsMulticast() {
			return errors.New("bindAddress must be a unicast IP address or wildcard")
		}
	}
	if len(s.Endpoints) == 0 && (!ip.IsValid() || ip.IsUnspecified()) {
		return errors.New("a managed service needs endpoints or a specific bindAddress")
	}
	return nil
}

var errServiceMode = errors.New("spec requires exactly one of managed or external")

// ProxyDestination is the parsed authority passed to the Squid renderer.
type ProxyDestination struct {
	Address string `json:"address,omitempty"`
	Domain  string `json:"domain,omitempty"`
	Port    int    `json:"port,omitempty"`
}

func ParseProxyDestination(value string) (ProxyDestination, error) {
	invalid := errors.New("expected an IP, DNS name or .domain suffix with optional port")
	host := value
	var d ProxyDestination
	if _, err := netip.ParseAddr(value); err != nil && strings.Contains(value, ":") {
		h, p, err := net.SplitHostPort(value)
		n, conv := strconv.Atoi(p)
		if err != nil || conv != nil || n < 1 || n > 65535 || net.JoinHostPort(h, strconv.Itoa(n)) != value {
			return d, invalid
		}
		host, d.Port = h, n
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !usableIP(ip) {
			return d, invalid
		}
		d.Address = ip.String()
	} else {
		if !validDomain(strings.TrimPrefix(host, ".")) {
			return d, invalid
		}
		d.Domain = host
	}
	return d, nil
}

func (s ProxySpec) validate() error {
	if !exactlyOne(s.Managed != nil, s.External != nil) {
		return errServiceMode
	}
	if s.Managed != nil {
		if s.Managed.AllowedDestinations != nil && len(s.Managed.AllowedDestinations) == 0 {
			return errors.New("spec.managed.allowedDestinations must not be empty")
		}
		for i, value := range s.Managed.AllowedDestinations {
			if _, err := ParseProxyDestination(value); err != nil {
				return fmt.Errorf("spec.managed.allowedDestinations[%d]: %w", i, err)
			}
		}
		return s.Managed.validateBinding(s.Managed.Port)
	}
	if s.External.HTTPProxy == "" && s.External.HTTPSProxy == "" {
		return errors.New("spec.external requires httpProxy or httpsProxy")
	}
	for _, endpoint := range []string{s.External.HTTPProxy, s.External.HTTPSProxy} {
		if endpoint == "" {
			continue
		}
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(endpoint, "?#") {
			return errors.New("spec.external proxy URL must contain only a scheme, host and port")
		}
		if port, err := strconv.Atoi(u.Port()); err != nil || port < 1 || port > 65535 {
			return errors.New("spec.external proxy port must be in 1..65535")
		}
	}
	return nil
}

func resolverIPs(servers []string) bool {
	for _, address := range servers {
		if ip, err := netip.ParseAddr(address); err != nil || !usableIP(ip) {
			return false
		}
	}
	return true
}

func (s DNSServerSpec) validate() error {
	if !exactlyOne(s.Managed != nil, s.External != nil) {
		return errServiceMode
	}
	if s.External != nil {
		if !resolverIPs([]string{s.External.Address}) {
			return errors.New("spec.external.address must be an IP address")
		}
		return nil
	}
	if !resolverIPs(s.Managed.Forwarders) {
		return errors.New("spec.managed.forwarders requires resolver IP addresses")
	}
	names := make(map[string]bool)
	for i, zone := range s.Managed.ForwardZones {
		if !validDomain(zone.Domain) || names[zone.Domain] || len(zone.Forwarders) == 0 || !resolverIPs(zone.Forwarders) {
			return fmt.Errorf("spec.managed.forwardZones[%d] requires a unique DNS suffix and resolver IP addresses", i)
		}
		names[zone.Domain] = true
	}
	return s.Managed.validateBinding(nil)
}

func (s NTPServerSpec) validate() error {
	if !exactlyOne(s.Managed != nil, s.External != nil) {
		return errServiceMode
	}
	if s.External != nil {
		if !validHost(s.External.Address) {
			return errors.New("spec.external.address must be an IP address or DNS name")
		}
		return nil
	}
	for i, host := range s.Managed.UpstreamSources {
		if !validHost(host) {
			return fmt.Errorf("spec.managed.upstreamSources[%d] must be an IP address or DNS name", i)
		}
	}
	return s.Managed.validateBinding(nil)
}

func (s ArtifactServerSpec) binding() ManagedService {
	return ManagedService{MachineRef: s.MachineRef, Image: s.Image, ImageCredentialsRef: s.ImageCredentialsRef, ImageTrustBundleRef: s.ImageTrustBundleRef, BindAddress: s.BindAddress, Endpoints: s.Endpoints}
}

func (s ArtifactServerSpec) validate() error {
	if len(s.Endpoints) == 0 {
		return errors.New("spec.endpoints must contain at least one endpoint")
	}
	return s.binding().validateBinding(s.Port)
}

func (s RegistrySpec) validate() error {
	if m := s.Managed; m != nil && m.CredentialsRef == m.PullCredentialsRef {
		return errors.New("mirror read and write credentials must differ")
	}
	if !exactlyOne(s.Managed != nil, s.External != nil) {
		return errServiceMode
	}
	if s.Managed != nil {
		return s.Managed.validateBinding(s.Managed.Port)
	}
	u, err := url.Parse(s.External.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(s.External.URL, "?#") {
		return errors.New("spec.external.url requires HTTPS without credentials, query or fragment")
	}
	return nil
}

func (s LoadBalancerSpec) validate() error {
	if len(s.BindAddresses) == 0 {
		return errors.New("spec.bindAddresses must contain at least one address")
	}
	names := make(map[string]bool)
	seen := make(map[netip.Addr]bool)
	for i, binding := range s.BindAddresses {
		ip, err := netip.ParseAddr(binding.Address)
		if err != nil || !usableIP(ip) || seen[ip] {
			return fmt.Errorf("spec.bindAddresses[%d].address must be a distinct IP address", i)
		}
		seen[ip] = true
		if len(s.BindAddresses) > 1 && (binding.Name == "" || names[binding.Name]) {
			return errors.New("spec.bindAddresses requires distinct names for multiple addresses")
		}
		names[binding.Name] = true
	}
	return nil
}

func (s OIDCProviderSpec) validate() error {
	u, err := url.Parse(s.IssuerURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.HasSuffix(s.IssuerURL, "/") || strings.ContainsAny(s.IssuerURL, "?#") {
		return errors.New("spec.issuerURL must be an HTTPS issuer without credentials, query, fragment or trailing slash")
	}
	return nil
}

func (s LDAPServerSpec) validate() error {
	if len(s.URLs) == 0 {
		return errors.New("spec.urls must include a directory server")
	}
	seen := make(map[string]bool)
	for i, address := range s.URLs {
		u, err := url.Parse(address)
		if err != nil || !strings.HasPrefix(address, "ldaps://") || u.Hostname() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(address, "?#") || seen[address] {
			return fmt.Errorf("spec.urls[%d] must be a distinct ldaps endpoint without a path or credentials", i)
		}
		seen[address] = true
	}
	return nil
}
