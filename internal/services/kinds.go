package services

import (
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// kind holds the facts of one managed-service kind. Changing a value
// other than external moves the request digest or play call of live services.
type kind struct {
	version, implementation, image string
	// external names the kind in the refusal for an unmanaged declaration.
	external string
	// slug names the content root; unit names the systemd unit.
	slug, unit string
	play       string
	// prefix starts every play variable.
	prefix string
	// listener kinds publish named HTTPS listeners instead of a port answer.
	listener, labelLevel, clients bool
	// transports are the protocols its port opens in the host firewall.
	transports []string
	// destination kinds are reachable through a managed proxy allowlist.
	destination bool
	// binding returns the managed binding and declared port, or nil when external.
	binding   func(spec any) (*api.ManagedService, *int, bool)
	configure func(d *Managed, spec any, objects []api.Object) error
	answered  func(d *Managed, answer string) bool
	// compare folds the projected settings into actual; false means unknown.
	compare func(d *Managed, s *settings, actual map[string]any) (bool, error)
}

var kinds map[api.Kind]*kind

// init breaks the cycle through the proxy allowlist, which reads the table.
func init() {
	kinds = map[api.Kind]*kind{
		api.Registry: {
			version: "managed-service-v1", implementation: "registry-distribution-v1", image: distribution,
			external: "registry", slug: "registry", unit: "registry", play: "registry", prefix: "bootwright_managed_service_",
			labelLevel: true, destination: true, transports: []string{"tcp"},
			binding: typed(func(s *api.RegistrySpec) (*api.ManagedService, *int) {
				if m := s.Managed; m != nil {
					return &m.ManagedService, m.Port
				}
				return nil, nil
			}),
			configure: func(d *Managed, spec any, _ []api.Object) error {
				m := spec.(*api.RegistrySpec).Managed
				d.tls, d.login, d.writer = m.TLS, m.PullCredentialsRef, m.CredentialsRef
				d.request["credentialsRef"] = d.login
				return nil
			},
			answered: func(_ *Managed, answer string) bool {
				return httpStatus.MatchString(answer) && strings.HasPrefix(answer[9:], "200")
			},
			compare: compareTLS,
		},
		api.ArtifactServer: {
			version: "artifact-server-nginx-v1", image: nginx,
			slug: "artifact-server", unit: "artifacts", play: "artifact_server", prefix: "bootwright_artifact_server_",
			listener: true, destination: true, transports: []string{"tcp"},
			binding: typed(func(s *api.ArtifactServerSpec) (*api.ManagedService, *int) {
				return &api.ManagedService{MachineRef: s.MachineRef, Image: s.Image, BindAddress: s.BindAddress, Endpoints: s.Endpoints}, s.Port
			}),
			configure: func(d *Managed, spec any, _ []api.Object) error {
				d.tls = spec.(*api.ArtifactServerSpec).TLS
				return nil
			},
			answered: func(*Managed, string) bool { return false },
			compare:  compareTLS,
		},
		api.NTPServer: {
			version: "managed-service-v1", implementation: "ntp-server-chrony-v1", image: chrony,
			external: "NTP", slug: "ntp", unit: "ntp", play: "ntp_server", prefix: "bootwright_managed_service_",
			clients: true, transports: []string{"udp"},
			binding: typed(func(s *api.NTPServerSpec) (*api.ManagedService, *int) {
				if m := s.Managed; m != nil {
					return &m.ManagedService, nil
				}
				return nil, nil
			}),
			configure: func(d *Managed, spec any, _ []api.Object) error {
				if sources := spec.(*api.NTPServerSpec).Managed.UpstreamSources; len(sources) > 0 {
					d.request["sources"] = unique(sources)
				}
				return nil
			},
			answered: func(_ *Managed, answer string) bool {
				value, ok := strings.CutPrefix(answer, "stratum=")
				n, err := strconv.ParseUint(value, 10, 8)
				return ok && err == nil && strconv.Itoa(int(n)) == value
			},
			compare: func(_ *Managed, s *settings, actual map[string]any) (bool, error) {
				if s.UpstreamSources == nil {
					return false, nil
				}
				delete(actual, "sources")
				if len(s.UpstreamSources) > 0 {
					actual["sources"] = s.UpstreamSources
				}
				return true, nil
			},
		},
		api.Proxy: {
			version: "managed-service-v1", implementation: "proxy-squid-v1", image: squid,
			external: "proxy", slug: "proxy", unit: "proxy", play: "proxy", prefix: "bootwright_managed_service_",
			clients: true, transports: []string{"tcp"},
			binding: typed(func(s *api.ProxySpec) (*api.ManagedService, *int) {
				if m := s.Managed; m != nil {
					return &m.ManagedService, m.Port
				}
				return nil, nil
			}),
			configure: func(d *Managed, spec any, objects []api.Object) error {
				if allowed := spec.(*api.ProxySpec).Managed.AllowedDestinations; allowed != nil {
					list, err := allowedDestinations(allowed, objects)
					if err != nil {
						return err
					}
					d.request["destinations"] = list
				}
				return nil
			},
			answered: func(_ *Managed, answer string) bool { return httpStatus.MatchString(answer) },
			compare: func(_ *Managed, s *settings, actual map[string]any) (bool, error) {
				if s.AllowedDestinations == nil {
					return false, nil
				}
				delete(actual, "destinations")
				if len(s.AllowedDestinations) > 0 {
					list, err := destinations(s.AllowedDestinations)
					if err != nil {
						return false, err
					}
					actual["destinations"] = list
				}
				return true, nil
			},
		},
		api.DNSServer: {
			version: "managed-service-v1", implementation: "dns-server-dnsmasq-v1", image: dnsmasq,
			external: "DNS", slug: "dns", unit: "dns", play: "dns_server", prefix: "bootwright_managed_service_",
			transports: []string{"tcp", "udp"},
			binding: typed(func(s *api.DNSServerSpec) (*api.ManagedService, *int) {
				if m := s.Managed; m != nil {
					return &m.ManagedService, nil
				}
				return nil, nil
			}),
			configure: func(d *Managed, spec any, objects []api.Object) error {
				return d.configureDNS(spec.(*api.DNSServerSpec).Managed, objects)
			},
			answered: func(d *Managed, answer string) bool { return d.expected != "" && answer == d.expected },
			compare: func(_ *Managed, s *settings, actual map[string]any) (bool, error) {
				if s.Forwarders == nil || s.ForwardZones == nil {
					return false, nil
				}
				delete(actual, "forwarders")
				delete(actual, "forwardZones")
				if len(s.Forwarders) > 0 {
					actual["forwarders"] = s.Forwarders
				}
				if len(s.ForwardZones) > 0 {
					actual["forwardZones"] = s.ForwardZones
				}
				return true, nil
			},
		},
	}
}

func compareTLS(d *Managed, s *settings, _ map[string]any) (bool, error) {
	return s.MinVersion == d.tls.MinVersion, nil
}

// typed rejects a spec of another kind instead of panicking.
func typed[T any](binding func(*T) (*api.ManagedService, *int)) func(any) (*api.ManagedService, *int, bool) {
	return func(spec any) (*api.ManagedService, *int, bool) {
		s, ok := spec.(*T)
		if !ok {
			return nil, nil, false
		}
		svc, port := binding(s)
		return svc, port, true
	}
}

// ContentRoot is the host directory that holds the files of one managed
// service of kind k.
func ContentRoot(contextName string, k api.Kind, name string) string {
	return "/var/lib/bootwright-hosted/" + contextName + "/services/" + kinds[k].slug + "/" + name
}
