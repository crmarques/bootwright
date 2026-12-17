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
	"github.com/crmarques/bootwright/internal/toolpolicy"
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
	release := strings.Repeat("e", 64)
	approvals := toolpolicy.Policy{Downloads: map[string]string{"openshift-clients-" + v: strings.Repeat("a", 64)}, ReleaseImages: map[string]string{v: release}}
	clients, ok := rt.acquisition(approvals, "openshift-clients", v, "")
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
	fips, ok := rt.acquisition(approvals, "openshift-install-fips", v, "")
	if !ok || fips.PullSecret == "" || !strings.HasSuffix(fips.Source, release) || fips.Approval != toolpolicy.ApprovalDigest {
		t.Fatal(fips)
	}
	if _, ok = rt.acquisition(toolpolicy.Policy{ReleaseImages: approvals.ReleaseImages, Revoked: []string{release}}, "openshift-install-fips", v, ""); ok {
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
	fetch := func(_ context.Context, a Acquisition, ca []byte, w io.Writer) (string, error) {
		_, err := w.Write(archive.Bytes())
		return a.Source, err
	}
	if clients.acquire(ctx, store, active, toolpolicy.Policy{}, fetch, nil) == nil {
		t.Fatal("accepted changed archive")
	}
	clients.SHA256 = fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	revoked := toolpolicy.Policy{Revoked: []string{fmt.Sprintf("%x", sha256.Sum256(exe))}}
	if clients.acquire(ctx, store, active, revoked, fetch, nil) == nil {
		t.Fatal("accepted revoked member")
	}
	if _, err = store.CatalogPin("openshift-clients", v); !os.IsNotExist(err) {
		t.Fatal("published failed import")
	}
	if err = clients.acquire(ctx, store, active, toolpolicy.Policy{}, fetch, nil); err != nil {
		t.Fatal(err)
	}
	plan := Preparation{Artifacts: []Acquisition{clients, fips}}
	releaseOnly := toolpolicy.Policy{ReleaseImages: approvals.ReleaseImages}
	// Proves: CONTROLLER-40
	if err = fips.acquire(ctx, store, active, toolpolicy.Policy{ReleaseImages: map[string]string{v: strings.Repeat("f", 64)}}, nil, nil); err == nil || !strings.Contains(err.Error(), "changed since the review") {
		t.Fatalf("a releaseImages digest changed since the review: %v", err)
	}
	if plan.CheckAccess(active) == nil {
		t.Fatal("missed absent credential before installation")
	}
	if err = fips.acquire(ctx, store, active, releaseOnly, nil, nil); err == nil {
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
	if fips.acquire(ctx, store, active, releaseOnly, nil, extract) == nil {
		t.Fatal("interrupted extraction")
	}
	if _, err = store.CatalogPin("openshift-install-fips", v); !os.IsNotExist(err) {
		t.Fatal("partial installer published")
	}
	if err = fips.acquire(ctx, store, active, releaseOnly, nil, extract); err != nil {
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
	if _, ok = rt.acquisition(approvals, "openshift-install-fips", v, ""); ok {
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
	approved := strings.Repeat("a", 64)
	p := toolpolicy.Policy{Downloads: map[string]string{"openshift-clients-4.22.80": approved}}
	if a, ok := rt.acquisition(p, "openshift-clients", "4.22.80", ""); !ok || a.SHA256 != approved || a.Approval != toolpolicy.ApprovalDigest {
		t.Fatal("approved patch")
	}
	p.Revoked = []string{approved}
	if _, ok := rt.acquisition(p, "openshift-clients", "4.22.80", ""); ok {
		t.Fatal("a revoked digest approved a download")
	}
}

// Proves: CONTROLLER-37
func TestBlockedLineEndsEachSentenceOnce(t *testing.T) {
	for problem, want := range map[string]string{
		"helm-4.3.10 catalog metadata is invalid or unreadable.": "release targets — helm-4.3.10 catalog metadata is invalid or unreadable. Run bootwright catalog verify.",
		"catalog artifact missing":                               "release targets — catalog artifact missing. Run bootwright catalog verify.",
	} {
		if got := blockedLine("release targets", problem, "Run bootwright catalog verify."); got != want {
			t.Errorf("%q", got)
		}
	}
	if got := blockedLine("tool", "unsafe executable", ""); got != "tool — unsafe executable." {
		t.Errorf("%q", got)
	}
}

// Proves: TRUST-12, CONTROLLER-39
// A fresh controller trusts no download: the build holds no digest, so an
// absent tools.json approves no family at the build's default versions.
func TestTheBuildApprovesNothing(t *testing.T) {
	rt, _ := cloudRuntime(t)
	for tool, version := range map[string]string{
		"helm": workspace.ClientDefault("helm"), "kustomize": workspace.ClientDefault("kustomize"),
		"virtctl": workspace.ClientDefault("virtctl"), "openshift-clients": "4.22.22",
		"openshift-install": "4.22.22", "oc-mirror": "4.22.22", "openshift-install-fips": "4.22.22",
	} {
		if a, ok := rt.acquisition(toolpolicy.Policy{}, tool, version, ""); ok {
			t.Errorf("%s-%s approved by the build: %+v", tool, version, a)
		}
	}
}

// Proves: TRUST-47, CONTROLLER-39, TRUST-S16
// A signer approves only its families on its origins, and a downloads
// digest comes before it.
func TestSignerScopeDecidesApproval(t *testing.T) {
	rt, _ := cloudRuntime(t)
	const fpr = "A1B2C3D4E5F60718293A4B5C6D7E8F9001122334"
	policy := toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"redhat": {
		KeyFile: toolpolicy.KeyFile("redhat"), Fingerprint: fpr,
		Tools: []string{"openshift-clients", "oc-mirror"}, Origins: []string{"mirror.openshift.com"},
		SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"},
	}}}
	a, ok := rt.acquisition(policy, "openshift-clients", "4.22.23", "")
	if !ok || a.Approval != toolpolicy.ApprovalSigner || a.Signer != "redhat" || a.Fingerprint != fpr || a.SHA256 != "" {
		t.Fatalf("the signer did not approve its family: %+v", a)
	}
	for _, tool := range []string{"openshift-install", "helm", "kustomize", "virtctl", "openshift-install-fips"} {
		if a, ok := rt.acquisition(policy, tool, "4.3.10", ""); ok {
			t.Errorf("the signer approved %s: %+v", tool, a)
		}
	}
	if got := unapprovedRemedy(policy, "helm", "4.3.10"); !strings.Contains(got, "helm-4.3.10") || !strings.Contains(got, "get.helm.sh") ||
		!strings.Contains(got, "controller trust approve") || !strings.Contains(got, "controller trust signer add") || !strings.Contains(got, "catalog artifact add") {
		t.Fatal(got)
	}
	digest := strings.Repeat("b", 64)
	policy.Downloads = map[string]string{"openshift-clients-4.22.23": digest}
	if a, ok = rt.acquisition(policy, "openshift-clients", "4.22.23", ""); !ok || a.Approval != toolpolicy.ApprovalDigest || a.SHA256 != digest {
		t.Fatalf("a downloads digest did not come before the signer: %+v", a)
	}
	policy.Revoked = []string{digest}
	if _, ok = rt.acquisition(policy, "openshift-clients", "4.22.23", ""); ok {
		t.Fatal("a revoked downloads digest fell through to the signer")
	}
}

// Proves: CONTROLLER-18, CONTROLLER-34, CONTROLLER-39
func TestOCMirrorIsApprovedByNameAndDigest(t *testing.T) {
	rt, _ := cloudRuntime(t)
	if _, ok := rt.acquisition(toolpolicy.Policy{}, "oc-mirror", "4.22.22", ""); ok {
		t.Fatal("approved an archive with no recorded digest")
	}
	approved := strings.Repeat("a", 64)
	policy := toolpolicy.Policy{Downloads: map[string]string{"oc-mirror-4.22.22": approved}}
	a, ok := rt.acquisition(policy, "oc-mirror", "4.22.22", "")
	if !ok || a.SHA256 != approved || a.Name != "oc-mirror-4.22.22" || a.Source != "https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/4.22.22/oc-mirror.tar.gz" {
		t.Fatalf("%+v", a)
	}
	if _, ok = rt.acquisition(toolpolicy.Policy{Downloads: policy.Downloads, Revoked: []string{approved}}, "oc-mirror", "4.22.22", ""); ok {
		t.Fatal("revoked archive")
	}
	if artifact, ok := workspace.ClientArtifact("oc-mirror"); !ok || artifact != "oc-mirror" {
		t.Fatal("the catalog does not know the executable")
	}
}
