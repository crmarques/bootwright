package runner

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Proves: CONTROLLER-40
func TestExtractFIPS(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	fixture := filepath.Join(t.TempDir(), "oc")
	script := `#!/bin/sh
set -eu
test "$1 $2 $3 $4" = "adm release extract --registry-config"
test "$(cat "$5")" = "private-value"
test "$(stat -c %a "$5")" = "600"
test "$6" = "--command=openshift-install-fips"
test "$7" = "--to" && test "$8" = "$PWD" && test "$9" = "--certificate-authority"
test "${10}" = "$SSL_CERT_FILE" && test "${11}" = "fixture"
test "$(stat -c %a "$SSL_CERT_FILE")" = "600"
test "$(grep -c 'BEGIN CERTIFICATE' "$SSL_CERT_FILE")" -gt 1
cat "$SSL_CERT_FILE" > openshift-install-fips
test "$HTTPS_PROXY" = "http://proxy.example.test" && test "$NO_PROXY" = "direct.example.test"
printf '%s' "$5" >>openshift-install-fips
chmod 700 openshift-install-fips
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ExtractFIPS(t.Context(), fixture, "fixture", ReleaseAccess{Pull: []byte("private-value"), CA: cert, Proxy: "http://proxy.example.test", NoProxy: "direct.example.test"}, &out); err != nil {
		t.Fatal(err)
	}
	system, path, ok := bytes.Cut(out.Bytes(), cert)
	if !ok || !bytes.Contains(system, []byte("BEGIN CERTIFICATE")) || len(path) == 0 {
		t.Fatal("missing system or proxy roots")
	}
	if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
		t.Fatal("retained credentials")
	}
}

// Proves: CONTROLLER-39, CONTROLLER-40, SECRETS-1
func TestExtractFailure(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "oc")
	script := `#!/bin/sh
set -eu
test "$#" = 9 && test -z "${SSL_CERT_FILE:-}" || exit 6
printf partial >openshift-install-fips
printf 'private-stdout'
printf '%65000s %s' '' "$9" >&2
cat "$5" >&2
exit 1
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", "unexpected")
	access := ReleaseAccess{Pull: []byte("private-credential")}
	for _, tc := range []struct{ message, want string }{
		{"x509: certificate signed by unknown authority", "TLS"},
		{"proxyconnect tcp: Proxy Authentication Required", "proxy"},
		{"unauthorized: authentication required", "registry access denied"},
		{"no basic auth credentials", "registry access denied"},
		{"manifest unknown", "digest"},
		{"lookup registry: no such host", "DNS"},
		{"dial tcp: i/o timeout", "timed out"},
		{"no space left on device", "space"},
		{"other private-detail", "exit status 1"},
	} {
		var out bytes.Buffer
		err := ExtractFIPS(t.Context(), fixture, tc.message, access, &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-") || out.Len() != 0 {
			t.Fatalf("%s: %v, %d bytes published", tc.want, err, out.Len())
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ExtractFIPS(ctx, fixture, "test", access, &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
