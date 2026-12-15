package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Proves: CONTROLLER-40
func TestExtractFIPS(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "oc")
	script := `#!/bin/sh
set -eu
test "$1 $2 $3 $4" = "adm release extract --registry-config"
test "$(cat "$5")" = "private-value"
test "$(stat -c %a "$5")" = "600"
test "$6" = "--command=openshift-install-fips"
test "$7" = "--to" && test "$8" = "$PWD" && test "$9" = "--certificate-authority"
test "$(cat "${10}")" = "test-ca" && test "${11}" = "fixture"
test "$HTTPS_PROXY" = "http://proxy.example.test" && test "$NO_PROXY" = "direct.example.test"
printf '%s' "$5" >openshift-install-fips
chmod 700 openshift-install-fips
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ExtractFIPS(t.Context(), fixture, "fixture", ReleaseAccess{Pull: []byte("private-value"), CA: []byte("test-ca"), Proxy: "http://proxy.example.test", NoProxy: "direct.example.test"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Len() == 0 {
		t.Fatal("no output")
	}
	if _, err := os.Stat(out.String()); !os.IsNotExist(err) {
		t.Fatal("retained credentials")
	}
}
