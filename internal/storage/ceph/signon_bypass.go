package ceph

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

type signOnListener struct {
	service string
	port    int64
	label   string
}

var signOnBypassListeners = []signOnListener{
	{service: "mgr", port: 8443, label: "the MGR dashboard"},
	{service: "mgr", port: 9283, label: "the prometheus manager module"},
	{service: "prometheus", port: 9095, label: "Prometheus"},
	{service: "alertmanager", port: 9093, label: "Alertmanager"},
	{service: "grafana", port: 3000, label: "Grafana"},
}

func signOnBypass(cluster api.Object) (map[string][]string, error) {
	served := map[string][]string{}
	for _, listener := range signOnBypassListeners {
		for _, svc := range cluster.Spec().Get("services").Items() {
			if svc.Get("service_type").Text() != listener.service {
				continue
			}
			port := listener.port
			if declared, ok := svc.Get("spec", "port").Int64(); ok && listener.service != "mgr" {
				port = declared
			}
			names, issues := cephcluster.ResolveServicePlacement(cluster, svc)
			if len(issues) != 0 {
				return nil, failure("api.invariant", "native service placement could not be resolved", "correct the service placement")
			}
			entry := strconv.FormatInt(port, 10) + " (" + listener.label + ")"
			for _, node := range cluster.Spec().Get("topology", "nodes").Items() {
				name := node.Get("machineRef").Text()
				if name != "" && slices.Contains(names, node.Get("name").Text()) && !slices.Contains(served[name], entry) {
					served[name] = append(served[name], entry)
				}
			}
		}
	}
	return served, nil
}

func signOnExposure(catalog api.Catalog, cluster api.Object, object, contextName string) ([]diagnostics.Diagnostic, error) {
	served, err := signOnBypass(cluster)
	if err != nil {
		return nil, err
	}
	machines := slices.Sorted(maps.Keys(served))
	unmanaged := []string{}
	for _, name := range machines {
		if !machine.ManagesFirewall(catalog, name) {
			unmanaged = append(unmanaged, "Machine/"+name)
		}
	}
	if len(unmanaged) != 0 {
		return nil, cephSignOnFirewallUnmanaged.Fail("CephSignOn "+object+" of CephCluster "+cluster.Name()+" would let any client that reaches "+strings.Join(unmanaged, ", ")+
			" use the dashboard as its admin or the monitoring services without signing in (an upstream defect), and the operator manages the firewall of each, so Bootwright cannot later restrict who reaches them",
			"set customizations.security.firewall.enabled: true in the install profile of each installed Machine of "+strings.Join(unmanaged, ", ")+
				", set spec.firewall.management: managed on each provided one, or remove CephSignOn "+object)
	}
	warnings := make([]diagnostics.Diagnostic, 0, len(machines))
	for _, name := range machines {
		warnings = append(warnings, diagnostics.Diagnostic{Severity: "warning", Code: cephSignOnBypassOpen.Code,
			Message: "while CephSignOn " + object + " is on, Machine/" + name + " serves ports " + strings.Join(served[name], ", ") +
				" to every client in its firewall zone without sign-on: the dashboard takes a forged token as its admin (an upstream defect) and the other logins are off; Bootwright restricts none of these ports yet",
			Remediation: "bootwright cluster sign-on suspend --context " + contextName + " --name " + cluster.Name() + " closes the bypass on an applied cluster, at the cost of single sign-on"})
	}
	return warnings, nil
}
