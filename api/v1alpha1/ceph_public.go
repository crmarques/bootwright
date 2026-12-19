package v1alpha1

import (
	"reflect"

	"go.yaml.in/yaml/v3"
)

// Keep native wire names and omission semantics. Only these public options
// may cross the boundary into a plan, portable object or service document.
type cephDevices struct {
	Paths []string `json:"paths"`
}
type cephOSDOptions struct {
	Data      cephDevices  `json:"data_devices"`
	DB        *cephDevices `json:"db_devices,omitempty"`
	WAL       *cephDevices `json:"wal_devices,omitempty"`
	Encrypted bool         `json:"encrypted,omitempty"`
	TPM       bool         `json:"tpm2,omitempty"`
}
type cephIngressOptions struct {
	Backend   string   `json:"backend_service"`
	IP        string   `json:"virtual_ip,omitempty"`
	IPs       []string `json:"virtual_ips_list,omitempty"`
	Networks  []string `json:"virtual_interface_networks,omitempty"`
	Port      int      `json:"frontend_port,omitempty"`
	Monitor   int      `json:"monitor_port,omitempty"`
	Router    int      `json:"first_virtual_router_id,omitempty"`
	Keepalive bool     `json:"keepalive_only,omitempty"`
	SSL       bool     `json:"ssl,omitempty"`
}

// CephDashboardOptions contains the public oauth2-proxy service options.
// The provider supplies the issuer and private client settings separately.
// Keep the native fields in lexical order to preserve the request fingerprint.
type CephDashboardOptions struct {
	AllowlistDomains    []string `json:"allowlist_domains,omitzero"`
	ProviderDisplayName string   `json:"provider_display_name,omitempty"`
	RedirectURL         string   `json:"redirect_url,omitempty"`
}

type cephServicePlacement struct {
	Hosts   []string `json:"hosts,omitempty"`
	Label   string   `json:"label,omitempty"`
	Count   int      `json:"count,omitempty"`
	PerHost int      `json:"count_per_host,omitempty"`
}

func publicServiceOptions(kind string) any {
	switch kind {
	case "mon", "mgr", "mds", "rbd-mirror", "crash", "ceph-exporter", "node-exporter", "alertmanager":
		return &struct{}{}
	case "osd":
		return &cephOSDOptions{}
	case "ingress":
		return &cephIngressOptions{}
	case "mgmt-gateway":
		return &struct {
			Port int    `json:"port,omitempty"`
			IP   string `json:"virtual_ip,omitempty"`
			Auth bool   `json:"enable_auth,omitempty"`
		}{}
	case "rgw":
		return &struct {
			Port int  `json:"rgw_frontend_port,omitempty"`
			SSL  bool `json:"ssl,omitempty"`
		}{}
	case "prometheus":
		return &struct {
			Time string `json:"retention_time,omitempty"`
			Size string `json:"retention_size,omitempty"`
		}{}
	case "grafana":
		return &struct {
			Protocol  string `json:"protocol,omitempty" enum:"https,http"`
			Anonymous bool   `json:"anonymous_access,omitempty"`
		}{}
	case "nfs":
		return &struct {
			Port int `json:"port,omitempty"`
		}{}
	case "nvmeof":
		return &struct {
			Pool  string `json:"pool"`
			Auth  bool   `json:"enable_auth,omitempty"`
			Group string `json:"group,omitempty"`
		}{}
	case "snmp-gateway":
		return &struct {
			Destination string `json:"destination,omitempty"`
			Version     string `json:"snmp_version,omitempty"`
		}{}
	}
	return nil
}

func publicOptions(options map[string]any, target any) bool {
	if target == nil {
		return false
	}
	var node yaml.Node
	return node.Encode(options) == nil && (reader{}).readValue(&node, nil, reflect.ValueOf(target).Elem(), "spec", false) == nil
}

func publicService(doc map[string]any, kind string, spec, placement map[string]any) bool {
	for key := range doc {
		switch key {
		case "service_type", "service_id", "service_name", "spec", "placement":
		default:
			return false
		}
	}
	return publicOptions(placement, &cephServicePlacement{}) && publicOptions(spec, publicServiceOptions(kind))
}
