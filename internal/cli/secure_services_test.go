package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type secureServices struct {
	t      *testing.T
	live   map[string]string
	writes int
}

func (f *secureServices) Local(_ context.Context, bk runner.Book, vars any) ([]byte, error) {
	play := bk.Path
	prefix := "bootwright_managed_service_"
	artifact := strings.Contains(play, "artifact_server")
	if artifact {
		prefix = "bootwright_artifact_server_"
	}
	v := vars.(map[string]any)
	r := v[prefix+"request"].(map[string]any)
	unit := r["unit"].(string)
	if !artifact && r["credentialsRef"] != "reader" {
		f.t.Fatal("mirror writer reached public service")
	}
	values := v[prefix+"values"].(map[string]string)
	paths := v[prefix+"material"].(map[string]string)
	pin := values["fingerprint"]
	if strings.HasSuffix(play, "_apply.yml") {
		if len(pin) != 64 || paths["certificate"] == "" || paths["privateKey"] == "" || !artifact && paths["passwordFile"] == "" {
			f.t.Error("incomplete serving material")
		}
		for _, p := range paths {
			if _, err := os.Stat(p); err != nil {
				f.t.Error("missing material file")
			}
		}
		f.writes++
		f.live[unit] = pin
	} else if paths["privateKey"] != "" {
		f.t.Error("private key sent to observation")
	}
	fingerprint := f.live[unit]
	e := map[string]any{"request": v[prefix+"digest"], "postcondition": true, "absent": fingerprint == ""}
	if fingerprint != "" {
		e["unit"] = "active"
		e["container"] = r["image"]
		e["contentRoot"] = true
		e["claimHeld"] = true
		e["startedAfterFiles"] = true
		e["firewall"] = map[string]any{"active": true, "opened": true, "zones": []string{"public"}}
		if artifact {
			if r["bindAddress"] != "0.0.0.0" {
				f.t.Fatal("mixed address bind")
			}
			var listeners []map[string]any
			for _, address := range []string{"192.0.2.10", "media.example.test"} {
				listeners = append(listeners, map[string]any{"address": address, "protocol": "https", "name": "https", "port": 8443, "status": "HTTP/1.1 403 Forbidden", "fingerprint": fingerprint})
			}
			e["listeners"] = listeners
		} else {
			e["answers"] = []map[string]any{{"address": r["bindAddress"], "port": 5000, "answer": "HTTP/1.1 200 OK", "fingerprint": fingerprint}}
		}
	}
	return json.Marshal(map[string]any{"evidence": e, "projection": map[string]any{"image": r["image"], "settings": map[string]string{"minVersion": "TLSv1.2"}}})
}

func TestGeneratedTLSAndRegistry(t *testing.T) {
	dir := t.TempDir()
	add := func(name string, kind api.Kind, spec any) {
		o := api.Object{APIVersion: api.APIVersion, Kind: kind, Metadata: api.Metadata{Name: name}, Spec: spec}
		data, err := o.YAML()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name+".yaml"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	add("lab", api.Environment, &api.EnvironmentSpec{Domains: api.Domains{Base: "example.test"}})
	add("controller", api.Machine, &api.MachineSpec{
		OS: api.MachineOS{Provided: &struct{}{}}, Access: &api.MachineAccess{Local: &struct{}{}},
		Network: &api.MachineNetwork{Contacts: []api.MachineContact{{Name: "ip", Address: "192.0.2.10"}, {Name: "alias", Address: "media.example.test"}}},
	})
	issuer, name, authority := "issuer", "serving", true
	add(issuer, api.Secret, &api.SecretSpec{Type: "tlsCertificate", Generate: &api.SecretGeneration{Authority: &authority, CommonName: &issuer}})
	add(name, api.Secret, &api.SecretSpec{Type: "tlsCertificate", Generate: &api.SecretGeneration{IssuerRef: &issuer, CommonName: &name, IPAddresses: []string{"192.0.2.10"}, DNSNames: []string{"media.example.test"}}})
	add("login", api.Secret, &api.SecretSpec{Type: "usernamePassword", Generate: &api.SecretGeneration{}})
	reader := "reader"
	add(reader, api.Secret, &api.SecretSpec{Type: "usernamePassword", Generate: &api.SecretGeneration{Username: &reader}})
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "https", AddressRef: "ip"}}}
	tls := api.ServiceTLS{SecretRef: name}
	add("image", api.Registry, &api.RegistrySpec{Managed: &api.ManagedRegistry{ManagedService: svc, TLS: tls, CredentialsRef: "login", PullCredentialsRef: reader}})
	add("media", api.ArtifactServer, &api.ArtifactServerSpec{MachineRef: "controller", Endpoints: append(svc.Endpoints, api.ServiceEndpoint{Name: "name", AddressRef: "alias"}), TLS: tls})
	var out bytes.Buffer
	fixture := &secureServices{t: t, live: map[string]string{}}
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Local: fixture, Out: &out, Err: &out}
	run := func(code int, args ...string) {
		t.Helper()
		out.Reset()
		if exit := app.Run(t.Context(), args); exit != code {
			t.Fatalf("%v: %d %s", args, exit, out.String())
		}
	}
	add("vendor", api.Registry, &api.RegistrySpec{External: &api.ExternalRegistry{URL: "https://registry.example.test", CredentialsRef: "login"}})
	run(3, "validate", "--from-dir", dir)
	// The diagnostic wraps after a temporary path whose length varies.
	if text := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(text, "mirror writer credentials are reserved") || !strings.Contains(text, "vendor.yaml") {
		t.Fatal("accepted a writer as a pull credential", out.String())
	}
	add("vendor", api.Registry, &api.RegistrySpec{External: &api.ExternalRegistry{URL: "https://registry.example.test"}})
	run(0, "context", "init", "--name", "lab", "--from-dir", dir, "--yes")
	run(0, "context", "use", "--name", "lab")
	run(0, "apply", "--yes")
	run(0, "apply", "--yes")
	if len(fixture.live) != 2 || fixture.writes != 2 {
		t.Fatal("did not converge")
	}
	for unit := range fixture.live {
		fixture.live[unit] = strings.Repeat("0", 64)
	}
	run(1, "apply", "--yes")
	if fixture.writes != 2 {
		t.Fatal("replaced services after failed certificate verification")
	}
}
