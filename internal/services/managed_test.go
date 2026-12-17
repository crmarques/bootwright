package services

import (
	"context"
	"encoding/json"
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
		"evidence": map[string]any{"request": v["bootwright_managed_service_digest"], "postcondition": true, "unit": "active", "container": r["image"], "startedAfterFiles": true, "claimHeld": true, "contentRoot": true,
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
			fixture := &response{t, tc.play, tc.answer, map[string]any{tc.key: []string{tc.old}, "forwardZones": []any{}}}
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
