package providers

import (
	"encoding/json"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// The listener is the one ingress of the gateway's rgw service, else the
// service itself, as the access facts read it.
func gatewayFacts(name string, g *api.CephObjectGatewaySpec, cluster *api.CephClusterSpec, domain string) (map[string]any, error) {
	l := cephLayout{docs: map[string]object{}}
	for _, raw := range cluster.Orchestration.Services {
		data, err := json.Marshal(raw)
		var doc object
		if err != nil || json.Unmarshal(data, &doc) != nil {
			return nil, unverifiedCeph
		}
		ref := textField(doc, "service_type")
		if id := textField(doc, "service_id"); id != "" {
			ref += "." + id
		}
		l.docs[ref] = doc
	}
	service, field := g.ServiceRef, "spec.rgw_frontend_port"
	fronts := l.rgwIngress(g.ServiceRef)
	if l.docs[g.ServiceRef] == nil || len(fronts) > 1 {
		return nil, unverifiedCeph
	}
	if len(fronts) == 1 {
		service, field = fronts[0], "spec.frontend_port"
	}
	tls := pathValue(l.docs[service], "spec.ssl") == true
	port := accessPort(pathValue(l.docs[service], field))
	if port == 0 {
		port = 80
		if tls {
			port = 443
		}
	}
	return map[string]any{
		"name":      name,
		"cluster":   g.ClusterRef,
		"endpoint":  g.EndpointName(name, domain),
		"port":      port,
		"tls":       tls,
		"realm":     g.Realm,
		"zoneGroup": g.ZoneGroup,
		"zone":      g.Zone,
	}, nil
}
