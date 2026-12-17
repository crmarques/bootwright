package cli

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

// approveExampleTools writes a sandboxed tools.json that approves the
// example platform's 4.22.22 clients, FIPS installer and virtctl pairs: the
// build approves none of them (TRUST-12).
func approveExampleTools(t *testing.T) {
	t.Helper()
	digest := strings.Repeat("a", 64)
	pair := toolpolicy.Client{Version: "1.10.0", SHA256: digest, ServerVersion: "v1.10.0"}
	data, err := toolpolicy.Encode(toolpolicy.Policy{
		Downloads:      map[string]string{"openshift-clients-4.22.22": digest, "openshift-install-4.22.22": digest},
		ReleaseImages:  map[string]string{"4.22.22": strings.Repeat("e", 64)},
		Virtualization: map[string]toolpolicy.Client{"kubevirt-ocp-east": pair, "kubevirt-ocp-west": pair},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(protected.Sandbox(t), toolpolicy.File), data, 0644); err != nil {
		t.Fatal(err)
	}
}

// Proves: CONTROLLER-38, CONTROLLER-39, CONTROLLER-40
func TestPrepareScope(t *testing.T) {
	approveExampleTools(t)
	store := workspace.Store{Root: t.TempDir(), Account: "operator"}
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Init(t.Context(), "lab", src.Files); err != nil {
		t.Fatal(err)
	}
	if err = store.Use("lab"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := App{Store: store, Local: offlineRunner{}, Out: &out, Err: &out}
	run := func(args ...string) string {
		out.Reset()
		if code := app.Run(t.Context(), append([]string{"controller", "prepare", "--dry-run"}, args...)); code != 0 {
			t.Fatalf("%d %.400s", code, out.String())
		}
		return out.String()
	}
	preview := run()
	if preview != run("--context", "lab") {
		t.Fatal("scope mismatch")
	}
	for _, name := range []string{"openshift-clients-4.22.22", "openshift-install-fips-4.22.22", "virtctl-1.10.0"} {
		if strings.Count(preview, name) != 1 {
			t.Fatalf("expected one %s: %.600s", name, preview)
		}
	}
	if strings.Contains(run("--kind", "Secret", "--name", "openshift-pull-secret"), "openshift-clients") {
		t.Fatal("unrelated dependencies")
	}
	// Use the same fresh apply path as the installed CLI, stopping
	// before any controller change or infrastructure approval.
	app.Controller = controller.New(store)
	c := command{App: app, path: "apply", options: options{dry: true, context: "lab"}}
	if err = c.apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	phase, ok := c.result.(providers.Preparation)
	if !ok || len(phase.Artifacts) < 3 || len(phase.Blocked) > 0 {
		t.Fatalf("missing apply prerequisite review: %+v", phase)
	}
	c.dry = false
	c.accept = "stale"
	if err = c.apply(t.Context()); err == nil || !strings.Contains(err.Error(), "safety.acceptance-required") {
		t.Fatal("accepted stale infrastructure review", err)
	}
	if a, err := store.Artifacts(false); err != nil || len(a) != 0 {
		t.Fatal("preview populated catalog")
	}
}

// Proves: CONTROLLER-37, CONTROLLER-38, CONTROLLER-39
func TestPreparationRecheck(t *testing.T) {
	next := providers.Preparation{
		Context: "lab", Packages: []string{"squashfs-tools", "dracut"},
		Artifacts: []providers.Acquisition{{Name: "client", Source: "private-source"}},
		Blocked:   []string{"unsafe executable", "release targets — helm-4.3.10 catalog metadata is invalid or unreadable. Run bootwright catalog verify."},
	}
	for _, format := range []string{"text", "json"} {
		var out bytes.Buffer
		c := command{App: App{Out: &out, Err: &out}, path: "controller prepare", options: options{output: format}}
		if code := c.report(incompletePreparation(next)); code != 1 {
			t.Fatalf("exit %d", code)
		}
		msg := strings.Join(strings.Fields(out.String()), " ")
		if strings.Contains(msg, "..") || !strings.Contains(msg, "unsafe executable. release targets") || !strings.Contains(msg, "Run bootwright catalog verify.") {
			t.Fatal("sentences are not joined once", msg)
		}
		for _, want := range []string{"controller.not-ready", "squashfs-tools", "/usr/bin/unsquashfs", "/usr/sbin/unsquashfs", "dracut", "/usr/bin/lsinitrd", "missing catalog artifact client", "unsafe executable", "bootwright controller check --context lab"} {
			if !strings.Contains(msg, want) || strings.Contains(msg, "private-source") {
				t.Fatal(msg)
			}
		}
	}
}

// Proves: CONTROLLER-39
func TestPrepareDownloadTrust(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fixture"))
	}))
	defer server.Close()
	source := providers.Acquisition{Source: server.URL}
	var output bytes.Buffer
	if _, err := fetchVendor(t.Context(), source, []byte("invalid"), &output); err == nil || output.Len() != 0 {
		t.Fatal("invalid CA accepted")
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if _, err := fetchVendor(t.Context(), source, ca, &output); err != nil || output.String() != "fixture" {
		t.Fatal("declared CA unavailable", err)
	}
}

// Proves: CONTROLLER-47, TRUST-48
func TestDownloadReportsWhereARedirectEnded(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bytes from the CDN"))
	}))
	defer target.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/cdn/file.tar.gz", http.StatusFound)
	}))
	defer origin.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: origin.Certificate().Raw})
	u, err := url.Parse(origin.URL + "/file.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	var output bytes.Buffer
	refusal := errors.New("refused by the hook")
	_, err = downloadFrom(t.Context(), u, &output, nil, ca, func(final *url.URL) error { seen = final.String(); return refusal })
	if err != refusal || output.Len() != 0 || seen != target.URL+"/cdn/file.tar.gz" {
		t.Fatalf("the hook saw %q and %d bytes were read: %v", seen, output.Len(), err)
	}
	final, err := downloadFrom(t.Context(), u, &output, nil, ca, func(*url.URL) error { return nil })
	if err != nil || final.String() != target.URL+"/cdn/file.tar.gz" || output.String() != "bytes from the CDN" {
		t.Fatalf("%v %v %q", final, err, output.String())
	}
}

// Proves: CONTROLLER-38, CONTROLLER-40, OUTPUT-2, OUTPUT-3
func TestPreparationRetry(t *testing.T) {
	for _, output := range []string{"text", "json"} {
		var out, stderr bytes.Buffer
		c := command{App: App{Out: &out, Err: &stderr}, path: "controller prepare", options: options{output: output, kind: "OpenShiftCluster", name: "lab", bindings: true}}
		err := c.acquisitionFailure("test", errors.New("trust.content-unavailable: cannot extract installer: TLS verification failed"))
		if code := c.report(err); code != 1 {
			t.Fatalf("exit %d", code)
		}
		want := "bootwright controller prepare --context test --kind 'OpenShiftCluster' --name 'lab' --with-bindings --dry-run"
		if output == "json" && (stderr.Len() != 0 || !json.Valid(out.Bytes())) || output == "text" && out.Len() != 0 {
			t.Fatalf("wrong streams: %q %q", out.String(), stderr.String())
		}
		msg := out.String() + stderr.String()
		if !strings.Contains(msg, want) || !strings.Contains(msg, "TLS verification failed") || strings.Contains(msg, "--yes") {
			t.Fatal(msg)
		}
	}
}
