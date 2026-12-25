package cli

import (
	"net/url"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// egress gives the proxy of the controller, with its login, and the authority of a proxy that opens TLS.
func egress(m *input.Model, ring keyring.Ring) (call.Proxy, []byte, error) {
	profile := ownProfile(m)
	if profile == nil {
		return call.Proxy{}, nil, nil
	}
	proxy := m.Object("Proxy", profile.Text("spec.proxyRef"))
	var missing fail.List
	parts := func(path string) map[string][]byte {
		name := proxy.Text(path)
		if found := ring[keyring.Name(name)].Parts; name == "" || found != nil {
			return found
		}
		e := proxy.Wrong(path, "secrets.value-missing", "the proxy of the controller needs the value of the Secret %s", name)
		e.Next = "Run `bootwright secret set --name " + name + "`."
		missing = append(missing, e)
		return nil
	}
	login, authority := parts("spec.credentialsRef"), parts("spec.trustBundleRef")["ca.crt"]
	address := func(path string) string {
		u, err := url.Parse(proxy.Text(path))
		if err != nil || u.Host == "" {
			return ""
		}
		if login != nil {
			u.User = url.UserPassword(string(login["username"]), string(login["password"]))
		}
		return u.String()
	}
	return call.Proxy{HTTP: address("spec.httpProxy"), HTTPS: address("spec.httpsProxy"), Exceptions: strings.Join(direct(m, profile), ",")},
		authority, missing.Err()
}

// ownProfile gives the EgressProfile of the controller, or nil.
func ownProfile(m *input.Model) (profile *input.Object) {
	for _, machine := range m.Objects("Machine") {
		if machine.Get("spec.access.local") != nil {
			profile = m.Object("EgressProfile", machine.Text("spec.egressProfileRef"))
		}
	}
	return profile
}

// direct names what is reached without the proxy: what the profile says, and the platform itself (NETWORKS-44).
func direct(m *input.Model, profile *input.Object) []string {
	if profile == nil {
		return nil
	}
	var hosts []string
	entries := func(o *input.Object, path string) (all []map[string]any) {
		list, _ := o.Get(path).([]any)
		for _, one := range list {
			if entry, ok := one.(map[string]any); ok {
				all = append(all, entry)
			}
		}
		return all
	}
	declared, _ := profile.Get("spec.noProxy").([]any)
	for _, one := range declared {
		text, _ := one.(string)
		hosts = append(hosts, text)
	}
	for _, machine := range m.Objects("Machine") {
		hosts = append(hosts, m.HostName(machine))
		for _, entry := range append(entries(machine, "spec.network.contacts"), entries(machine, "spec.network.addresses")...) {
			text, _ := entry["address"].(string)
			hosts = append(hosts, text)
		}
	}
	for _, host := range m.Objects("BareMetalHost") {
		if u, err := url.Parse(host.Text("spec.bmc.address")); err == nil {
			hosts = append(hosts, u.Hostname())
		}
	}
	for _, cluster := range m.Objects("KubernetesCluster") {
		hosts = append(hosts, "."+m.Domain(cluster), cluster.Text("spec.endpoints.api.address"), cluster.Text("spec.endpoints.ingress.address"))
	}
	slices.Sort(hosts)
	return slices.DeleteFunc(slices.Compact(hosts), func(host string) bool { return host == "" })
}
