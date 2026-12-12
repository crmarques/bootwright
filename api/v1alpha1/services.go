package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// ProxyReference and ServerReference are explicit selections by consumers.
type ProxyReference struct {
	ProxyRef    string   `json:"proxyRef,omitempty"`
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

type ProxySpec struct {
	Management          string            `json:"management" enum:"managed,external"`
	MachineRef          string            `json:"machineRef,omitempty"`
	Image               string            `json:"image,omitempty"`
	BindAddress         string            `json:"bindAddress,omitempty"`
	Endpoints           []ServiceEndpoint `json:"endpoints,omitzero"`
	Port                *int              `json:"port,omitempty"`
	AllowedDestinations []string          `json:"allowedDestinations,omitzero"`
	Connection          *ProxyConnection  `json:"connection,omitempty"`
}

type ProxyConnection struct {
	HTTPProxy       string `json:"httpProxy,omitempty"`
	HTTPSProxy      string `json:"httpsProxy,omitempty"`
	CredentialsRef  string `json:"credentialsRef,omitempty"`
	TrustBundleRef  string `json:"trustBundleRef,omitempty"`
	TLSVerification string `json:"tlsVerification,omitempty" enum:"verified,unverified" explicit:"unverified"`
}

type DNSServerSpec struct {
	Management   string            `json:"management" enum:"managed,external"`
	MachineRef   string            `json:"machineRef,omitempty"`
	Image        string            `json:"image,omitempty"`
	BindAddress  string            `json:"bindAddress,omitempty"`
	Endpoints    []ServiceEndpoint `json:"endpoints,omitzero"`
	Address      string            `json:"address,omitempty"`
	Forwarders   []string          `json:"forwarders,omitzero"`
	ForwardZones []DNSForwardZone  `json:"forwardZones,omitzero"`
}

type DNSForwardZone struct {
	Domain     string   `json:"domain"`
	Forwarders []string `json:"forwarders"`
}

type NTPServerSpec struct {
	Management      string            `json:"management" enum:"managed,external"`
	MachineRef      string            `json:"machineRef,omitempty"`
	Image           string            `json:"image,omitempty"`
	BindAddress     string            `json:"bindAddress,omitempty"`
	Endpoints       []ServiceEndpoint `json:"endpoints,omitzero"`
	Address         string            `json:"address,omitempty"`
	UpstreamSources []string          `json:"upstreamSources,omitzero"`
}

// ArtifactServerSpec is always managed and must have a serving certificate.
type ArtifactServerSpec struct {
	MachineRef  string            `json:"machineRef"`
	Image       string            `json:"image,omitempty"`
	BindAddress string            `json:"bindAddress,omitempty"`
	Endpoints   []ServiceEndpoint `json:"endpoints"`
	TLS         ServiceTLS        `json:"tls"`
	Port        *int              `json:"port,omitempty"`
}

type RegistrySpec struct {
	Management      string            `json:"management" enum:"managed,external"`
	MachineRef      string            `json:"machineRef,omitempty"`
	Image           string            `json:"image,omitempty"`
	BindAddress     string            `json:"bindAddress,omitempty"`
	Endpoints       []ServiceEndpoint `json:"endpoints,omitzero"`
	Port            *int              `json:"port,omitempty"`
	TLS             *ServiceTLS       `json:"tls,omitempty"`
	CredentialsRef  string            `json:"credentialsRef,omitempty"`
	TrustBundleRef  string            `json:"trustBundleRef,omitempty"`
	URL             string            `json:"url,omitempty"`
	TLSVerification string            `json:"tlsVerification,omitempty" enum:"verified,unverified" explicit:"unverified"`
}

type LoadBalancerSpec struct {
	BindAddresses []BindAddress `json:"bindAddresses"`
}

type BindAddress struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

type OIDCProviderSpec struct {
	IssuerURL      string `json:"issuerURL"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type LDAPServerSpec struct {
	URLs            []string         `json:"urls"`
	TrustBundleRef  string           `json:"trustBundleRef,omitempty"`
	BindDN          string           `json:"bindDN"`
	BindPasswordRef string           `json:"bindPasswordRef"`
	Users           LDAPUsers        `json:"users"`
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

func validateService(mode, machine, image, bind string, endpoints []ServiceEndpoint, port *int) error {
	if mode == "external" {
		if machine != "" || image != "" || bind != "" || endpoints != nil || port != nil {
			return errors.New("external service cannot declare managed deployment fields")
		}
		return nil
	}
	if machine == "" {
		return errors.New("managed service needs spec.machineRef")
	}
	if port != nil && (*port < 1 || *port > 65535) {
		return errors.New("spec.port must be in 1..65535")
	}
	names := make(map[string]bool)
	for i, endpoint := range endpoints {
		if names[endpoint.Name] {
			return fmt.Errorf("spec.endpoints[%d] repeats an endpoint name", i)
		}
		names[endpoint.Name] = true
	}
	if bind != "" {
		address, err := netip.ParseAddr(bind)
		if err != nil {
			return errors.New("spec.bindAddress must be an IP address")
		}
		if address.IsUnspecified() && len(endpoints) == 0 {
			return errors.New("a wildcard spec.bindAddress needs endpoints")
		}
	}
	return nil
}

func (s ProxySpec) validate() error {
	if s.Management == "managed" && s.Connection != nil {
		return errors.New("spec.connection requires external proxy management")
	}
	if s.Management == "external" {
		if s.AllowedDestinations != nil {
			return errors.New("spec.allowedDestinations requires managed proxy")
		}
		if s.Connection == nil || (s.Connection.HTTPProxy == "" && s.Connection.HTTPSProxy == "") {
			return errors.New("external proxy needs spec.connection.httpProxy or httpsProxy")
		}
		for _, endpoint := range []string{s.Connection.HTTPProxy, s.Connection.HTTPSProxy} {
			if endpoint == "" {
				continue
			}
			u, err := url.Parse(endpoint)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Port() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(endpoint, "?#") {
				return errors.New("spec.connection proxy URL must contain only a scheme, host and port")
			}
		}
	}
	return validateService(s.Management, s.MachineRef, s.Image, s.BindAddress, s.Endpoints, s.Port)
}

func (s DNSServerSpec) validate() error {
	if s.Management == "external" {
		if _, err := netip.ParseAddr(s.Address); err != nil {
			return errors.New("external DNS needs an IP address in spec.address")
		}
		if s.Forwarders != nil || s.ForwardZones != nil {
			return errors.New("external DNS cannot declare forwarders or forwardZones")
		}
	} else if s.Address != "" {
		return errors.New("spec.address requires external DNS")
	}
	for i, zone := range s.ForwardZones {
		if len(zone.Forwarders) == 0 {
			return fmt.Errorf("spec.forwardZones[%d].forwarders is empty", i)
		}
	}
	return validateService(s.Management, s.MachineRef, s.Image, s.BindAddress, s.Endpoints, nil)
}

func (s NTPServerSpec) validate() error {
	if (s.Management == "external") != (s.Address != "") {
		return errors.New("spec.address is required only for external NTP")
	}
	if s.Management == "external" && s.UpstreamSources != nil {
		return errors.New("spec.upstreamSources requires managed NTP")
	}
	return validateService(s.Management, s.MachineRef, s.Image, s.BindAddress, s.Endpoints, nil)
}

func (s ArtifactServerSpec) validate() error {
	if len(s.Endpoints) == 0 {
		return errors.New("spec.endpoints must contain at least one endpoint")
	}
	return validateService("managed", s.MachineRef, s.Image, s.BindAddress, s.Endpoints, s.Port)
}

func (s RegistrySpec) validate() error {
	if s.Management == "managed" {
		if s.TLS == nil || s.CredentialsRef == "" {
			return errors.New("managed registry needs spec.tls and spec.credentialsRef")
		}
		if s.URL != "" || s.TLSVerification != "" {
			return errors.New("spec.url and spec.tlsVerification require an external registry")
		}
	} else if s.URL == "" || s.TLS != nil {
		return errors.New("external registry requires spec.url and cannot declare spec.tls")
	} else if strings.Contains(s.URL, "@") {
		return errors.New("spec.url cannot contain credentials")
	}
	return validateService(s.Management, s.MachineRef, s.Image, s.BindAddress, s.Endpoints, s.Port)
}

func (s LoadBalancerSpec) validate() error {
	if len(s.BindAddresses) == 0 {
		return errors.New("spec.bindAddresses must contain at least one address")
	}
	names := make(map[string]bool)
	for i, binding := range s.BindAddresses {
		if _, err := netip.ParseAddr(binding.Address); err != nil {
			return fmt.Errorf("spec.bindAddresses[%d].address must be an IP address", i)
		}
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
