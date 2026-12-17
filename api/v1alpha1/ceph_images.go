package v1alpha1

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

// CephVendorRegistry is the registry that hosts the vendor's default
// auxiliary images, which cephadm pulls when a cluster declares none.
const CephVendorRegistry = "cp.icr.io"

// CephAuxiliaryNames are cephadm's container_image_<name> settings.
var CephAuxiliaryNames = []string{
	"alertmanager", "alloy", "grafana", "haproxy", "keepalived", "loki", "nginx", "node_exporter",
	"nvmeof", "oauth2_proxy", "prometheus", "promtail", "samba", "samba_metrics", "snmp_gateway",
}

// auxiliaryOf lists the images that the daemons of a service type run.
func auxiliaryOf(svc cephService) []string {
	switch svc.kind {
	case "alertmanager", "alloy", "grafana", "loki", "nvmeof", "prometheus", "promtail":
		return []string{svc.kind}
	case "ingress":
		if svc.config["keepalive_only"] == true {
			return []string{"keepalived"}
		}
		return []string{"haproxy", "keepalived"}
	case "mgmt-gateway":
		return []string{"nginx"}
	case "node-exporter":
		return []string{"node_exporter"}
	case "snmp-gateway":
		return []string{"snmp_gateway"}
	}
	return nil
}

// A vendor default can be pulled only when the cluster pulls straight from
// the vendor registry: no mirror, a policy that may contact the source and a
// canonical external Registry at the vendor's host.
func (g *cephValidation) pullsFromVendor(src ImageSource) bool {
	if src.SourcePolicy == "NeverContactSource" || len(src.Mirrors) > 0 {
		return false
	}
	registry, ok := lookup[RegistrySpec](g.index, Registry, src.RegistryRef)
	if !ok {
		return true
	}
	if registry.External == nil {
		return false
	}
	u, err := url.Parse(registry.External.URL)
	return err == nil && strings.EqualFold(u.Hostname(), CephVendorRegistry)
}

// An image is needed by a declared service, by an SMB resource or by the
// dashboard sign-on. The value says whether a vendor default can stand in.
func (g *cephValidation) auxiliaryNeeds(name string, c *cephInventory) (needed map[string]bool, admitted map[string]bool) {
	needed, admitted = map[string]bool{}, map[string]bool{}
	for _, svc := range c.services {
		for _, image := range auxiliaryOf(svc) {
			needed[image] = false
		}
		if svc.kind == "mgmt-gateway" {
			admitted["oauth2_proxy"] = true
		}
	}
	if c.spec.Access.Dashboard.OIDC != nil {
		needed["oauth2_proxy"] = false
	}
	for _, o := range g.index {
		if smb, ok := o.Spec.(*CephSMBResourceSpec); ok && smb.ClusterRef == name {
			needed["samba"], needed["samba_metrics"] = true, true
		}
	}
	return needed, admitted
}

func (g *cephValidation) auxiliaryImages(name string, c *cephInventory) error {
	needed, admitted := g.auxiliaryNeeds(name, c)
	declared := c.spec.AuxiliaryImages
	for _, image := range slices.Sorted(maps.Keys(declared)) {
		if _, ok := needed[image]; !ok && !admitted[image] {
			return fmt.Errorf("spec.auxiliaryImages.%s is declared but no service, SMB resource or sign-on of the cluster needs it", image)
		}
	}
	direct := g.pullsFromVendor(c.spec.Sources.Images)
	for _, image := range slices.Sorted(maps.Keys(needed)) {
		if _, ok := declared[image]; ok || direct && !needed[image] {
			continue
		}
		return fmt.Errorf("spec.auxiliaryImages.%s is required: a service, SMB resource or sign-on of the cluster needs it, and a vendor default cannot be pulled", image)
	}
	return nil
}
