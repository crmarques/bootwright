package compilation_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"slices"
	"strings"
	"testing"
)

func throwawaySignerKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func signerFindings(t *testing.T, spec string) []string {
	t.Helper()
	onProbe, _ := strictYAMLCompile(t, "apiVersion: bootwright.io/v1alpha1\nkind: TrustedSigner\nmetadata:\n  name: probe\nspec:\n"+spec)
	return onProbe
}

func indented(text string) string {
	return "      " + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n      ") + "\n"
}

func TestATrustedSignerIsAdmittedOnlyWithOneArmAndAKeyOfItsShape(t *testing.T) {
	key := throwawaySignerKey(t)
	if got := signerFindings(t, "  sigstoreSigned:\n    keyData: |\n"+indented(key)); len(got) != 0 {
		t.Fatalf("a sigstore signer with a public key: findings %v", got)
	}
	for _, tc := range []struct{ spec, want string }{
		{"  sigstoreSigned:\n    keyData: not a key\n", "api.value $.spec.sigstoreSigned.keyData"},
		{"  sigstoreSigned:\n    keyData: |\n" + indented(strings.ReplaceAll(key, "PUBLIC KEY", "CERTIFICATE")), "api.value $.spec.sigstoreSigned.keyData"},
		{"  signedBy:\n    keyData: |\n" + indented(key), "api.value $.spec.signedBy.keyData"},
		{"  sigstoreSigned:\n    keyData: |\n" + indented(key) + "    fingerprints:\n      - ABC\n", "api.field $.spec.sigstoreSigned.fingerprints"},
		{"  sigstoreSigned:\n    keyData: |\n" + indented(key) + "  signedBy:\n    keyData: |\n" + indented(key), "api.value $.spec"},
	} {
		if got := signerFindings(t, tc.spec); !slices.ContainsFunc(got, func(finding string) bool { return strings.HasPrefix(finding, tc.want) }) {
			t.Errorf("%q: findings %v, want %s", tc.spec, got, tc.want)
		}
	}
}
