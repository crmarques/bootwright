package v1alpha1

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// CephClusterSpec describes the installation baseline. Subsequent releases
// belong to ordered ceph-upgrade bindings. Only vendor documents are open.
type CephClusterSpec struct {
	Release         CephRelease       `json:"release" explicit:"*"`
	Sources         CephSources       `json:"sources" explicit:"*"`
	AuxiliaryImages map[string]string `json:"auxiliaryImages,omitzero" explicit:"*"`
	Topology        CephTopology      `json:"topology"`
	Networking      CephNetworking    `json:"networking"`
	Security        CephSecurity      `json:"security,omitzero"`
	Config          *CephConfig       `json:"config,omitempty"`
	Access          CephAccess        `json:"access"`
	Orchestration   CephOrchestration `json:"orchestration"`
	Vendor          CephVendor        `json:"vendor,omitzero"`
}
type CephRelease struct {
	DaemonImage        string `json:"daemonImage"`
	HostPackageVersion string `json:"hostPackageVersion"`
}
type CephSources struct {
	Images            ImageSource        `json:"images"`
	PackageRepository *PackageRepository `json:"packageRepository,omitempty"`
}
type PackageRepository struct {
	URL            string `json:"url"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}
type CephTopology struct {
	BootstrapMachineRef string       `json:"bootstrapMachineRef"`
	Hosts               []CephHost   `json:"hosts"`
	Stretch             *CephStretch `json:"stretch,omitempty"`
	SingleHostDefaults  bool         `json:"singleHostDefaults,omitempty"`
}
type CephNetworking struct {
	PublicNetworkRefs  []string `json:"publicNetworkRefs"`
	ClusterNetworkRefs []string `json:"clusterNetworkRefs,omitzero"`
	EgressProfileRef   string   `json:"egressProfileRef,omitempty"`
}

// CephConfig is the closed set of cluster options that the bootstrap
// configuration carries. No other option and no other section is admitted.
type CephConfig struct {
	Global *CephPoolDefaults `json:"global,omitempty"`
	OSD    *CephOSDMemory    `json:"osd,omitempty"`
}

type CephPoolDefaults struct {
	Size    string `json:"osd_pool_default_size" enum:"2"`
	MinSize string `json:"osd_pool_default_min_size" enum:"2"`
}

type CephOSDMemory struct {
	Autotune string `json:"osd_memory_target_autotune" enum:"false"`
	Target   string `json:"osd_memory_target"`
}

const cephMemoryFloor = 2 << 30

func (m CephOSDMemory) validate() error {
	bytes, err := strconv.ParseUint(m.Target, 10, 64)
	if err != nil || strconv.FormatUint(bytes, 10) != m.Target || bytes < cephMemoryFloor {
		return fmt.Errorf("osd_memory_target requires canonical decimal bytes from 2147483648 through 18446744073709551615")
	}
	return nil
}

type CephSecurity struct {
	FIPS  *bool      `json:"fips,omitempty"`
	CephX *CephXSpec `json:"cephx,omitempty"`
}

type CephXSpec struct {
	KeyType string `json:"keyType" enum:"aes256k"`
}
type CephOrchestration struct {
	PreflightPackageVersion string              `json:"preflightPackageVersion" explicit:"*"`
	Services                []map[string]any    `json:"services" explicit:"*"`
	ServiceSecrets          []CephServiceSecret `json:"serviceSecrets,omitzero" explicit:"*"`
}
type CephVendor struct {
	License  *CephLicense `json:"license,omitempty"`
	CallHome string       `json:"callHome,omitempty" enum:"enabled,disabled"`
}

type CephLicense struct {
	Accept *bool `json:"accept,omitempty" explicit:"*"`
}

type CephSSH struct {
	User       string `json:"user,omitempty"`
	KeyPairRef string `json:"keyPairRef"`
}

type CephHost struct {
	MachineRef string   `json:"machineRef"`
	Hostname   string   `json:"hostname,omitempty"`
	Labels     []string `json:"labels,omitzero"`
}

// Name is the host name that cephadm knows the Ceph host by: the declared
// name of a provided host, else its Machine's name in the machines domain.
func (h CephHost) Name(machinesDomain string) string {
	if h.Hostname != "" {
		return h.Hostname
	}
	return h.MachineRef + "." + machinesDomain
}

type CephStretch struct {
	DataSiteRefs         []string `json:"dataSiteRefs"`
	TiebreakerMachineRef string   `json:"tiebreakerMachineRef"`
}

type CephServiceSecret struct {
	ServiceRef string `json:"serviceRef"`
	Path       string `json:"path"`
	SecretRef  string `json:"secretRef"`
	Part       string `json:"part"`
}

type CephDashboard struct {
	AdminRef string    `json:"adminRef"`
	OIDC     *CephOIDC `json:"oidc,omitempty"`
}
type CephAccess struct {
	SSH            CephSSH       `json:"ssh"`
	Dashboard      CephDashboard `json:"dashboard"`
	MonitoringRef  string        `json:"monitoringRef,omitempty"`
	GrafanaRef     string        `json:"grafanaRef,omitempty"`
	AllowedSources []string      `json:"allowedSources,omitzero"`
}

type CephOIDC struct {
	ProviderRef     string         `json:"providerRef"`
	ClientID        string         `json:"clientId"`
	ClientSecretRef string         `json:"clientSecretRef"`
	CookieSecretRef string         `json:"cookieSecretRef"`
	ServiceSpec     map[string]any `json:"serviceSpec,omitzero" explicit:"*"`
	Suspended       *bool          `json:"suspended,omitempty"`
}

// MemberMachines lists the Machine names of the topology hosts in declared order.
func (s CephClusterSpec) MemberMachines() []string {
	names := make([]string, 0, len(s.Topology.Hosts))
	for _, h := range s.Topology.Hosts {
		names = append(names, h.MachineRef)
	}
	return names
}

func (s CephClusterSpec) validate() error {
	if !packageVersion.MatchString(s.Orchestration.PreflightPackageVersion) {
		return fmt.Errorf("spec.orchestration.preflightPackageVersion requires an exact cephadm-ansible RPM version-release")
	}
	for name, image := range s.AuxiliaryImages {
		if !relativeImage(image) {
			return fmt.Errorf("spec.auxiliaryImages requires relative pinned images")
		}
		if !slices.Contains(CephAuxiliaryNames, name) {
			return fmt.Errorf("spec.auxiliaryImages names an image that cephadm does not know")
		}
	}
	hosts := make(map[string]bool, len(s.Topology.Hosts))
	for _, host := range s.Topology.Hosts {
		if hosts[host.MachineRef] {
			return fmt.Errorf("spec.topology.hosts repeats a machineRef")
		}
		hosts[host.MachineRef] = true
	}
	if s.Topology.SingleHostDefaults {
		if len(hosts) != 1 || !hosts[s.Topology.BootstrapMachineRef] || s.Topology.Stretch != nil {
			return fmt.Errorf("spec.topology.singleHostDefaults requires exactly one host, the bootstrapMachineRef, and no stretch")
		}
	} else if len(hosts) < 3 || !hosts[s.Topology.BootstrapMachineRef] {
		return fmt.Errorf("spec.topology.hosts requires at least three hosts including bootstrapMachineRef")
	}
	if len(s.Networking.PublicNetworkRefs) == 0 {
		return fmt.Errorf("spec.networking.publicNetworkRefs requires a network")
	}
	if stretch := s.Topology.Stretch; stretch != nil {
		if len(stretch.DataSiteRefs) != 2 || stretch.DataSiteRefs[0] == stretch.DataSiteRefs[1] {
			return fmt.Errorf("spec.topology.stretch.dataSiteRefs requires two distinct sites")
		}
		if !hosts[stretch.TiebreakerMachineRef] {
			return fmt.Errorf("spec.topology.stretch.tiebreakerMachineRef must name a host")
		}
	}

	services, err := s.serviceIndex()
	if err != nil {
		return err
	}
	authEnabled := false
	for _, svc := range services {
		switch svc.kind {
		case "mgmt-gateway":
			authEnabled = authEnabled || svc.config["enable_auth"] == true
		case "prometheus", "alertmanager":
			if s.Access.MonitoringRef == "" {
				return fmt.Errorf("spec.access.monitoringRef is required for monitoring")
			}
		case "grafana":
			if s.Access.GrafanaRef == "" {
				return fmt.Errorf("spec.access.grafanaRef is required for Grafana")
			}
		}
	}
	if services["mon"].kind == "" || services["mgr"].kind == "" {
		return fmt.Errorf("spec.orchestration.services requires mon and mgr services")
	}
	if s.Access.Dashboard.OIDC != nil {
		if !authEnabled {
			return fmt.Errorf("spec.access.dashboard.oidc requires a mgmt-gateway with enable_auth")
		}
		cfg := s.Access.Dashboard.OIDC.ServiceSpec
		_, hasClient := cfg["client_id"]
		_, hasIssuer := cfg["oidc_issuer_url"]
		if hasClient || hasIssuer || !publicOptions(cfg, &cephDashboardOptions{}) {
			return fieldFailure{"ceph.invalid", "spec.access.dashboard.oidc.serviceSpec", "unsupported public option or reserved field"}
		}
	}
	return nil
}

// Reject known credential fields in open service and SMB documents. Vendor
// validation still has to check each service's full schema before use.
func hasCephCredential(value any) bool {
	switch x := value.(type) {
	case map[string]any:
		for key, child := range x {
			switch strings.ToLower(key) {
			case "password", "token", "ssl_key", "private_key", "client_secret", "cookie_secret",
				"access_key", "secret_key", "client_key", "server_key", "rgw_frontend_ssl_certificate",
				"monitor_password", "keepalived_password":
				return true
			}
			if hasCephCredential(child) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if hasCephCredential(child) {
				return true
			}
		}
	}
	return false
}

// cephService projects only fields used by Bootwright. Keep the original
// document for vendor validation and preserve its service_type and service_id.
// CephUnrealizedServices are the services that Bootwright refuses to declare:
// it creates oauth2-proxy and SMB itself, and does not realize host, iSCSI or
// CephFS mirroring.
var CephUnrealizedServices = []string{"host", "oauth2-proxy", "smb", "iscsi", "cephfs-mirror"}

// CephListenerServices run the dashboard and monitoring listeners that
// spec.access.allowedSources narrows.
var CephListenerServices = []string{"mgr", "prometheus", "alertmanager", "grafana", "mgmt-gateway"}

// CephPlacementKeys are the placement fields Bootwright passes to cephadm.
var CephPlacementKeys = []string{"label", "hosts", "count", "count_per_host"}

// A placement selects Ceph hosts by one label or by one list of host names.
// Patterns and host objects are not resolved against the declared hosts.
func checkCephPlacement(placement map[string]any) error {
	for key := range placement {
		if !slices.Contains(CephPlacementKeys, key) {
			return fmt.Errorf("holds %q, which Bootwright does not support (use label or hosts)", key)
		}
	}
	label, hasLabel := placement["label"]
	list, hasHosts := placement["hosts"]
	if hasLabel == hasHosts {
		return fmt.Errorf("requires exactly one of label or hosts")
	}
	if name, _ := label.(string); hasLabel && name == "" {
		return fmt.Errorf("label requires a name")
	}
	if hosts, _ := list.([]any); hasHosts {
		if len(hosts) == 0 {
			return fmt.Errorf("hosts requires a nonempty list")
		}
		for _, entry := range hosts {
			if _, ok := entry.(string); !ok {
				return fmt.Errorf("hosts requires host names as strings")
			}
		}
	}
	return nil
}

type cephService struct {
	kind      string
	backend   string
	config    map[string]any
	placement map[string]any
}

func (c cephService) virtualIPs() ([]any, error) {
	var ips []any
	if ip, ok := c.config["virtual_ip"]; ok {
		ips = []any{ip}
	}
	if raw, ok := c.config["virtual_ips_list"]; ok {
		list, _ := raw.([]any)
		if len(list) == 0 || len(ips) != 0 {
			return nil, fmt.Errorf("spec.orchestration.services requires one virtual IP source")
		}
		ips = list
	}
	return ips, nil
}

func (s CephClusterSpec) serviceIndex() (map[string]cephService, error) {
	services := make(map[string]cephService, len(s.Orchestration.Services))
	for i, doc := range s.Orchestration.Services {
		kind, _ := doc["service_type"].(string)
		id, _ := doc["service_id"].(string)
		_, hasID := doc["service_id"]
		if !validName(kind) || slices.Contains(CephUnrealizedServices, kind) || hasID && !labelPart.MatchString(id) {
			return nil, fmt.Errorf("spec.orchestration.services[%d] has a missing or invalid service_type or service_id", i)
		}
		key := kind
		if hasID {
			key += "." + id
		}
		if name, ok := doc["service_name"]; services[key].kind != "" || ok && name != key {
			return nil, fmt.Errorf("spec.orchestration.services[%d] repeats or contradicts its service key", i)
		}

		config, _ := doc["spec"].(map[string]any)
		placement, _ := doc["placement"].(map[string]any)
		if doc["spec"] != nil && config == nil || doc["placement"] != nil && placement == nil {
			return nil, fmt.Errorf("spec.orchestration.services[%d] requires mappings for spec and placement", i)
		}
		if !publicService(doc, kind, config, placement) {
			return nil, fieldFailure{"ceph.invalid", fmt.Sprintf("spec.orchestration.services[%d]", i), "unsupported public service option or credential, use an approved Secret reference"}
		}
		if err := checkCephPlacement(placement); err != nil {
			return nil, fmt.Errorf("spec.orchestration.services[%d].placement %w", i, err)
		}
		if kind == "rgw" {
			for _, field := range []string{"rgw_realm", "rgw_zonegroup", "rgw_zone"} {
				_, nested := config[field]
				_, topLevel := doc[field]
				if nested || topLevel {
					return nil, fmt.Errorf("spec.orchestration.services[%d] must leave realm and zone selection to CephObjectGateway", i)
				}
			}
		}
		backend, _ := config["backend_service"].(string)
		services[key] = cephService{kind: kind, backend: backend, config: config, placement: placement}
	}
	for _, svc := range services {
		if svc.kind == "ingress" && (services[svc.backend].kind == "" || services[svc.backend].kind == "ingress") {
			return nil, fmt.Errorf("spec.orchestration.services ingress requires a declared non-ingress spec.backend_service")
		}
	}
	destinations := make(map[[2]string]string)
	for i, b := range s.Orchestration.ServiceSecrets {
		svc, ok := services[b.ServiceRef]
		dest := [2]string{b.ServiceRef, b.Path}
		field := strings.TrimPrefix(b.Path, "/spec/")
		_, present := svc.config[field]
		if !ok || b.SecretRef == "" || present || destinations[dest] != "" || !b.allowed(svc.kind) {
			return nil, fmt.Errorf("spec.orchestration.serviceSecrets[%d] has an unknown service, invalid part or conflicting destination", i)
		}
		destinations[dest] = b.SecretRef
	}
	for _, binding := range s.Orchestration.ServiceSecrets {
		var paired string
		switch binding.Path {
		case "/spec/ssl_cert", "/spec/server_cert", "/spec/client_cert":
			paired = strings.TrimSuffix(binding.Path, "_cert") + "_key"
		case "/spec/ssl_key", "/spec/server_key", "/spec/client_key":
			paired = strings.TrimSuffix(binding.Path, "_key") + "_cert"
		default:
			continue
		}
		if destinations[[2]string{binding.ServiceRef, paired}] != binding.SecretRef {
			return nil, fmt.Errorf("spec.orchestration.serviceSecrets requires a matching certificate and key")
		}
	}
	return services, nil
}

// Only exact pointers to known scalar fields can receive a Secret part.
// ValidateCeph also checks the referenced Secret's type and declared parts.
func (b CephServiceSecret) allowed(kind string) bool {
	switch b.Path {
	case "/spec/ssl_cert", "/spec/ssl_key":
		return (kind == "rgw" || kind == "ingress" || kind == "mgmt-gateway") && b.tlsPart()
	case "/spec/server_key", "/spec/client_key", "/spec/server_cert", "/spec/client_cert":
		return kind == "nvmeof" && b.tlsPart()
	case "/spec/root_ca_cert":
		return kind == "nvmeof" && b.Part == "ca.crt"
	case "/spec/monitor_password", "/spec/keepalived_password":
		return kind == "ingress"
	}
	return false
}
func (b CephServiceSecret) tlsPart() bool {
	if strings.HasSuffix(b.Path, "_key") {
		return b.Part == "tls.key"
	}
	return b.Part == "tls.crt"
}
