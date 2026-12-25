package build

import (
	"cmp"
	"context"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/build/probe"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// This file is about what others run: how the controller gets there, and whether the declared service answers.

// proxy is that of the controller. What a kubeconfig names belongs to the platform and is reached without it, also when
// no input declares the cluster any more (NETWORKS-44).
func (b *Builder) proxy() call.Proxy {
	p := b.Calls.Proxy
	if p == (call.Proxy{}) {
		return p
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(b.ring)) {
		if login := b.ring[name].Parts["kubeconfig"]; login != nil {
			if cluster, err := kube.Connect(login); err == nil {
				p.Exceptions = strings.TrimPrefix(p.Exceptions+","+cluster.Host(), ",")
			}
		}
	}
	return p
}

// opened says whether the way to an address goes through a proxy that opens TLS (TRUST-58).
func (b *Builder) opened(address string) bool {
	to, err := url.Parse(address)
	if err != nil || len(b.Authority) == 0 {
		return false
	}
	way, err := b.proxy().For(to)
	return err == nil && way != nil
}

// outside looks at each service of others that the units use (SERVICES-76). refused says that one gave a wrong answer.
// One that gives none is only a note, because the machines can stand in another network than the controller (SERVICES-77).
func (b *Builder) outside(ctx context.Context, w *Work) (found fail.List, refused bool) {
	used := w.used("DNSServer", "LDAPServer", "NTPServer", "OIDCProvider", "Proxy", "Registry")
	answers := make([]error, len(used))
	_ = parallel.Each(ctx, len(used), func(ctx context.Context, i int) error {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		answers[i] = b.answer(ctx, w.source.model, used[i])
		return nil
	})
	for i, err := range answers {
		if err == nil {
			continue
		}
		code := "services.no-answer"
		if probe.Wrong(err) {
			code, refused = "services.wrong", true
		}
		found = append(found, used[i].Wrong("spec", code, "%s", strings.ReplaceAll(fail.All(err)[0].Message, "\n", "; ")))
	}
	return found, refused
}

// answer looks at one service.
func (b *Builder) answer(ctx context.Context, m *input.Model, o *input.Object) error {
	trust := b.value(keyring.Name(o.Text("spec.trustBundleRef"))).Parts["ca.crt"]
	if trust == nil && o.Text("spec.trustBundleRef") != "" {
		return nil // this command makes the value only later
	}
	switch o.Kind.Name {
	case "DNSServer":
		if machines := m.Objects("Machine"); len(machines) > 0 {
			return probe.DNSServer(ctx, net.JoinHostPort(o.Text("spec.address"), "53"), m.HostName(machines[0]))
		}
		return nil
	case "NTPServer":
		return probe.NTPServer(ctx, net.JoinHostPort(o.Text("spec.address"), "123"))
	case "LDAPServer":
		urls, _ := o.Get("spec.urls").([]any)
		return probe.LDAPServer(ctx, probe.Authorities(trust, nil), urls)
	case "Proxy":
		return probe.ProxyServer(ctx, probe.Client(call.Proxy{}, probe.Authorities(trust, nil)), o.Text("spec.httpProxy"), o.Text("spec.httpsProxy"))
	}
	address, opener := cmp.Or(o.Text("spec.url"), o.Text("spec.issuerURL")), []byte(nil)
	if b.opened(address) {
		opener = b.Authority
	}
	speaks := probe.Client(b.proxy(), probe.Authorities(trust, opener))
	if o.Kind.Name == "OIDCProvider" {
		return probe.OIDCProvider(ctx, speaks, address)
	}
	return probe.Registry(ctx, speaks, address, b.value(keyring.Name(o.Text("spec.credentialsRef"))))
}
