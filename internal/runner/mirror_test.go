package runner

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mirrorFixture = `#!/bin/sh
set -eu
test "$1" = "--v2" && test "$2" = "-c"
grep -q "minVersion: 4.22.22" "$3" && grep -q "maxVersion: 4.22.22" "$3" && grep -q "name: stable-4.22" "$3"
test "$4" = "--workspace" && test "$5" = "file://$PWD"
test "$6" = "--authfile" && test "$(stat -c %a "$7")" = "600"
grep -q '"quay.io"' "$7" && grep -q '"mirror.example.test:5000"' "$7"
grep -q "d3JpdGVyOndyaXRlci1zZWNyZXQ=" "$7"
test "$8" = "--src-tls-verify=true" && test "$9" = "--dest-tls-verify=true"
test "${10}" = "docker://mirror.example.test:5000/mirror"
test "$HTTPS_PROXY" = "http://proxy.example.test" && test "$NO_PROXY" = "mirror.example.test"
test -z "${BW_PRIVATE:-}"
mkdir -p working-dir/cluster-resources
cat >working-dir/cluster-resources/idms-oc-mirror.yaml <<'DOC'
apiVersion: config.openshift.io/v1
kind: ImageDigestMirrorSet
metadata:
  name: idms-oc-mirror
spec:
  imageDigestMirrors:
    - source: quay.io/openshift-release-dev/ocp-release
      mirrors:
        - mirror.example.test:5000/mirror/openshift-release-dev/ocp-release
    - source: quay.io/openshift-release-dev/ocp-v4.0-art-dev
      mirrors:
        - mirror.example.test:5000/mirror/openshift-release-dev/ocp-v4.0-art-dev
DOC
`

func mirrorRequest(tool string) ReleaseMirror {
	pull := `{"auths":{"quay.io":{"auth":"` + base64.StdEncoding.EncodeToString([]byte("origin:token")) + `"},"other.example.test":{"auth":"b3RoZXI="}}}`
	return ReleaseMirror{
		Tool: tool, Version: "4.22.22", Channel: "stable-4.22", Origin: "quay.io", Destination: "mirror.example.test:5000/mirror",
		Pull: []byte(pull), Username: []byte("writer"), Password: []byte("writer-secret"), Proxy: "http://proxy.example.test", NoProxy: "mirror.example.test",
	}
}

// Proves: SERVICES-53, SERVICES-67, CONTROLLER-18
func TestMirrorReleaseDerivesTheSourcesFromTheToolResult(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "oc-mirror")
	if err := os.WriteFile(tool, []byte(mirrorFixture), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BW_PRIVATE", "")
	sources, err := MirrorRelease(t.Context(), mirrorRequest(tool))
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources[0].Source != "quay.io/openshift-release-dev/ocp-release" || sources[1].Mirrors[0] != "mirror.example.test:5000/mirror/openshift-release-dev/ocp-v4.0-art-dev" {
		t.Fatalf("%+v", sources)
	}
}

// Proves: SERVICES-53, SERVICES-54
func TestMirrorReleaseKeepsCredentialsAndToolOutputPrivate(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "oc-mirror")
	script := `#!/bin/sh
cat "$7" >&2
printf 'unauthorized: authentication required for token' >&2
exit 3
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := MirrorRelease(t.Context(), mirrorRequest(tool))
	if err == nil || !strings.Contains(err.Error(), "registry access denied") || strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "writer-secret") {
		t.Fatal(err)
	}
	missing := mirrorRequest(tool)
	missing.Origin = "registry.example.test"
	if _, err = MirrorRelease(t.Context(), missing); err == nil || !strings.Contains(err.Error(), "registry.example.test") {
		t.Fatalf("a pull secret with no login for the origin: %v", err)
	}
}

// Proves: SERVICES-67
func TestMirrorReleaseRefusesAToolThatReportsNoSources(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "oc-mirror")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := MirrorRelease(t.Context(), mirrorRequest(tool)); err == nil || !strings.Contains(err.Error(), "no image digest mirror set") {
		t.Fatal(err)
	}
}
