package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func fillFixture(t *testing.T) (*Managed, *recorder, *[]string) {
	t.Helper()
	svc := api.ManagedService{MachineRef: "controller", Endpoints: []api.ServiceEndpoint{{Name: "clients", AddressRef: "ip"}}}
	o := api.Object{Kind: api.Registry, Metadata: api.Metadata{Name: "service"}, Spec: &api.RegistrySpec{Managed: &api.ManagedRegistry{
		ManagedService: svc, TLS: api.ServiceTLS{SecretRef: "serving"}, PullCredentialsRef: "pull", CredentialsRef: "push"}}}
	var asked []string
	serving := servingCredentials(t)
	credentials := func(cert, login string) (map[string][]byte, map[string][]byte, error) {
		asked = append(asked, login)
		leaf, _, err := serving(cert, login)
		return leaf, map[string][]byte{"username": []byte(login + "-user"), "password": []byte(login + "-password")}, err
	}
	fixture := &recorder{answer: "HTTP/1.1 200 OK", settings: map[string]any{"minVersion": "TLSv1.2"}}
	d, err := NewManaged(fixture, credentials, "example", "owner", "op", o, append(goldenObjects(), o))
	if err != nil {
		t.Fatal(err)
	}
	return d, fixture, &asked
}

// Proves: SERVICES-65
func TestFillOpensTheWriterWindowAndAlwaysClosesIt(t *testing.T) {
	d, fixture, asked := fillFixture(t)
	digest, err := d.Digest()
	if err != nil {
		t.Fatal(err)
	}
	step, rec := plan.Step{Request: digest}, engine.Record{Creator: "op", Request: digest, Outcome: "done"}
	var got Writer
	if err = d.Fill(t.Context(), step, rec, func(w Writer) error {
		got = w
		if len(fixture.calls) != 1 || !strings.Contains(fixture.calls[0], `"fill":"1"`) {
			t.Fatalf("the window was not open while the work ran: %q", fixture.calls)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if string(got.Username) != "push-user" || string(got.Password) != "push-password" {
		t.Fatalf("the writer was not the declared credentialsRef: %+v", got)
	}
	if len(fixture.calls) != 2 || strings.Contains(fixture.calls[1], `"fill"`) || !strings.Contains(fixture.calls[1], `"creator":"op"`) {
		t.Fatalf("the read-only configuration was not restored: %q", fixture.calls)
	}
	if strings.Join(*asked, ",") != "push,push,pull" {
		t.Fatalf("logins read for the window and the restore: %v", *asked)
	}
}

// Proves: SERVICES-65
func TestFillRestoresTheRegistryWhenTheWorkFails(t *testing.T) {
	d, fixture, _ := fillFixture(t)
	digest, _ := d.Digest()
	step, rec := plan.Step{Request: digest}, engine.Record{Creator: "op", Request: digest, Outcome: "done"}
	boom := errors.New("copy failed")
	if err := d.Fill(t.Context(), step, rec, func(Writer) error { return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if len(fixture.calls) != 2 || strings.Contains(fixture.calls[1], `"fill"`) {
		t.Fatalf("the failed fill left the window open: %q", fixture.calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	fixture.calls = nil
	err := d.Fill(ctx, step, rec, func(Writer) error { cancel(); return ctx.Err() })
	if !errors.Is(err, context.Canceled) || len(fixture.calls) != 2 || strings.Contains(fixture.calls[1], `"fill"`) {
		t.Fatalf("an interrupted fill left the window open: %v %q", err, fixture.calls)
	}
}

// Proves: SERVICES-65
func TestFillNeverOpensTheWindowWithoutAWriter(t *testing.T) {
	d, fixture, _ := fillFixture(t)
	d.writer = ""
	if err := d.Fill(t.Context(), plan.Step{}, engine.Record{}, func(Writer) error { return nil }); err == nil || len(fixture.calls) != 0 {
		t.Fatal("opened a Registry that declares no writer")
	}
}
