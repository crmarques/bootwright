package services

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

const privateImage = "registry.example.test:5000/mirror/squid@sha256:0000000000000000000000000000000000000000000000000000000000000001"

func privateImageService(t *testing.T, credentials Credentials, login, trust string) (*Managed, *recorder) {
	t.Helper()
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}, Image: privateImage, ImageCredentialsRef: login, ImageTrustBundleRef: trust}
	o := api.Object{Kind: api.Proxy, Metadata: api.Metadata{Name: "service"}, Spec: &api.ProxySpec{Managed: &api.ManagedProxy{ManagedService: svc}}}
	fixture := &recorder{answer: "HTTP/1.1 403 Forbidden"}
	d, err := NewManaged(fixture, credentials, "example", "owner", "op", o, append(goldenObjects(), o))
	if err != nil {
		t.Fatal(err)
	}
	return d, fixture
}

func TestServiceImagePullBorrowsRegistryMaterial(t *testing.T) {
	// Proves: SERVICES-68
	read := func(ref, _ string) (map[string][]byte, map[string][]byte, error) {
		switch ref {
		case "pull-login":
			return map[string][]byte{"username": []byte("reader"), "password": []byte("synthetic")}, nil, nil
		case "pull-docker":
			return map[string][]byte{".dockerconfigjson": []byte("{}")}, nil, nil
		case "pull-ca":
			return map[string][]byte{"ca.crt": []byte("anchor")}, nil, nil
		}
		return nil, nil, PendingCredential
	}
	for name, tc := range map[string]struct {
		login, trust string
		lent         []string
		absent       []string
	}{
		"password and anchor": {"pull-login", "pull-ca", []string{`"imageUsername"`, `"imagePassword"`, `"imageTrust"`}, []string{`"imageAuth"`}},
		"docker config":       {"pull-docker", "", []string{`"imageAuth"`}, []string{`"imageUsername"`, `"imageTrust"`}},
		"anchor alone":        {"", "pull-ca", []string{`"imageTrust"`}, []string{`"imageUsername"`, `"imageAuth"`}},
	} {
		t.Run(name, func(t *testing.T) {
			d, fixture := privateImageService(t, read, tc.login, tc.trust)
			if source := d.request["imageSource"].(map[string]string); source["host"] != "registry.example.test:5000" {
				t.Fatal(source)
			}
			digest, err := d.Digest()
			if err != nil {
				t.Fatal(err)
			}
			step := plan.Step{Request: digest}
			if _, err := d.Observe(t.Context(), step, engine.Record{Creator: "op", Request: digest, Outcome: "done"}); err != nil {
				t.Fatal(err)
			}
			if err := d.Act(t.Context(), step, engine.Record{Creator: "op", Request: digest, Outcome: "done"}); err != nil {
				t.Fatal(err)
			}
			for _, call := range fixture.calls {
				apply := strings.Contains(call, "_apply.yml")
				for _, key := range tc.lent {
					if strings.Contains(call, key) != apply {
						t.Fatalf("%s: %s lent=%v\n%s", name, key, !apply, call)
					}
				}
				for _, key := range tc.absent {
					if strings.Contains(call, key) {
						t.Fatalf("%s lent %s\n%s", name, key, call)
					}
				}
				if strings.Contains(call, "synthetic") || strings.Contains(call, "anchor") {
					t.Fatalf("a secret value reached the request or its log\n%s", call)
				}
			}
		})
	}
}

func TestServiceImageRefusesWithoutItsMaterial(t *testing.T) {
	// Proves: SERVICES-68
	missing := func(string, string) (map[string][]byte, map[string][]byte, error) {
		return nil, nil, PendingCredential
	}
	d, fixture := privateImageService(t, missing, "pull-login", "")
	digest, _ := d.Digest()
	err := d.Act(t.Context(), plan.Step{Request: digest}, engine.Record{Creator: "op", Request: digest, Outcome: "done"})
	if !errors.Is(err, PendingCredential) || len(fixture.calls) != 0 {
		t.Fatal("pulled without the registry login", err, fixture.calls)
	}
}
