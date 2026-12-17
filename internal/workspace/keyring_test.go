package workspace

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func TestGeneration(t *testing.T) {
	s := Store{Root: t.TempDir(), Account: "tester"}
	c, err := s.Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	authority := true
	name := "issuer"
	leaf := "example.test"
	obj := func(n, typ string, g api.SecretGeneration) api.Object {
		return api.Object{Kind: api.Secret, Metadata: api.Metadata{Name: n}, Spec: &api.SecretSpec{Type: typ, Generate: &g}}
	}
	all := []api.Object{
		obj("leaf", "tlsCertificate", api.SecretGeneration{IssuerRef: &name, CommonName: &leaf}),
		obj("bundle", "caBundle", api.SecretGeneration{AuthorityRefs: []string{name}}),
		obj(name, "tlsCertificate", api.SecretGeneration{Authority: &authority, CommonName: &name}),
		obj("token", "token", api.SecretGeneration{}), obj("access", "sshKeyPair", api.SecretGeneration{}),
	}
	if n, err := c.Generate(all, nil, false, false); len(n) != 5 || err != nil {
		t.Fatal(err, n)
	}
	ring, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := c.Generate(all, nil, false, false); len(n) != 0 || err != nil {
		t.Fatal("not idempotent", err)
	}
	if n, err := c.Generate(all, []string{name}, true, false); len(n) != 3 || err != nil {
		t.Fatal(err, n)
	}
	updated, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	if updated.Current("leaf").ID == ring.Current("leaf").ID || len(updated["leaf"]) != 2 {
		t.Fatal("lost renewal history")
	}
	oldBundle := ring.Current("bundle")
	newBundle := updated.Current("bundle")
	pin := "overlap/" + oldBundle.ID + "/" + newBundle.ID
	union := updated.Pinned(map[string]string{"bundle": pin}, "bundle")
	if union.ID != pin || len(union.Parts) != 1 || !bytes.Contains(union.Parts["ca.crt"], oldBundle.Parts["ca.crt"]) || !bytes.Contains(union.Parts["ca.crt"], newBundle.Parts["ca.crt"]) {
		t.Fatal("missing CA overlap")
	}
	for _, invalid := range []string{"overlap/missing/" + newBundle.ID, "overlap/" + newBundle.ID + "/" + oldBundle.ID, "switch/" + oldBundle.ID + "/" + oldBundle.ID} {
		if updated.Pinned(map[string]string{"bundle": invalid}, "bundle").ID != "" {
			t.Fatal("invalid authority transition")
		}
	}
	p := updated.Current("leaf").Parts
	pair, err := tls.X509KeyPair(p["tls.crt"], p["tls.key"])
	if err != nil || pair.Leaf.VerifyHostname(leaf) == nil || !bytes.Equal(p["ca.crt"], updated.Current("bundle").Parts["ca.crt"]) {
		t.Fatal("invalid generated certificate")
	}
	path := filepath.Join(c.dir, "keyring")
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, p["tls.key"]) {
		t.Fatal("keyring exposure")
	}
	data[0] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Keyring(); err == nil {
		t.Fatal("tampered keyring accepted")
	}
}

// Proves: SECRETS-72
func TestGeneratedCertificatesAcceptATrailingClock(t *testing.T) {
	s := Store{Root: t.TempDir(), Account: "tester"}
	c, err := s.Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	authority, name, leaf := true, "issuer", "artifacts.example.test"
	all := []api.Object{
		{Kind: api.Secret, Metadata: api.Metadata{Name: "serving"}, Spec: &api.SecretSpec{Type: "tlsCertificate", Generate: &api.SecretGeneration{IssuerRef: &name, CommonName: &leaf, DNSNames: []string{leaf}}}},
		{Kind: api.Secret, Metadata: api.Metadata{Name: name}, Spec: &api.SecretSpec{Type: "tlsCertificate", Generate: &api.SecretGeneration{Authority: &authority, CommonName: &name}}},
	}
	now := time.Now()
	if _, err := c.Generate(all, nil, false, false); err != nil {
		t.Fatal(err)
	}
	ring, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	parse := func(data []byte) *x509.Certificate {
		block, _ := pem.Decode(data)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	ca, served := parse(ring.Current(name).Parts["tls.crt"]), parse(ring.Current("serving").Parts["tls.crt"])
	if served.NotBefore.Before(ca.NotBefore) || !served.NotAfter.After(now.AddDate(0, 0, 3649)) {
		t.Fatalf("validity %v..%v under an authority valid from %v", served.NotBefore, served.NotAfter, ca.NotBefore)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	trailing := now.Add(-12 * time.Hour)
	if _, err := served.Verify(x509.VerifyOptions{DNSName: leaf, Roots: roots, CurrentTime: trailing}); err != nil {
		t.Fatal("a verifier whose clock trails refuses the fresh certificate", err)
	}
}

func TestMultipartCredentials(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &api.SecretSpec{Type: "usernamePassword"}
	set := func(part, text, prior string) (string, error) {
		return c.Set("login", spec, part, "", []byte(text), prior, false)
	}
	if _, err = set("password", "fixture", ""); err == nil {
		t.Fatal("accepted incomplete value")
	}
	first, err := set("", "username: example\npassword: fixture\n", "")
	if err != nil {
		t.Fatal(err)
	}
	next, err := set("password", "changed", first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = set("password", "stale", first); err == nil {
		t.Fatal("lost concurrent edit")
	}
	if _, err = set("username", "", next); err == nil {
		t.Fatal("empty username")
	}
	ring, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	current := ring.Current("login")
	if current.ID != next || string(current.Parts["password"]) != "changed" || string(current.Parts["username"]) != "example" {
		t.Fatal("partial update")
	}
}

func TestPinnedCredentialSurvivesNewVersion(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &api.SecretSpec{Type: "token"}
	initial, err := c.Set("s", spec, "", "", []byte("synthetic-initial"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Step{Object: "Secret/s"}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{s}}}
	if err = c.PinCredentials(op, false); err != nil {
		t.Fatal(err)
	}
	next, err := c.Set("s", spec, "", "", []byte("synthetic-replacement"), initial, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.PinCredentials(op, true); err != nil {
		t.Fatal(err)
	}
	d := SecretDriver{Context: c, Spec: spec, Pins: op.SecretVersions}
	o, err := d.Observe(t.Context(), s, engine.Record{})
	if err != nil || !o.Verified || o.Identity != initial {
		t.Fatal("lost original pin", err)
	}
	if err = c.PinCredentials(op, false); err != nil || op.SecretVersions["s"] != next {
		t.Fatal("new operation missed proposed version")
	}
}

// Proves: SECRETS-22, SECRETS-26, CONTROLLER-13.
func TestKeyringPrivateFiles(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	envelope := filepath.Join(c.dir, "keyring")
	data, err := os.ReadFile(envelope)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{envelope, c.keyPath(data)} {
		if err = os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Keyring(); err != unreadable {
			t.Error("accepted public file", err)
		}
		if err = os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		link := path + ".copy"
		if err = os.Link(path, link); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Keyring(); err != unreadable {
			t.Error("accepted extra link", err)
		}
		if err = os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = c.Keyring(); err != nil {
		t.Fatal(err)
	}
}

// Proves: SECRETS-6, SECRETS-28, PLAN-20.
func TestOptionalSecretWithoutStoredValue(t *testing.T) {
	ctx := t.Context()
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Step{ID: "Secret/login", Object: "Secret/login", Action: "verify", OptionalSecret: true}
	op := &engine.Operation{Command: "apply", Plan: &plan.Plan{Steps: []plan.Step{s}}}
	for _, resume := range []bool{false, true} {
		if err = c.PinCredentials(op, resume); err != nil {
			t.Fatal(err)
		}
	}
	driver := SecretDriver{Context: c, Spec: &api.SecretSpec{Type: "token"}, Pins: op.SecretVersions}
	run := engine.Execution{
		Operation: op, State: &engine.State{Records: map[string]engine.Record{}},
		Drivers: map[string]engine.Driver{s.ID: driver}, Save: func(*engine.State) error { return nil },
	}
	if o, err := driver.Observe(ctx, s, engine.Record{}); err != nil || o.State != "absent" || o.Stopped || !engine.Answers(o.State) {
		t.Fatalf("optional input without a value must answer absent without a stop: %+v %v", o, err)
	}
	preview := run.Preview(ctx, true)
	if len(preview) != 1 || preview[0].Decision != "unchanged" {
		t.Fatalf("optional input blocked: %+v", preview)
	}
	if err := run.Execute(ctx, preview); err != nil {
		t.Fatal(err)
	}
	if ring, err := c.Keyring(); err != nil || len(ring) != 0 || len(run.State.Records) != 0 {
		t.Fatal("absent login must leave no secret or receipt", err)
	}
	op.Plan.Steps[0].OptionalSecret = false
	if err := c.PinCredentials(op, true); err == nil || run.Preview(ctx, true)[0].Decision != "blocked" {
		t.Fatal("missing required login allowed")
	}
}
