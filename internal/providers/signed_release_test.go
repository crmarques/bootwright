package providers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/toolpolicy/signertest"
	"github.com/crmarques/bootwright/internal/workspace"
)

// releaseText is a synthetic release.txt in the layout that oc adm release
// info writes and the vendor publishes beside the client archives.
func releaseText(version, pull, digest string) []byte {
	return []byte("Client tools for OpenShift\n--------------------------\n\n" +
		"These archives contain the client tooling for OpenShift.\n\n" +
		"Name:           " + version + "\n" +
		"Digest:         " + digest + "\n" +
		"Created:        2026-01-01T00:00:00Z\n" +
		"OS/Arch:        linux/amd64\n" +
		"Manifests:      700\n\n" +
		"Pull From: " + pull + "\n\n" +
		"Release Metadata:\n  Version:  " + version + "\n  Metadata:\n    url: https://errata.example.com/1\n\n" +
		"Component Versions:\n  kubernetes 1.35.0\n\n" +
		"Images:\n  NAME   DIGEST\n  cli    sha256:" + strings.Repeat("c", 64) + "\n")
}

// Proves: CONTROLLER-40, CONTROLLER-53, TRUST-48, TRUST-49, CONTROLLER-S28, CONTROLLER-S29
func TestSignedReleaseImage(t *testing.T) {
	signertest.Require(t)
	ctx := t.Context()
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	const v = "4.22.22"
	image := strings.Repeat("d", 64)
	pull := releaseRepository + "@sha256:" + image
	installer, _ := toolpolicy.VendorURL("openshift-install", v)
	dir := installer[:strings.LastIndexByte(installer, '/')+1]
	clientSource, _ := toolpolicy.VendorURL("openshift-clients", v)
	archive := clientArchive(t, "/usr/bin/true")
	exe, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	signed := toolpolicy.Signer{Tools: []string{"openshift-clients", "openshift-install"}, SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"}}
	listOf := func(release []byte, version string) []byte {
		return []byte(sum(archive) + "  openshift-client-linux-" + version + ".tar.gz\n" + sum([]byte("installer")) + "  openshift-install-linux-" + version + ".tar.gz\n" + sum(release) + "  release.txt\n")
	}
	good := releaseText(v, pull, "sha256:"+image)
	rt, _ := cloudRuntime(t)

	t.Run("approval order", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		a, ok := rt.acquisition(policy, "openshift-install-fips", v, "")
		if !ok || a.Approval != toolpolicy.ApprovalSigner || a.Signer != "redhat" || a.Fingerprint != vendor.Fingerprint || a.Source != releaseRepository || a.PullSecret == "" {
			t.Fatalf("a covering signer did not approve the release image: %+v", a)
		}
		explicit := strings.Repeat("e", 64)
		policy.ReleaseImages = map[string]string{v: explicit}
		if a, ok = rt.acquisition(policy, "openshift-install-fips", v, ""); !ok || a.Approval != toolpolicy.ApprovalDigest || a.Source != releaseRepository+"@sha256:"+explicit {
			t.Fatalf("an explicit releaseImages entry did not decide first: %+v", a)
		}
		policy.Revoked = []string{explicit}
		if _, ok = rt.acquisition(policy, "openshift-install-fips", v, ""); ok {
			t.Fatal("a revoked explicit release image fell through to the signer")
		}
		if got := unapprovedRemedy(policy, "openshift-install-fips", v); !strings.Contains(got, "is revoked") {
			t.Fatal(got)
		}
		perFile := trustSigner(t, vendor, toolpolicy.Signer{Tools: signed.Tools, PerFile: &toolpolicy.PerFile{Suffix: ".asc"}})
		if _, ok = rt.acquisition(perFile, "openshift-install-fips", v, ""); ok {
			t.Fatal("a per-file signer approved a release image that no list names")
		}
		clientsOnly := trustSigner(t, vendor, toolpolicy.Signer{SignedList: signed.SignedList})
		if _, ok = rt.acquisition(clientsOnly, "openshift-install-fips", v, ""); ok {
			t.Fatal("a signer without openshift-install approved a release image")
		}
		got := unapprovedRemedy(clientsOnly, "openshift-install-fips", v)
		for _, want := range []string{"controller trust release-image set", "controller trust signer add", "covers openshift-install", "catalog artifact add --name openshift-install-fips-" + v} {
			if !strings.Contains(got, want) {
				t.Errorf("remedy %q lacks %q", got, want)
			}
		}
	})

	// Proves: CONTROLLER-37
	t.Run("check reports the extraction as ready for preparation", func(t *testing.T) {
		trustSigner(t, vendor, signed)
		store := workspace.Store{Root: t.TempDir(), Account: "tester"}
		active, err := store.Init(ctx, "lab", nil)
		if err != nil {
			t.Fatal(err)
		}
		label := "openshift-install-fips/" + v
		var remedy string
		reported := false
		plan := CheckTools(ctx, store, active, rt.b, rt.op, &engine.State{}, func(l string, ok bool, _, r string) {
			if l == label {
				reported, remedy = !ok, r
			}
		})
		if !reported || !plan.CanPrepare(label) || !strings.Contains(remedy, "release.txt signed by signer redhat") {
			t.Fatalf("check did not report %s as NEED from the signer: %q, blocked %v", label, remedy, plan.Blocked)
		}
	})

	type result struct {
		err       error
		fetched   []string
		images    []string
		artifacts []workspace.Artifact
		store     workspace.Store
	}
	redirects := map[string]string{}
	run := func(t *testing.T, policy toolpolicy.Policy, files map[string][]byte) result {
		t.Helper()
		a, ok := rt.acquisition(policy, "openshift-install-fips", v, "")
		if !ok {
			t.Fatalf("not approved: %+v", a)
		}
		store := workspace.Store{Root: t.TempDir(), Account: "tester"}
		active, err := store.Init(ctx, "lab", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = active.Set(a.PullSecret, &api.SecretSpec{Type: "dockerConfigJson"}, "", "", []byte(`{"auths":{}}`), "", false); err != nil {
			t.Fatal(err)
		}
		clients := Acquisition{Name: "openshift-clients-" + v, Action: "download", Source: clientSource, SHA256: sum(archive), Approval: toolpolicy.ApprovalDigest, family: "openshift-clients", version: v}
		serve := func(_ context.Context, _ Acquisition, _ []byte, w io.Writer) (string, error) {
			_, err := w.Write(archive)
			return clientSource, err
		}
		if err = clients.acquire(ctx, store, active, toolpolicy.Policy{}, serve, nil); err != nil {
			t.Fatal(err)
		}
		var r result
		r.store = store
		fetch := func(_ context.Context, a Acquisition, _ []byte, w io.Writer) (string, error) {
			r.fetched = append(r.fetched, a.Source)
			final := a.Source
			if to, ok := redirects[a.Source]; ok {
				final = to
			}
			u, err := url.Parse(final)
			if err != nil {
				t.Fatal(err)
			}
			if err = a.Reached(u); err != nil {
				return "", err
			}
			data, ok := files[a.Source]
			if !ok {
				return "", errors.New("not found")
			}
			_, err = w.Write(data)
			return final, err
		}
		extract := func(_ context.Context, oc, ref string, _ runner.ReleaseAccess, w io.Writer) error {
			r.images = append(r.images, ref)
			_, err := w.Write(exe)
			return err
		}
		r.err = a.acquire(ctx, store, active, policy, fetch, extract)
		all, err := store.Artifacts(false)
		if err != nil {
			t.Fatal(err)
		}
		for _, artifact := range all {
			if artifact.Name != clients.Name {
				r.artifacts = append(r.artifacts, artifact)
			}
		}
		return r
	}
	served := func(list, release []byte) map[string][]byte {
		return map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), dir + "release.txt": release}
	}
	refused := func(t *testing.T, r result, code, says string) {
		t.Helper()
		if errorCode(r.err) != code || len(r.artifacts) != 0 || len(r.images) != 0 {
			t.Fatalf("want %s with nothing pulled or admitted, got %v, pulled %v, %d artifacts", code, r.err, r.images, len(r.artifacts))
		}
		if !strings.Contains(r.err.Error(), says) || !strings.Contains(r.err.Error(), "openshift-install-fips-"+v) {
			t.Fatalf("%v does not name %q and the artifact", r.err, says)
		}
		if strings.Contains(r.err.Error(), "Pull From: ") {
			t.Fatalf("the error repeats release.txt: %v", r.err)
		}
	}

	t.Run("the signed release.txt approves its image", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		list := listOf(good, v)
		r := run(t, policy, served(list, good))
		if r.err != nil || len(r.artifacts) != 1 {
			t.Fatalf("%v %+v", r.err, r.artifacts)
		}
		if strings.Join(r.fetched, " ") != dir+"sha256sum.txt.gpg "+dir+"release.txt" || len(r.images) != 1 || r.images[0] != pull {
			t.Fatalf("fetched %v and pulled %v", r.fetched, r.images)
		}
		p := r.artifacts[0].Provenance
		if p == nil || p.Approval != toolpolicy.ApprovalSigner || p.Signer != "redhat" || p.Fingerprint != vendor.Fingerprint || p.File != "release.txt" ||
			p.ReleaseImage != image || p.ReleaseSHA256 != sum(good) || !bytes.Equal(p.Release, good) || !bytes.Equal(p.ChecksumList, list) || len(p.Fetched) != 2 {
			t.Fatalf("provenance %+v", p)
		}
		entry := r.artifacts[0]
		if entry.Origin != pull {
			t.Fatalf("recorded source %s", entry.Origin)
		}
		if note, err := p.Recheck(ctx, policy, entry.Name, entry.Origin, entry.Digest, ""); note != "" || err != nil {
			t.Fatalf("Recheck = %q, %v", note, err)
		}
		if summary := p.Summary(); summary.Release != nil || summary.ReleaseImage != image {
			t.Fatalf("summary %+v", summary)
		}
		tampered := *p
		tampered.Release = bytes.Replace(bytes.Clone(good), []byte(image), []byte(strings.Repeat("f", 64)), -1)
		if _, err := tampered.Recheck(ctx, policy, entry.Name, entry.Origin, entry.Digest, ""); errorCode(err) != "trust.provenance-changed" {
			t.Fatalf("a changed recorded release.txt: %v", err)
		}
		tampered = *p
		tampered.ReleaseImage = strings.Repeat("f", 64)
		if _, err := tampered.Recheck(ctx, policy, entry.Name, entry.Origin, entry.Digest, ""); errorCode(err) != "trust.provenance-changed" {
			t.Fatalf("another recorded release image digest: %v", err)
		}
		// The genuine record of one release never vouches for an entry of
		// another name or source (TRUST-49).
		for name, under := range map[string][2]string{
			"another version's name": {"openshift-install-fips-4.21.0", entry.Origin},
			"not a FIPS installer":   {"openshift-clients-" + v, entry.Origin},
			"another source":         {entry.Name, releaseRepository + "@sha256:" + strings.Repeat("f", 64)},
			"a tag as source":        {entry.Name, releaseRepository + ":" + v},
		} {
			if _, err := p.Recheck(ctx, policy, under[0], under[1], entry.Digest, ""); errorCode(err) != "trust.provenance-changed" {
				t.Errorf("%s: %v", name, err)
			}
		}
		// Proves: CONTROLLER-20
		pin, err := r.store.CatalogPin("openshift-install-fips", v)
		if err != nil || pin.ApprovedSHA256 != image || blockedPin(policy, pin) {
			t.Fatalf("pin %+v, %v", pin, err)
		}
		if !blockedPin(toolpolicy.Policy{Revoked: []string{image}}, pin) {
			t.Fatal("a revoked release image did not block the installer extracted from it")
		}
	})

	bad := map[string]struct {
		list, release []byte
		says          string
	}{
		"release.txt differs from its line": {listOf(good, v), releaseText(v, releaseRepository+"@sha256:"+strings.Repeat("f", 64), "sha256:"+strings.Repeat("f", 64)), "differs from its line"},
		"no line names release.txt":         {[]byte(sum(archive) + "  openshift-client-linux-" + v + ".tar.gz\n"), good, "does not name release.txt"},
		"the list of another version":       {listOf(good, "4.22.2"), good, "names no file of version " + v},
		"two Pull From lines": func() (c struct {
			list, release []byte
			says          string
		}) {
			c.release = append(bytes.Clone(good), []byte("Pull From: "+pull+"\n")...)
			c.list, c.says = listOf(c.release, v), "exactly one Pull From line"
			return
		}(),
	}
	for name, release := range map[string][]byte{
		"a tag in place of a digest": releaseText(v, releaseRepository+":"+v+"-x86_64", "sha256:"+image),
		"another algorithm":          releaseText(v, releaseRepository+"@sha512:"+image, "sha256:"+image),
		"another repository":         releaseText(v, "registry.example.com/ocp/release@sha256:"+image, "sha256:"+image),
		"a disagreeing Digest line":  releaseText(v, pull, "sha256:"+strings.Repeat("f", 64)),
		"another release's name":     releaseText("4.22.21", pull, "sha256:"+image),
	} {
		bad[name] = struct {
			list, release []byte
			says          string
		}{listOf(release, v), release, "release.txt"}
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			refused(t, run(t, trustSigner(t, vendor, signed), served(c.list, c.release)), "trust.signature-failed", c.says)
		})
	}

	t.Run("a revoked release image refuses a good signature", func(t *testing.T) {
		r := run(t, trustSigner(t, vendor, signed, image), served(listOf(good, v), good))
		refused(t, r, "trust.content-unavailable", "revoked release image")
	})

	t.Run("a revoked release.txt refuses before it is fetched", func(t *testing.T) {
		r := run(t, trustSigner(t, vendor, signed, sum(good)), served(listOf(good, v), good))
		refused(t, r, "trust.content-unavailable", "for release.txt")
		if len(r.fetched) != 1 {
			t.Fatalf("fetched %v", r.fetched)
		}
	})

	t.Run("a releaseImages entry added since the review decides first", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		a, _ := rt.acquisition(policy, "openshift-install-fips", v, "")
		policy.ReleaseImages = map[string]string{v: strings.Repeat("e", 64)}
		fetched := 0
		err := a.acquire(ctx, workspace.Store{Root: t.TempDir()}, workspace.Context{}, policy, func(context.Context, Acquisition, []byte, io.Writer) (string, error) {
			fetched++
			return "", errors.New("not found")
		}, nil)
		if errorCode(err) != "trust.content-unavailable" || fetched != 0 || !strings.Contains(err.Error(), "releaseImages entry") {
			t.Fatalf("the signer still decided: %v after %d fetches", err, fetched)
		}
	})

	t.Run("a redirect outside the signer's origins", func(t *testing.T) {
		defer clear(redirects)
		redirects[dir+"release.txt"] = "https://cdn.example.com/release.txt"
		r := run(t, trustSigner(t, vendor, signed), served(listOf(good, v), good))
		refused(t, r, "trust.signature-failed", "redirected to cdn.example.com")
	})
}

// Proves: CONTROLLER-53
func TestReleaseImageGrammar(t *testing.T) {
	image := strings.Repeat("a", 64)
	pull := releaseRepository + "@sha256:" + image
	if got, err := toolpolicy.ReleaseImage(releaseText("4.22.22", pull, "sha256:"+image), releaseRepository, "4.22.22"); err != nil || got != image {
		t.Fatalf("%q %v", got, err)
	}
	minimal := []byte("Name: 4.22.22\nPull From:\t" + pull + "  \n")
	if got, err := toolpolicy.ReleaseImage(minimal, releaseRepository, "4.22.22"); err != nil || got != image {
		t.Fatalf("a release.txt without a Digest line: %q %v", got, err)
	}
	if releaseRepository != toolpolicy.ReleaseRepository {
		t.Fatal("the release repository differs between packages")
	}
	for name, text := range map[string]string{
		"no Name line":         "Pull From: " + pull + "\n",
		"two Name lines":       "Name: 4.22.22\nName: 4.22.22\nPull From: " + pull + "\n",
		"no Pull From line":    "Name: 4.22.22\n",
		"indented only":        "  Pull From: " + pull + "\n",
		"two Pull From lines":  "Pull From: " + pull + "\nPull From: " + pull + "\n",
		"a tag":                "Pull From: " + releaseRepository + ":4.22.22-x86_64\n",
		"short digest":         "Pull From: " + pull[:len(pull)-1] + "\n",
		"upper-case digest":    "Pull From: " + releaseRepository + "@sha256:" + strings.Repeat("A", 64) + "\n",
		"two digests":          "Pull From: " + pull + "@sha256:" + image + "\n",
		"trailing word":        "Pull From: " + pull + " extra\n",
		"carriage return":      "Pull From: " + pull + "\r\n",
		"two Digest lines":     "Pull From: " + pull + "\nDigest: sha256:" + image + "\nDigest: sha256:" + image + "\n",
		"Digest without algo":  "Pull From: " + pull + "\nDigest: " + image + "\n",
		"another release name": "Name: 4.22.23\nPull From: " + pull + "\n",
	} {
		if _, err := toolpolicy.ReleaseImage([]byte(text), releaseRepository, "4.22.22"); errorCode(err) != "trust.signature-failed" || toolpolicy.FailedCheck(err) == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}
