package providers

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type nativeUnit struct {
	request  object
	bindings map[string]secretLeaf
	output   string
}
type secretLeaf struct{ ref, part string }

func (l cephLayout) unit(action string, body object) nativeUnit {
	req := maps.Clone(l.core)
	member := action
	switch action {
	case "object-user":
		member = "objectUser"
	case "object-bucket":
		member = "objectBucket"
	}
	req["action"], req[member] = action, body
	return nativeUnit{request: req, bindings: map[string]secretLeaf{}}
}

func (u nativeUnit) bind(service, path, ref, part, variable string) {
	body := u.request[textField(u.request, "action")].(object)
	held, _ := body["bindings"].([]object)
	body["bindings"] = append(held, object{"serviceRef": service, "path": path, "secretRef": ref})
	u.bindings[variable] = secretLeaf{ref, part}
}

func (d storage) gateway(l cephLayout, name string, s *api.CephObjectGatewaySpec) (nativeUnit, error) {
	doc := maps.Clone(l.docs[s.ServiceRef])
	if doc == nil {
		return nativeUnit{}, unverifiedCeph
	}
	spec, _ := doc["spec"].(object)
	spec = maps.Clone(spec)
	if spec == nil {
		spec = object{}
	}
	spec["rgw_realm"], spec["rgw_zonegroup"], spec["rgw_zone"] = s.Realm, s.ZoneGroup, s.Zone
	doc["spec"] = spec
	docs := []object{doc}
	frontends := l.rgwIngress(s.ServiceRef)
	for _, name := range frontends {
		docs = append(docs, l.docs[name])
	}
	g := object{"name": name, "realm": s.Realm, "zoneGroup": s.ZoneGroup, "zone": s.Zone, "documents": docs, "endpoint": "", "bindings": []object{}}
	if len(docs) > 1 || s.Endpoint != nil || spec["ssl"] == true {
		g["endpoint"] = d.endpointName(name, s)
	}
	pools := api.CephGatewayPools{}
	if s.Pools != nil {
		pools = *s.Pools
	}
	zone := s.Zone + ".rgw."
	names := []string{zone + "control", zone + "dedup", zone + "log", zone + "meta", zone + "otp"}
	for field, item := range map[string][2]string{"dataPool": {pools.DataPoolRef, "data"}, "indexPool": {pools.IndexPoolRef, "index"}, "dataExtraPool": {pools.DataExtraPoolRef, "non-ec"}} {
		pool := zone + "buckets." + item[1]
		if item[0] != "" {
			p, ok := d.index["CephPool/"+item[0]].Spec.(*api.CephPoolSpec)
			if !ok || p.ClusterRef != d.cluster || p.Role != "rgw" {
				return nativeUnit{}, unverifiedCeph
			}
			pool = cmp.Or(p.NativeName, item[0])
		}
		names = append(names, pool)
		g[field] = pool
	}
	slices.Sort(names)
	g["zonePools"] = slices.Compact(names)
	u := l.unit("gateway", g)
	cluster := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	for _, b := range cluster.Orchestration.ServiceSecrets {
		if b.ServiceRef != s.ServiceRef && !slices.Contains(frontends, b.ServiceRef) {
			continue
		}
		variable := map[string]string{"/spec/ssl_cert": "gatewayCertificate", "/spec/ssl_key": "gatewayKey"}[b.Path]
		if variable == "" || u.bindings[variable].ref != "" && u.bindings[variable].ref != b.SecretRef {
			return u, unverifiedCeph
		}
		u.bind(b.ServiceRef, b.Path, b.SecretRef, b.Part, variable)
		if variable == "gatewayCertificate" {
			u.bindings["gatewayCA"] = secretLeaf{b.SecretRef, "ca.crt"}
		}
	}
	slices.SortFunc(g["bindings"].([]object), func(a, b object) int {
		return cmp.Or(strings.Compare(textField(a, "serviceRef"), textField(b, "serviceRef")), strings.Compare(textField(a, "path"), textField(b, "path")))
	})
	if a := s.Authentication; a != nil {
		auth, config := object{}, object{}
		if v := a.LDAP; v != nil {
			server, ok := d.index["LDAPServer/"+v.ServerRef].Spec.(*api.LDAPServerSpec)
			if !ok {
				return u, unverifiedCeph
			}
			ldap := object{"server": v.ServerRef, "bindSecretRef": v.BindPasswordRef}
			auth["ldap"] = ldap
			config["rgw_s3_auth_use_ldap"] = "true"
			config["rgw_ldap_binddn"] = v.BindDN
			config["rgw_ldap_dnattr"] = v.Users.NameAttribute
			config["rgw_ldap_searchdn"] = v.Users.BaseDN
			if v.Users.Filter != "" {
				config["rgw_ldap_searchfilter"] = "(&" + v.Users.Filter + "(" + v.Users.NameAttribute + "=@USERNAME@))"
			}
			config["rgw_ldap_uri"] = strings.Join(server.URLs, " ")
			config["rgw_ldap_secret"] = "/etc/bootwright/rgw-ldap-bind"
			ca := "/etc/pki/tls/certs/ca-bundle.crt"
			if server.TrustBundleRef != "" {
				ca = "/etc/bootwright/rgw-ldap-ca.pem"
			}
			files := []object{{"mount_path": config["rgw_ldap_secret"]}, {"mount_path": "/etc/openldap/ldap.conf", "content": "TLS_CACERT " + ca + "\nTLS_REQCERT demand\nNETWORK_TIMEOUT 3\nTIMEOUT 3\n"}}
			u.bindings["rgwLDAPBindPassword"] = secretLeaf{v.BindPasswordRef, "token"}
			if server.TrustBundleRef != "" {
				ldap["trustSecretRef"] = server.TrustBundleRef
				files = append(files, object{"mount_path": ca})
				u.bindings["rgwLDAPCABundle"] = secretLeaf{server.TrustBundleRef, "ca.crt"}
			}
			doc["custom_configs"] = files
		}
		if v := a.STS; v != nil {
			auth["sts"] = object{"keySecretRef": v.KeyRef}
			config["rgw_s3_auth_use_sts"] = "true"
			u.bindings["rgwSTSKey"] = secretLeaf{v.KeyRef, "token"}
		}
		g["authentication"], spec["config"] = auth, config
	}
	return u, nil
}

func (d storage) units(l cephLayout, certSHA string) ([]nativeUnit, error) {
	c := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec)
	units := d.settings(l)
	var monitor []object
	var upstream []string
	for _, name := range slices.Sorted(maps.Keys(l.delegated)) {
		switch name {
		case "prometheus", "alertmanager", "grafana":
			upstream = append(upstream, name)
			fallthrough
		case "node-exporter", "ceph-exporter", "loki", "promtail", "alloy", "snmp-gateway":
			monitor = append(monitor, l.docs[name])
		case "mgmt-gateway", "ingress.mgmt-gateway", "oauth2-proxy":
		case "crash", "rbd-mirror":
			units = append(units, l.unit("service", object{"type": name, "id": "", "documents": []object{l.docs[name]}}))
		default:
			if id, ok := strings.CutPrefix(name, "nfs."); ok {
				docs := []object{l.docs[name]}
				if ingress := l.docs["ingress."+name]; ingress != nil {
					docs = append([]object{ingress}, docs...)
				}
				units = append(units, l.unit("service", object{"type": "nfs", "id": id, "documents": docs}))
				continue
			}
			if strings.HasPrefix(name, "ingress.nfs.") && l.docs[strings.TrimPrefix(name, "ingress.")] != nil {
				continue
			}
			if strings.HasPrefix(name, "nvmeof.") {
				// Gateway installation needs its pool. It runs with the subsystem.
				found := false
				for _, o := range d.index {
					if sub, ok := o.Spec.(*api.CephNVMeoFSubsystemSpec); ok && sub.ClusterRef == d.cluster && sub.ServiceRef == name {
						found = true
						break
					}
				}
				if !found {
					return nil, unverifiedCeph
				}
				continue
			}
			if strings.HasPrefix(name, "ingress.") && strings.HasPrefix(textField(l.docs[name], "spec.backend_service"), "rgw.") {
				continue
			}
			if !strings.HasPrefix(name, "rgw.") {
				return nil, unverifiedCeph
			}
		}
	}
	if len(monitor) > 0 {
		u := l.unit("service", object{"type": "monitoring", "id": "", "documents": monitor})
		if l.docs["prometheus"] != nil {
			ingress := object{}
			for name := range l.delegated {
				if strings.HasPrefix(name, "ingress.") {
					ingress[name] = "http"
					if pathValue(l.docs[name], "spec.keepalive_only") == true {
						ingress[name] = "drop"
					}
				}
			}
			u.request["service"].(object)["scrapeIngress"] = ingress
		}
		if l.docs["grafana"] != nil {
			u.bind("grafana", "/spec/initial_admin_password", c.Access.GrafanaRef, "token", "grafanaAdminPassword")
		}
		units = append(units, u)
	}
	gateway := l.docs["mgmt-gateway"]
	if gateway == nil {
		if c.Access.Dashboard.OIDC != nil {
			return nil, unverifiedCeph
		}
		return units, nil
	}
	docs := []object{gateway}
	body := object{"type": "mgmt-gateway", "id": "", "monitoring": upstream}
	if ingress := l.docs["ingress.mgmt-gateway"]; ingress != nil {
		docs = append([]object{ingress}, docs...)
		body["ingressPorts"] = []int{29443}
	}
	body["documents"] = docs
	u := l.unit("service", body)
	if slices.Contains(upstream, "prometheus") || slices.Contains(upstream, "alertmanager") {
		u.output = "monitoring"
	}
	for _, b := range c.Orchestration.ServiceSecrets {
		if b.ServiceRef != "mgmt-gateway" {
			continue
		}
		variable := map[string]string{"/spec/ssl_cert": "mgmtGatewayCertificate", "/spec/ssl_key": "mgmtGatewayKey"}[b.Path]
		if variable == "" {
			return nil, unverifiedCeph
		}
		u.bind(b.ServiceRef, b.Path, b.SecretRef, b.Part, variable)
	}
	units = append(units, u)
	if oidc := c.Access.Dashboard.OIDC; oidc != nil {
		provider, ok := d.index["OIDCProvider/"+oidc.ProviderRef].Spec.(*api.OIDCProviderSpec)
		if !ok {
			return nil, unverifiedCeph
		}
		settings := object{"provider_display_name": oidc.ProviderRef}
		if options := oidc.ServiceSpec; options != nil {
			if options.ProviderDisplayName != "" {
				settings["provider_display_name"] = options.ProviderDisplayName
			}
			if options.RedirectURL != "" {
				settings["redirect_url"] = options.RedirectURL
			}
			if options.AllowlistDomains != nil {
				settings["allowlist_domains"] = slices.Clone(options.AllowlistDomains)
			}
		}
		settings["client_id"], settings["oidc_issuer_url"] = oidc.ClientID, provider.IssuerURL
		hosts := l.delegated["mgmt-gateway"]
		target := object{"hosts": hosts, "count": len(hosts), "port": pathValue(gateway, "spec.port"), "certificateSHA256": certSHA, "grafana": l.docs["grafana"] != nil}
		if ip := textField(gateway, "spec.virtual_ip"); ip != "" {
			target["virtualIP"] = ip
		}
		if redirect := textField(settings, "redirect_url"); redirect != "" {
			uri, err := url.Parse(redirect)
			if err != nil || uri.Hostname() == "" || uri.Scheme != "https" {
				return nil, unverifiedCeph
			}
			body["endpoint"], target["endpoint"] = uri.Hostname(), uri.Hostname()
		}
		doc := object{"service_type": "oauth2-proxy", "spec": settings, "placement": gateway["placement"]}
		auth := l.unit("service", object{"type": "oauth2-proxy", "id": "", "signOn": target, "documents": []object{doc}})
		if provider.TrustBundleRef != "" {
			doc["custom_configs"] = []object{{"mount_path": "/etc/pki/tls/certs/oauth2-proxy-idp-ca.pem"}}
			auth.bind("oauth2-proxy", "/custom_configs/0/content", provider.TrustBundleRef, "ca.crt", "oauth2ProxyCABundle")
		}
		auth.bind("oauth2-proxy", "/spec/client_secret", oidc.ClientSecretRef, "token", "oauth2ProxyClientSecret")
		auth.bind("oauth2-proxy", "/spec/cookie_secret", oidc.CookieSecretRef, "token", "oauth2ProxyCookieSecret")
		units = append(units, auth)
	}
	return units, nil
}
