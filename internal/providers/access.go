package providers

import (
	"net"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

func accessStatus(reachable any) string {
	if reachable == true {
		return "reachable"
	}
	return "unreachable"
}

func accessPort(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// A zero port leaves the scheme's own port out of the URL.
func accessURL(scheme, host string, port int) string {
	switch {
	case port > 0:
		host = net.JoinHostPort(host, strconv.Itoa(port))
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	return scheme + "://" + host + "/"
}

func (l cephLayout) bootstrapMachine() string {
	for _, host := range l.core["hosts"].([]object) {
		if host["name"] == l.core["bootstrap"] {
			return textField(host, "machine")
		}
	}
	return ""
}

func serviceURLs(scheme string, hosts []string, vip string, port int) []string {
	if vip != "" {
		address, _, _ := strings.Cut(vip, "/")
		return []string{accessURL(scheme, address, port)}
	}
	var out []string
	for _, host := range hosts {
		out = append(out, accessURL(scheme, host, port))
	}
	return out
}

func (d cephInstall) clusterAccess(l cephLayout, live, gateway object) []engine.Access {
	spec, _ := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	if spec == nil {
		return nil
	}
	var out []engine.Access
	if url := textField(live, "dashboard.url"); url != "" {
		out = append(out, engine.Access{Name: "dashboard", Value: url, Detail: accessStatus(pathValue(live, "dashboard.reachable")), Fingerprint: textField(live, "dashboard.certificateSHA256"), Secret: spec.Access.Dashboard.AdminRef})
	}
	var monitors []engine.Access
	addresses, _ := live["monAddrs"].([]any)
	for _, item := range addresses {
		m, _ := item.(object)
		monitors = append(monitors, engine.Access{Name: "monitor", Value: textField(m, "address"), Detail: textField(m, "host")})
	}
	slices.SortFunc(monitors, func(a, b engine.Access) int { return strings.Compare(a.Detail, b.Detail) })
	out = append(out, monitors...)
	if node, fsid := l.bootstrapMachine(), textField(l.core, "fsid"); node != "" && fsid != "" {
		root := "/var/lib/bootwright/ceph/" + fsid
		out = append(out, engine.Access{Name: "adminCommand", Value: "bootwright cluster exec --name " + d.cluster + " --node " + node + " -- sudo -n ceph --conf " + root + "/ceph.conf --keyring " + root + "/ceph.client.admin.keyring"})
	}
	if doc := l.docs["mgmt-gateway"]; doc != nil && gateway != nil {
		for _, value := range serviceURLs("https", l.delegated["mgmt-gateway"], textField(doc, "spec.virtual_ip"), accessPort(pathValue(doc, "spec.port"))) {
			out = append(out, engine.Access{Name: "monitoring", Value: value, Detail: accessStatus(pathValue(gateway, "endpoint.reachable")), Fingerprint: textField(gateway, "endpoint.certificateSHA256"), Secret: spec.Access.MonitoringRef})
		}
	}
	return out
}

func (l cephLayout) gatewayAccess(backend, endpoint string, live object) []engine.Access {
	service, field := backend, "spec.rgw_frontend_port"
	fronts := l.rgwIngress(backend)
	if len(fronts) == 1 {
		service, field = fronts[0], "spec.frontend_port"
	}
	scheme, fallback := "http", 80
	if pathValue(l.docs[service], "spec.ssl") == true {
		scheme, fallback = "https", 443
	}
	port := accessPort(pathValue(l.docs[service], field))
	if port == fallback {
		port = 0
	}
	var urls []string
	if endpoint != "" {
		urls = []string{accessURL(scheme, endpoint, port)}
	} else if len(fronts) == 1 {
		urls = serviceURLs(scheme, nil, textField(l.docs[fronts[0]], "spec.virtual_ip"), port)
	} else {
		urls = serviceURLs(scheme, l.delegated[backend], "", port)
	}
	var out []engine.Access
	for _, value := range urls {
		out = append(out, engine.Access{Name: "objectGateway", Value: value, Detail: accessStatus(pathValue(live, "endpoint.reachable")), Fingerprint: textField(live, "endpoint.certificateSHA256")})
	}
	return out
}

func (l cephLayout) nfsAccess(service string) []engine.Access {
	doc := l.docs[service]
	if doc == nil {
		return nil
	}
	port := accessPort(pathValue(doc, "spec.port"))
	vip, hosts := textField(doc, "spec.virtual_ip"), l.delegated[service]
	if ingress := l.docs["ingress."+service]; ingress != nil {
		vip, hosts = textField(ingress, "spec.virtual_ip"), nil
		if pathValue(ingress, "spec.keepalive_only") != true {
			port = accessPort(pathValue(ingress, "spec.frontend_port"))
		}
	}
	if port == 0 {
		port = 2049
	}
	var out []engine.Access
	for _, value := range serviceURLs("nfs", hosts, vip, port) {
		out = append(out, engine.Access{Name: "nfs", Value: value, Detail: service})
	}
	return out
}
