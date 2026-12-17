package services

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type response struct {
	t            *testing.T
	play, answer string
	settings     map[string]any
	firewall     map[string]any
}

func opened(zones ...string) map[string]any {
	return map[string]any{"active": true, "opened": true, "zones": zones}
}

func (f *response) Local(_ context.Context, bk runner.Book, variables any) ([]byte, error) {
	play := bk.Path
	f.t.Helper()
	if !strings.HasSuffix(play, "/"+f.play+"_observe.yml") {
		f.t.Fatalf("unexpected play %q", play)
	}
	v := variables.(map[string]any)
	r := v["bootwright_managed_service_request"].(map[string]any)
	return json.Marshal(map[string]any{
		"evidence": map[string]any{"request": v["bootwright_managed_service_digest"], "postcondition": true, "unit": "active", "container": r["image"], "startedAfterFiles": true, "claimHeld": true, "contentRoot": true, "firewall": f.firewall,
			"answers": []map[string]any{{"address": "192.0.2.5", "port": r["port"], "answer": f.answer}}},
		"projection": map[string]any{"image": r["image"], "settings": f.settings},
	})
}

func TestServiceEvidence(t *testing.T) {
	var m api.MachineSpec
	m.OS.Provided = &struct{}{}
	m.Access = &api.MachineAccess{Local: &struct{}{}}
	m.Network = &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.5"}}}
	objects := []api.Object{
		{Kind: api.Machine, Metadata: api.Metadata{Name: "controller"}, Spec: &m},
		{Kind: api.Environment, Metadata: api.Metadata{Name: "lab"}, Spec: &api.EnvironmentSpec{Domains: api.Domains{Base: "example.test"}}},
	}
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	for _, tc := range []struct {
		k                                 api.Kind
		spec                              any
		play, answer, bad, key, old, next string
	}{
		{api.DNSServer, &api.DNSServerSpec{Managed: &api.ManagedDNSServer{ManagedService: svc, Forwarders: []string{"192.0.2.1"}}}, "dns_server", "answers=1", "answers=0", "forwarders", "192.0.2.1", "192.0.2.2"},
		{api.Proxy, &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc, AllowedDestinations: []string{".example.test"}}}, "proxy", "HTTP/1.1 403 Forbidden", "HTTP/1.1 invalid", "allowedDestinations", ".example.test", "other.test"},
	} {
		t.Run(tc.play, func(t *testing.T) {
			o := api.Object{Kind: tc.k, Metadata: api.Metadata{Name: "service"}, Spec: tc.spec}
			fixture := &response{t, tc.play, tc.answer, map[string]any{tc.key: []string{tc.old}, "forwardZones": []any{}}, opened("public")}
			d, err := NewManaged(fixture, nil, "example", "owner", "op", o, append(objects, o))
			if err != nil {
				t.Fatal(err)
			}
			if tc.k == api.DNSServer && d.request["records"].([]api.DNSRecord)[0].Name != "controller.example.test" {
				t.Fatal("missing machine record")
			}
			digest, err := d.Digest()
			if err != nil {
				t.Fatal(err)
			}
			rec := engine.Record{Creator: "op", Request: digest, Outcome: "done"}
			observe := func() engine.Observation {
				v, err := d.Observe(t.Context(), plan.Step{Request: digest}, rec)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			if !observe().Verified {
				t.Fatal("valid answer refused")
			}
			fixture.answer = tc.bad
			if observe().Verified {
				t.Fatal("accepted incomplete answer")
			}
			fixture.answer = tc.answer
			fixture.settings[tc.key] = []string{tc.next}
			if o := observe(); o.Verified || o.LiveDrift {
				t.Fatal("assumed unrecorded settings were safe")
			}
			fixture.settings[tc.key] = []string{tc.old}
			switch s := tc.spec.(type) {
			case *api.ProxySpec:
				s.Managed.AllowedDestinations = []string{tc.next}
			case *api.DNSServerSpec:
				s.Managed.Forwarders = []string{tc.next}
			}
			d, err = NewManaged(fixture, nil, "example", "owner", "op", o, append(objects, o))
			if err != nil {
				t.Fatal(err)
			}
			digest, err = d.Digest()
			if err != nil || !observe().LiveDrift {
				t.Fatal("approved settings change blocked", err)
			}
		})
	}
}

// Proves: SERVICES-10
func TestFirewallPortsPerKind(t *testing.T) {
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	port := 3129
	for _, tc := range []struct {
		kind  api.Kind
		spec  any
		ports []string
	}{
		{api.DNSServer, &api.DNSServerSpec{Managed: &api.ManagedDNSServer{ManagedService: svc}}, []string{"53/tcp", "53/udp"}},
		{api.NTPServer, &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: svc}}, []string{"123/udp"}},
		{api.Proxy, &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc, Port: &port}}, []string{"3129/tcp"}},
		{api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, CredentialsRef: "push"}}, []string{"5000/tcp"}},
		{api.ArtifactServer, &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: svc.Endpoints}, []string{"8443/tcp"}},
	} {
		o := api.Object{Kind: tc.kind, Metadata: api.Metadata{Name: "service"}, Spec: tc.spec}
		d, err := NewManaged(&recorder{}, nil, "example", "owner", "op", o, append(goldenObjects(), o))
		if err != nil {
			t.Fatal(tc.kind, err)
		}
		firewall := d.request["firewall"].(map[string]any)
		if firewall["service"] != d.request["unit"] || !slices.Equal(firewall["ports"].([]string), tc.ports) {
			t.Errorf("%s firewall request %v, want ports %v", tc.kind, firewall, tc.ports)
		}
	}
}

// Proves: SERVICES-10, SERVICES-11
func TestFirewallEvidence(t *testing.T) {
	var m api.MachineSpec
	m.OS.Provided = &struct{}{}
	m.Access = &api.MachineAccess{Local: &struct{}{}}
	m.Network = &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.5"}}}
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	o := api.Object{Kind: api.NTPServer, Metadata: api.Metadata{Name: "time"}, Spec: &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: svc}}}
	objects := []api.Object{{Kind: api.Machine, Metadata: api.Metadata{Name: "controller"}, Spec: &m}, o}
	fixture := &response{t, "ntp_server", "stratum=3", map[string]any{"upstreamSources": []string{}}, opened("internal")}
	d, err := NewManaged(fixture, nil, "example", "owner", "op", o, objects)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := d.Digest()
	if err != nil {
		t.Fatal(err)
	}
	observe := func() engine.Observation {
		v, err := d.Observe(t.Context(), plan.Step{Request: digest}, engine.Record{Creator: "op", Request: digest, Outcome: "done"})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	got := observe()
	want := []engine.Receipt{{Kind: "FirewallService", Name: "bootwright-example-ntp-time", UID: "internal", Basis: "123/udp"}}
	if !got.Verified || !slices.Equal(got.Receipts, want) || got.Note != "" {
		t.Fatalf("opened firewall: %+v", got)
	}
	fixture.firewall = map[string]any{"active": false, "opened": false, "zones": []string{}}
	if got = observe(); !got.Verified || len(got.Receipts) != 0 || !strings.HasPrefix(got.Note, "services.firewall-inactive: ") {
		t.Fatalf("inactive firewall: %+v", got)
	}
	fixture.firewall = map[string]any{"active": true, "opened": false, "zones": []string{"internal"}}
	if got = observe(); got.State != "partial" {
		t.Fatalf("unopened port accepted: %+v", got)
	}
	fixture.firewall = nil
	if got = observe(); got.State != "partial" {
		t.Fatalf("missing firewall evidence accepted: %+v", got)
	}
}
