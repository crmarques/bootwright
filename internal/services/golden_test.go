package services

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"maps"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

// update rewrites testdata/managed.golden instead of comparing it:
// ./scripts/go test ./internal/services -run TestManagedGolden -update
var update = flag.Bool("update", false, "rewrite testdata/managed.golden from the current output")

// recorder answers every play as a ready service and keeps the bytes it was sent.
type recorder struct {
	calls    []string
	answer   string
	listener int
	settings map[string]any
}

func (f *recorder) Local(_ context.Context, bk runner.Book, variables any) ([]byte, error) {
	play := bk.Path
	var digest any
	var request map[string]any
	var fingerprint string
	stable := maps.Clone(variables.(map[string]any))
	for key, value := range stable {
		switch {
		case strings.HasSuffix(key, "_digest"):
			digest = value
		case strings.HasSuffix(key, "_request"):
			request = value.(map[string]any)
		case strings.HasSuffix(key, "_material"):
			// Lent files live under a fresh directory; only their names are stable.
			stable[key] = slices.Sorted(maps.Keys(value.(map[string]string)))
		case strings.HasSuffix(key, "_values"):
			values := maps.Clone(value.(map[string]string))
			if fingerprint = values["fingerprint"]; fingerprint != "" {
				values["fingerprint"] = "<serving certificate>"
			}
			stable[key] = values
		}
	}
	data, err := json.Marshal(stable)
	if err != nil {
		return nil, err
	}
	f.calls = append(f.calls, play+"\t"+string(data))
	var answers []map[string]any
	for _, e := range request["endpoints"].([]endpoint) {
		answers = append(answers, map[string]any{"address": e.Address, "port": request["port"], "answer": f.answer, "fingerprint": fingerprint})
	}
	return json.Marshal(map[string]any{
		"evidence": map[string]any{"request": digest, "postcondition": true, "unit": "active", "container": request["image"], "startedAfterFiles": true, "claimHeld": true, "contentRoot": true, "answers": answers, "firewall": map[string]any{"active": true, "opened": true, "zones": []string{"public"}},
			"listeners": []map[string]any{{"address": "192.0.2.5", "name": "https", "protocol": "https", "port": f.listener, "status": "HTTP/1.1 200 OK", "fingerprint": fingerprint}}},
		"projection": map[string]any{"image": request["image"], "settings": f.settings},
	})
}

func servingCredentials(t *testing.T) Credentials {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("192.0.2.5")},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert := map[string][]byte{
		"tls.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"tls.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}),
	}
	login := map[string][]byte{"username": []byte("reader"), "password": []byte("synthetic")}
	return func(string, string) (map[string][]byte, map[string][]byte, error) { return cert, login, nil }
}

func goldenObjects() []api.Object {
	var m api.MachineSpec
	m.OS.Provided = &struct{}{}
	m.Access = &api.MachineAccess{Local: &struct{}{}}
	m.EgressProfileRef = "egress"
	m.Network = &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.5"}}}
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	artifactPort := 9443
	return []api.Object{
		{Kind: api.Machine, Metadata: api.Metadata{Name: "controller"}, Spec: &m},
		{Kind: api.Network, Metadata: api.Metadata{Name: "lab"}, Spec: &api.NetworkSpec{IPv4: &api.Subnet{CIDR: "192.0.2.0/24"}}},
		{Kind: api.Environment, Metadata: api.Metadata{Name: "lab"}, Spec: &api.EnvironmentSpec{Domains: api.Domains{Base: "example.test"}}},
		{Kind: api.EgressProfile, Metadata: api.Metadata{Name: "egress"}, Spec: &api.EgressProfileSpec{ProxyRef: "egress-proxy", NoProxy: []string{"example.test", ".internal.test"}}},
		{Kind: api.Proxy, Metadata: api.Metadata{Name: "egress-proxy"}, Spec: &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc}}},
		{Kind: api.Secret, Metadata: api.Metadata{Name: "pull"}, Spec: &api.SecretSpec{Type: "usernamePassword"}},
		{Kind: api.Secret, Metadata: api.Metadata{Name: "push"}, Spec: &api.SecretSpec{Type: "usernamePassword"}},
		{Kind: api.Registry, Metadata: api.Metadata{Name: "mirror"}, Spec: &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, PullCredentialsRef: "pull", CredentialsRef: "push"}}},
		{Kind: api.ArtifactServer, Metadata: api.Metadata{Name: "artifacts"}, Spec: &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: svc.Endpoints, Port: &artifactPort}},
	}
}

// TestManagedGolden pins the request digest of each managed-service kind and
// the bytes each service sends to its plays, so a refactor provably moves neither.
func TestManagedGolden(t *testing.T) {
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	tls := api.ServiceTLS{SecretRef: "serving"}
	explicit := func(p int) *int { return &p }
	credentials := servingCredentials(t)
	destinations := []string{".example.test", "192.0.2.5:5000", "192.0.2.5:9443", "mirror.example.test:443"}
	for _, tc := range []struct {
		name     string
		kind     api.Kind
		spec     any
		answer   string
		listener int
		settings map[string]any
	}{
		{"dns", api.DNSServer, &api.DNSServerSpec{Managed: &api.ManagedDNSServer{ManagedService: svc, Forwarders: []string{"192.0.2.2", "192.0.2.1"}}}, "", 0, map[string]any{"forwarders": []string{"192.0.2.1", "192.0.2.2"}, "forwardZones": []any{}}},
		{"dns-zones", api.DNSServer, &api.DNSServerSpec{Managed: &api.ManagedDNSServer{ManagedService: svc, ForwardZones: []api.DNSForwardZone{{Domain: "b.test", Forwarders: []string{"192.0.2.9"}}, {Domain: "a.test", Forwarders: []string{"192.0.2.8"}}}}}, "", 0, map[string]any{"forwarders": []string{}, "forwardZones": []any{}}},
		{"ntp", api.NTPServer, &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: svc, UpstreamSources: []string{"time.example.test", "192.0.2.1", "time.example.test"}}}, "stratum=3", 0, map[string]any{"upstreamSources": []string{"192.0.2.1", "time.example.test"}}},
		{"ntp-bare", api.NTPServer, &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: svc}}, "stratum=03", 0, map[string]any{"upstreamSources": []string{}}},
		{"proxy", api.Proxy, &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc, AllowedDestinations: []string{".example.test", "mirror.example.test:443"}}}, "HTTP/1.1 403 Forbidden", 0, map[string]any{"allowedDestinations": destinations}},
		{"proxy-port", api.Proxy, &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc, Port: explicit(3129)}}, "HTTP/1.0 200 OK", 0, map[string]any{"allowedDestinations": []string{}}},
		{"registry", api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, PullCredentialsRef: "pull", CredentialsRef: "push"}}, "HTTP/1.1 200 OK", 0, map[string]any{"minVersion": ""}},
		{"registry-port", api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, Port: explicit(5443), PullCredentialsRef: "pull", CredentialsRef: "push"}}, "HTTP/1.1 401 Unauthorized", 0, map[string]any{"minVersion": ""}},
		{"registry-anonymous", api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, CredentialsRef: "push"}}, "HTTP/1.1 200 OK", 0, map[string]any{"minVersion": ""}},
		{"registry-tls", api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, TLS: tls, PullCredentialsRef: "pull", CredentialsRef: "push"}}, "HTTP/1.1 200 OK", 0, map[string]any{"minVersion": "TLSv1.2"}},
		{"artifact-server", api.ArtifactServer, &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: svc.Endpoints}, "", 8443, map[string]any{"minVersion": ""}},
		{"artifact-server-tls", api.ArtifactServer, &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: svc.Endpoints, TLS: tls, Port: explicit(9443)}, "", 9443, map[string]any{"minVersion": "TLSv1.2"}},
		{"artifact-server-image", api.ArtifactServer, &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: svc.Endpoints, TLS: tls, Image: "registry.example.test/nginx:1"}, "", 8443, map[string]any{"minVersion": "TLSv1.2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := api.Object{Kind: tc.kind, Metadata: api.Metadata{Name: "service"}, Spec: tc.spec}
			fixture := &recorder{answer: tc.answer, listener: tc.listener, settings: tc.settings}
			d, err := NewManaged(fixture, credentials, "example", "owner", "op", o, append(goldenObjects(), o))
			if err != nil {
				t.Fatal(err)
			}
			if fixture.answer == "" {
				fixture.answer = d.expected
			}
			digest, err := d.Digest()
			if err != nil {
				t.Fatal(err)
			}
			request, err := json.Marshal(d.request)
			if err != nil {
				t.Fatal(err)
			}
			image, proxy, bypass := d.ServiceImage()
			var text strings.Builder
			fmt.Fprintf(&text, "digest\t%s\nrequest\t%s\nimage\t%s\t%s\t%q\nexclusive\t%s\ntrust\t%s\n", digest, request, image, proxy, bypass, d.ExclusiveResource(), d.TrustSource())
			step := plan.Step{Request: digest}
			fresh := engine.Record{Creator: "op", Request: digest, Outcome: "done"}
			observed, err := d.Observe(t.Context(), step, fresh)
			fmt.Fprintf(&text, "observe\t%+v\t%v\n", observed, err)
			fmt.Fprintf(&text, "apply\t%v\n", d.Act(t.Context(), step, fresh))
			retiring := engine.Record{Creator: "op", Request: digest, Outcome: "retiring", Identity: fmt.Sprint(d.request["unit"]) + "@op"}
			destroy := plan.Step{Request: digest, Action: "destroy"}
			observed, err = d.Observe(t.Context(), destroy, retiring)
			fmt.Fprintf(&text, "observe-retiring\t%+v\t%v\n", observed, err)
			fmt.Fprintf(&text, "destroy\t%v\n", d.Remove(t.Context(), destroy, retiring))
			for _, call := range fixture.calls {
				fmt.Fprintf(&text, "call\t%s\n", call)
			}
			compareGolden(t, filepath.Join("testdata", "managed", tc.name+".golden"), text.String())
		})
	}
}

func compareGolden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("managed service output changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
