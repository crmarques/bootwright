package services

import (
	"bytes"
	"github.com/crmarques/bootwright/internal/runner"
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestServingMaterial(t *testing.T) {
	c, err := (workspace.Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, name, ca := "issuer", "registry", true
	secret := func(name string, g api.SecretGeneration) api.Object {
		return api.Object{Kind: api.Secret, Metadata: api.Metadata{Name: name}, Spec: &api.SecretSpec{Type: "tlsCertificate", Generate: &g}}
	}
	docs := []api.Object{
		secret(issuer, api.SecretGeneration{CommonName: &issuer, Authority: &ca}),
		secret(name, api.SecretGeneration{CommonName: &name, IssuerRef: &issuer, IPAddresses: []string{"192.0.2.10"}}),
	}
	if _, err = c.Generate(docs, nil, false, false); err != nil {
		t.Fatal(err)
	}
	k, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	auth := map[string][]byte{"username": []byte("reader"), "password": []byte("synthetic-password")}
	d := Managed{login: "auth", tls: api.ServiceTLS{SecretRef: name}, endpoints: []endpoint{{Address: "192.0.2.10"}}, credentials: func(cert, _ string) (map[string][]byte, map[string][]byte, error) {
		return k.Current(cert).Parts, auth, nil
	}}
	values, pin, err := d.servingMaterial(true)
	if err != nil || len(pin) != 64 || len(values) != 5 {
		t.Fatal("serving credentials", err)
	}
	line, ok := bytes.CutPrefix(values["passwordFile"], []byte("reader:"))
	if !ok || bcrypt.CompareHashAndPassword(bytes.TrimSpace(line), auth["password"]) != nil {
		t.Fatal("htpasswd credential mismatch")
	}
	paths, release, err := runner.Lend(values)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, p := range paths {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("unprotected material")
		}
	}
	release()
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("retained material")
		}
	}
	probe, expected, err := d.servingMaterial(false)
	if err != nil || len(probe) != 2 || probe["privateKey"] != nil || expected != pin {
		t.Fatal("observation has excess access")
	}
	d.endpoints = append(d.endpoints, endpoint{Address: "192.0.2.11"})
	if _, _, err = d.servingMaterial(true); err == nil {
		t.Fatal("uncovered secondary endpoint accepted")
	}
	d.tls.SecretRef = issuer
	if _, _, err = d.servingMaterial(true); err == nil {
		t.Fatal("CA used as serving certificate")
	}
}
