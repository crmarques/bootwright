package providers

import (
	"bytes"
	"encoding/base64"
	"net/netip"
	"net/url"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/runner"
)

// Select from the declared destination. Resolving a hostname here would
// let a DNS reply change the route between review and a later pull.
func directDestination(host string, entries []string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	ip, ipErr := netip.ParseAddr(host)
	for _, entry := range entries {
		if entry == "*" {
			return true
		}
		entry = api.NoProxyEntry(entry)
		if network, err := netip.ParsePrefix(entry); err == nil {
			if ipErr == nil && network.Contains(ip) {
				return true
			}
			continue
		}
		if ipErr == nil {
			if addr, err := netip.ParseAddr(entry); err == nil && addr == ip {
				return true
			}
			continue
		}
		entry = strings.ToLower(strings.TrimSuffix(entry, "."))
		if entry == host || strings.HasPrefix(entry, ".") && strings.HasSuffix(host, entry) {
			return true
		}
	}
	return false
}

// The image and Call Home clients accept a credential-free HTTP CONNECT endpoint.
// Never silently switch to direct traffic for an unsupported proxy.
func (p *runtime) imageProxy(ref, destination string) (string, error) {
	if ref == "" {
		return "", nil
	}
	target, err := url.Parse(destination)
	profile, ok := p.index["EgressProfile/"+ref].Spec.(*api.EgressProfileSpec)
	if !ok || err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil {
		return "", missingSource
	}
	if directDestination(target.Hostname(), profile.NoProxy) {
		return "", nil
	}
	cfg, _, ca, err := p.proxy(ref)
	if err != nil || ca != "" {
		return "", missingSource
	}
	proxy := textField(cfg, "httpsProxy")
	endpoint, err := url.Parse(proxy)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.Path != "" && endpoint.Path != "/" || strings.ContainsAny(proxy, "%\\") {
		return "", missingSource
	}
	return "http://" + endpoint.Host, nil
}
func (p *runtime) cephRegistry(spec *api.CephClusterSpec, location api.PullLocation) (runner.RegistryLogin, error) {
	login, err := p.registry(location)
	if err != nil {
		return login, err
	}
	login.Proxy, err = p.imageProxy(spec.Networking.EgressProfileRef, "https://"+location.Repository)
	return login, err
}

// Package acquisition opens two independently verified TLS connections.
// Only public references enter the request and its digest. The host
// receives the proxy authorization through its private package channel.
func (p *runtime) packageProxy(ref, destination string, packs object, private map[string][]byte) error {
	packs["repositoryProxy"] = ""
	if ref == "" {
		return nil
	}
	profile, ok := p.index["EgressProfile/"+ref].Spec.(*api.EgressProfileSpec)
	origin, err := url.Parse(destination)
	if !ok || err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil {
		return missingSource
	}
	if directDestination(origin.Hostname(), profile.NoProxy) {
		return nil
	}
	spec, ok := p.index["Proxy/"+profile.ProxyRef].Spec.(*api.ProxySpec)
	if !ok {
		return missingSource
	}
	if ext := spec.External; ext != nil && strings.HasPrefix(ext.HTTPSProxy, "https://") {
		endpoint, err := url.Parse(ext.HTTPSProxy)
		if err != nil || endpoint.Hostname() == "" || endpoint.Port() == "" || endpoint.User != nil || ext.HTTPSProxy != "https://"+endpoint.Host || strings.ContainsAny(endpoint.Host, "%\\") {
			return missingSource
		}
		packs["repositoryProxy"] = ext.HTTPSProxy
		if tls := ext.TLS; tls != nil {
			if tls.Verification == "unverified" {
				return missingSource
			}
			if tls.TrustBundleRef != "" {
				ca, err := p.secret(tls.TrustBundleRef)
				if err != nil {
					return err
				}
				if len(ca["ca.crt"]) == 0 {
					return missingSource
				}
				packs["repositoryProxyTrustBundleRef"] = tls.TrustBundleRef
				private["packageProxyCA"] = ca["ca.crt"]
			}
		}
		if ext.CredentialsRef != "" {
			login, err := p.secret(ext.CredentialsRef)
			if err != nil {
				return err
			}
			user, password := login["username"], login["password"]
			if len(user) == 0 || len(password) == 0 || len(user)+len(password) > 4096 || bytes.ContainsAny(user, ":\n\r\x00") || bytes.ContainsAny(password, "\n\r\x00") {
				return missingSource
			}
			auth := bytes.Join([][]byte{user, password}, []byte(":"))
			defer clear(auth)
			packs["repositoryProxyCredentialsRef"] = ext.CredentialsRef
			private["packageProxyAuth"] = base64.StdEncoding.AppendEncode(nil, auth)
		}
		return nil
	}
	proxy, err := p.imageProxy(ref, destination)
	if err != nil {
		return err
	}
	packs["repositoryProxy"] = proxy
	return nil
}

func (p *runtime) cephRoutes(core, packs object, ref string, private map[string][]byte) error {
	if err := p.packageProxy(ref, textField(core, "packageRepository"), packs, private); err != nil {
		return err
	}
	if core["callHome"] == "enabled" {
		route, err := p.imageProxy(ref, currentCephDistribution().CallHomeEndpoint)
		if err != nil {
			return err
		}
		if route != "" {
			core["callHomeProxy"] = route
		}
	}
	return nil
}
