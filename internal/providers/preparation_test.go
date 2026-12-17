package providers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: CONTROLLER-38, CONTROLLER-39, CONTROLLER-40, CLI-39
func TestAcquireClientsAndExtract(t *testing.T) {
	ctx := t.Context()
	rt, _ := cloudRuntime(t)
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "lab", nil)
	if err != nil {
		t.Fatal(err)
	}
	const v = "4.22.22"
	clients, ok := rt.acquisition(toolPolicy{}, "openshift-clients", v, "")
	if !ok || !strings.HasSuffix(clients.Source, "/openshift-client-linux-"+v+".tar.gz") {
		t.Fatal(clients)
	}
	req, _ := http.NewRequest("GET", clients.Source, nil)
	if u, e := clients.Proxy(req); e != nil || u == nil {
		t.Fatal("missing proxy")
	}
	clients.noProxy = req.URL.Hostname()
	if u, e := clients.Proxy(req); e != nil || u != nil {
		t.Fatal("ignored direct destination")
	}
	fips, ok := rt.acquisition(toolPolicy{}, "openshift-install-fips", v, "")
	if !ok || fips.PullSecret == "" || !strings.HasSuffix(fips.Source, release42222) {
		t.Fatal(fips)
	}
	if _, ok = rt.acquisition(toolPolicy{Revoked: []string{release42222}}, "openshift-install-fips", v, ""); ok {
		t.Fatal("revoked release image")
	}
	exe, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	ar := tar.NewWriter(gz)
	for _, name := range []string{"oc", "kubectl"} {
		if err = ar.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(exe))}); err != nil {
			t.Fatal(err)
		}
		if _, err = ar.Write(exe); err != nil {
			t.Fatal(err)
		}
	}
	if err = ar.Close(); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	fetch := func(_ context.Context, a Acquisition, ca []byte, w io.Writer) error {
		_, err := w.Write(archive.Bytes())
		return err
	}
	if clients.acquire(ctx, store, active, toolPolicy{}, fetch, nil) == nil {
		t.Fatal("accepted changed archive")
	}
	clients.SHA256 = fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	revoked := toolPolicy{Revoked: []string{fmt.Sprintf("%x", sha256.Sum256(exe))}}
	if clients.acquire(ctx, store, active, revoked, fetch, nil) == nil {
		t.Fatal("accepted revoked member")
	}
	if _, err = store.CatalogPin("openshift-clients", v); !os.IsNotExist(err) {
		t.Fatal("published failed import")
	}
	if err = clients.acquire(ctx, store, active, toolPolicy{}, fetch, nil); err != nil {
		t.Fatal(err)
	}
	plan := Preparation{Artifacts: []Acquisition{clients, fips}}
	if plan.CheckAccess(active) == nil {
		t.Fatal("missed absent credential before installation")
	}
	if err = fips.acquire(ctx, store, active, toolPolicy{}, nil, nil); err == nil {
		t.Fatal("missing pull secret")
	}
	secret := []byte(`{"auths":{}}`)
	if _, err = active.Set(fips.PullSecret, &api.SecretSpec{Type: "dockerConfigJson"}, "", "", secret, "", false); err != nil {
		t.Fatal(err)
	}
	if err = plan.CheckAccess(active); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	extract := func(_ context.Context, oc, image string, access runner.ReleaseAccess, w io.Writer) error {
		attempts++
		if !strings.HasSuffix(oc, "/oc") || image != fips.Source || !bytes.Equal(access.Pull, secret) || access.Proxy == "" {
			t.Fatal("wrong installer inputs")
		}
		if attempts == 1 {
			return errors.New("interrupted")
		}
		_, err := w.Write(exe)
		return err
	}
	if fips.acquire(ctx, store, active, toolPolicy{}, nil, extract) == nil {
		t.Fatal("interrupted extraction")
	}
	if _, err = store.CatalogPin("openshift-install-fips", v); !os.IsNotExist(err) {
		t.Fatal("partial installer published")
	}
	if err = fips.acquire(ctx, store, active, toolPolicy{}, nil, extract); err != nil {
		t.Fatal(err)
	}
	// A retry now reuses both entries and needs no registry access.
	check := CheckTools(ctx, store, active, rt.b, rt.op, &engine.State{}, func(string, bool, string, string) {})
	for _, a := range check.Artifacts {
		if a.Name == clients.Name || a.Name == fips.Name {
			t.Fatal("planned duplicate")
		}
	}
	for _, route := range rt.b.ImageSources {
		for _, src := range route {
			if src.Origin == "quay.io/openshift-release-dev" {
				src.Attempts[0].Repository = "mirror.example.test/releases"
			}
		}
	}
	if _, ok = rt.acquisition(toolPolicy{}, "openshift-install-fips", v, ""); ok {
		t.Fatal("bypassed declared mirror route")
	}
}

// Proves: CONTROLLER-20, CONTROLLER-34, CONTROLLER-39
func TestToolAcquisitionPolicy(t *testing.T) {
	rt, _ := cloudRuntime(t)
	releases := map[string]string{"helm-4.2.9": "", "helm-4.2.10": "", "helm-4.3.1": "", "helm-4.99.1": ""}
	for selector, expected := range map[string]string{"4": "4.3.1", "4.2": "4.2.10", "4.2.9": "4.2.9", "4.2.11": ""} {
		if got := workspace.RendererDownload("helm", selector, releases); got != expected {
			t.Errorf("selector %s got %s, want %s", selector, got, expected)
		}
	}
	for name, hash := range vendorDigests {
		tool, v := splitDownload(name)
		if _, ok := rt.acquisition(toolPolicy{Revoked: []string{hash}}, tool, v, ""); ok {
			t.Fatal("revoked", name)
		}
		if a, ok := rt.acquisition(toolPolicy{}, tool, v, ""); !ok || a.SHA256 != hash {
			t.Fatal("invalid default", name)
		}
	}
	if _, ok := rt.acquisition(toolPolicy{}, "openshift-clients", "4.22.80", ""); ok {
		t.Fatal("unapproved patch")
	}
	approved := strings.Repeat("a", 64)
	p := toolPolicy{Downloads: map[string]string{"openshift-clients-4.22.80": approved}}
	if a, ok := rt.acquisition(p, "openshift-clients", "4.22.80", ""); !ok || a.SHA256 != approved {
		t.Fatal("approved patch")
	}
}

// Proves: CONTROLLER-18, CONTROLLER-34, CONTROLLER-39
func TestOCMirrorIsApprovedByNameAndDigest(t *testing.T) {
	rt, _ := cloudRuntime(t)
	if _, ok := rt.acquisition(toolPolicy{}, "oc-mirror", "4.22.22", ""); ok {
		t.Fatal("approved an archive with no recorded digest")
	}
	approved := strings.Repeat("a", 64)
	policy := toolPolicy{Downloads: map[string]string{"oc-mirror-4.22.22": approved}}
	a, ok := rt.acquisition(policy, "oc-mirror", "4.22.22", "")
	if !ok || a.SHA256 != approved || a.Name != "oc-mirror-4.22.22" || a.Source != "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/4.22.22/oc-mirror.tar.gz" {
		t.Fatalf("%+v", a)
	}
	if _, ok = rt.acquisition(toolPolicy{Downloads: policy.Downloads, Revoked: []string{approved}}, "oc-mirror", "4.22.22", ""); ok {
		t.Fatal("revoked archive")
	}
	if artifact, ok := workspace.ClientArtifact("oc-mirror"); !ok || artifact != "oc-mirror" {
		t.Fatal("the catalog does not know the executable")
	}
}
