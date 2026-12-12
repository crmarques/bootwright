package v1alpha1

import "fmt"

// CephClusterSpec describes the installation baseline. Subsequent releases
// belong to ordered ceph-upgrade bindings. Only vendor documents are open.
type CephClusterSpec struct {
	Image               string              `json:"image"`
	Images              map[string]string   `json:"images,omitzero"`
	Packages            CephPackages        `json:"packages"`
	Proxy               *ProxyReference     `json:"proxy,omitempty"`
	Registry            CephRegistry        `json:"registry"`
	License             *CephLicense        `json:"license,omitempty"`
	CallHome            string              `json:"callHome,omitempty" enum:"enabled,disabled"`
	SSH                 CephSSH             `json:"ssh"`
	BootstrapMachineRef string              `json:"bootstrapMachineRef"`
	Hosts               []CephHost          `json:"hosts"`
	PublicNetworkRefs   []string            `json:"publicNetworkRefs"`
	ClusterNetworkRefs  []string            `json:"clusterNetworkRefs,omitzero"`
	FIPS                *bool               `json:"fips,omitempty"`
	Stretch             *CephStretch        `json:"stretch,omitempty"`
	Services            []map[string]any    `json:"services"`
	ServiceSecrets      []CephServiceSecret `json:"serviceSecrets,omitzero"`
	Logins              CephLogins          `json:"logins"`
	SignOn              *CephSignOn         `json:"signOn,omitempty"`
}

type CephPackages struct {
	Version        string `json:"version"`
	Repository     string `json:"repository,omitempty"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type CephRegistry struct {
	CredentialsRef string `json:"credentialsRef"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

type CephLicense struct {
	Accept *bool `json:"accept,omitempty"`
}

type CephSSH struct {
	User       string `json:"user,omitempty"`
	KeyPairRef string `json:"keyPairRef"`
}

type CephHost struct {
	MachineRef string   `json:"machineRef"`
	Labels     []string `json:"labels,omitzero"`
}

type CephStretch struct {
	DataSites            []string `json:"dataSites"`
	TiebreakerMachineRef string   `json:"tiebreakerMachineRef"`
}

type CephServiceSecret struct {
	Service   string `json:"service"`
	Path      string `json:"path"`
	SecretRef string `json:"secretRef"`
	Part      string `json:"part"`
}

type CephLogins struct {
	DashboardRef  string `json:"dashboardRef"`
	MonitoringRef string `json:"monitoringRef,omitempty"`
	GrafanaRef    string `json:"grafanaRef,omitempty"`
}

type CephSignOn struct {
	OIDCProviderRef string         `json:"oidcProviderRef"`
	ClientID        string         `json:"clientId"`
	ClientSecretRef string         `json:"clientSecretRef"`
	CookieSecretRef string         `json:"cookieSecretRef"`
	ServiceSpec     map[string]any `json:"serviceSpec,omitzero"`
}

func (s CephClusterSpec) validate() error {
	hosts := make(map[string]bool, len(s.Hosts))
	for _, host := range s.Hosts {
		if hosts[host.MachineRef] {
			return fmt.Errorf("spec.hosts repeats a machineRef")
		}
		hosts[host.MachineRef] = true
	}
	if len(hosts) < 3 || !hosts[s.BootstrapMachineRef] {
		return fmt.Errorf("spec.hosts requires at least three hosts including bootstrapMachineRef")
	}
	if len(s.PublicNetworkRefs) == 0 {
		return fmt.Errorf("spec.publicNetworkRefs requires a network")
	}
	if stretch := s.Stretch; stretch != nil {
		if len(stretch.DataSites) != 2 || stretch.DataSites[0] == stretch.DataSites[1] {
			return fmt.Errorf("spec.stretch.dataSites requires two distinct sites")
		}
		if !hosts[stretch.TiebreakerMachineRef] {
			return fmt.Errorf("spec.stretch.tiebreakerMachineRef must name a host")
		}
	}

	services := make(map[string]bool)
	authEnabled := false
	for i, svc := range s.Services {
		if hasCephCredential(svc) {
			return fmt.Errorf("spec.services[%d] must bind credentials through serviceSecrets", i)
		}
		kind, _ := svc["service_type"].(string)
		switch kind {
		case "", "host", "oauth2-proxy":
			return fmt.Errorf("spec.services[%d].service_type is missing or unsupported", i)
		case "mgmt-gateway":
			cfg, _ := svc["spec"].(map[string]any)
			authEnabled = authEnabled || cfg["enable_auth"] == true
		case "prometheus", "alertmanager":
			if s.Logins.MonitoringRef == "" {
				return fmt.Errorf("spec.logins.monitoringRef is required for monitoring")
			}
		case "grafana":
			if s.Logins.GrafanaRef == "" {
				return fmt.Errorf("spec.logins.grafanaRef is required for Grafana")
			}
		}
		services[kind] = true
	}
	if !services["mon"] || !services["mgr"] {
		return fmt.Errorf("spec.services requires mon and mgr services")
	}
	if s.SignOn != nil {
		if !authEnabled {
			return fmt.Errorf("spec.signOn requires a mgmt-gateway with enable_auth")
		}
		cfg := s.SignOn.ServiceSpec
		_, hasClient := cfg["client_id"]
		_, hasIssuer := cfg["oidc_issuer_url"]
		if hasClient || hasIssuer || hasCephCredential(cfg) {
			return fmt.Errorf("spec.signOn.serviceSpec contains a reserved field")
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
			switch key {
			case "password", "token", "ssl_key", "private_key", "client_secret", "cookie_secret":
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
