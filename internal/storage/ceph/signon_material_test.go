package ceph

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

const cookieVectors = "../../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/ceph_signon_cookie_secrets.json"

func TestTheCookieSecretRuleIsTheOneTheWorkerApplies(t *testing.T) {
	data, err := os.ReadFile(cookieVectors)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []struct {
			Name     string `json:"name"`
			Value    string `json:"value"`
			Admitted bool   `json:"admitted"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(data, &file); err != nil || len(file.Vectors) == 0 {
		t.Fatalf("vectors %v", err)
	}
	for _, vector := range file.Vectors {
		if SignOnCookieSecret([]byte(vector.Value)) != vector.Admitted {
			t.Errorf("%s: %q admitted %v, want %v", vector.Name, vector.Value, !vector.Admitted, vector.Admitted)
		}
	}
}

func signOnPair(t *testing.T) (certificate, key []byte) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(9), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"sso.example.test"}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})
}

func boundSignOnMaterial(t *testing.T, cookie string) map[string]secrets.Material {
	t.Helper()
	certificate, key := signOnPair(t)
	bundle, _ := signOnPair(t)
	return map[string]secrets.Material{
		"sso-client": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("client-secret")}),
		"sso-cookie": secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(cookie)}),
		"sso-tls":    secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: certificate, secrets.PrivateKeyPart: key}),
		"sso-ca":     secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: bundle}),
	}
}

func TestASignOnProvesItsBoundMaterialBeforeRegistration(t *testing.T) {
	ctx, capability := context.Background(), NewSignOn(nil)
	block := reconciliation.Block{BlockDefinition: signOnDefinition(t, signOnCatalog(t, true))}
	if err := capability.ProveBinding(ctx, "example", block, boundSignOnMaterial(t, "0123456789abcdef0123456789abcdef")); err != nil {
		t.Fatalf("valid sign-on material refused: %v", diagnostics.Of(err))
	}
	otherKey, _ := signOnPair(t)
	for _, test := range []struct {
		name, secret, reason string
		change               func(map[string]secrets.Material)
	}{
		{"a 20-byte cookie", "sso-cookie", "cookie secret is not 16, 24 or 32 bytes", func(m map[string]secrets.Material) {
			m["sso-cookie"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("abcdefghij0123456789")})
		}},
		{"an empty client secret", "sso-client", "OIDC client secret is not 1 to 4096 bytes", func(m map[string]secrets.Material) {
			m["sso-client"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: nil})
		}},
		{"a key of another certificate", "sso-tls", "the key does not match the certificate", func(m map[string]secrets.Material) {
			certificate, _ := m["sso-tls"].Part(secrets.CertificatePart)
			_, key := signOnPair(t)
			m["sso-tls"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: certificate, secrets.PrivateKeyPart: key})
		}},
		{"an unreadable trust bundle", "sso-ca", "trust bundle holds no PEM certificate block that parses", func(m map[string]secrets.Material) {
			m["sso-ca"] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: append([]byte("junk"), otherKey...)})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			material := boundSignOnMaterial(t, "0123456789abcdef0123456789abcdef")
			test.change(material)
			ds := diagnostics.Of(capability.ProveBinding(ctx, "example", block, material))
			if len(ds) != 1 || ds[0].Code != "secret.part" || !strings.Contains(ds[0].Message, "Secret "+test.secret) || !strings.Contains(ds[0].Message, test.reason) || !strings.Contains(ds[0].Remediation, "then apply again") {
				t.Fatalf("refusal %+v", ds)
			}
		})
	}
}
