package providers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/toolpolicy/signertest"
	"github.com/crmarques/bootwright/internal/workspace"
)

func errorCode(err error) string {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if c, ok := diagnostics.Carried(e); ok {
			return c
		}
	}
	return ""
}

func clientArchive(t *testing.T, executable string) []byte {
	t.Helper()
	return toolArchive(t, executable, "oc", "kubectl")
}

func toolArchive(t *testing.T, executable string, names ...string) []byte {
	t.Helper()
	exe, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	ar := tar.NewWriter(gz)
	for _, name := range names {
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
	return archive.Bytes()
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// trustSigner writes a sandboxed tools.json that declares one signer for
// the OpenShift clients on the vendor's mirror, and its key file.
func trustSigner(t *testing.T, key *signertest.Signer, s toolpolicy.Signer, revoked ...string) toolpolicy.Policy {
	t.Helper()
	root := protected.Sandbox(t)
	s.KeyFile, s.Fingerprint = toolpolicy.KeyFile("redhat"), key.Fingerprint
	if s.Tools == nil {
		s.Tools = []string{"oc-mirror", "openshift-clients"}
	}
	s.Origins = append([]string{"mirror.openshift.com"}, s.Origins...)
	data, err := toolpolicy.Encode(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"redhat": s}, Revoked: revoked})
	if err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(root, toolpolicy.SignerDir)
	if err = os.MkdirAll(keys, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(keys, "redhat.asc"), key.Armored, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, toolpolicy.File), data, 0644); err != nil {
		t.Fatal(err)
	}
	policy, err := toolpolicy.Read()
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

// Proves: CONTROLLER-47, TRUST-47, TRUST-48, TRUST-S15, TRUST-S17, TRUST-S18
func TestSignedPreparation(t *testing.T) {
	signertest.Require(t)
	ctx := t.Context()
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	other := signertest.New(t, "Other <other@example.com>", signertest.Options{})
	const version = "4.22.23"
	source, _ := toolpolicy.VendorURL("openshift-clients", version)
	dir := source[:strings.LastIndexByte(source, '/')+1]
	file := source[len(dir):]
	archive := clientArchive(t, "/usr/bin/true")
	list := []byte(sum([]byte("installer")) + "  openshift-install-linux-" + version + ".tar.gz\n" + sum(archive) + "  " + file + "\n")
	signed := toolpolicy.Signer{SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"}}
	detached := toolpolicy.Signer{ChecksumList: &toolpolicy.ChecksumList{File: "sha256sum.txt", Signature: "sha256sum.txt.asc"}}
	perFile := toolpolicy.Signer{PerFile: &toolpolicy.PerFile{Suffix: ".asc"}}

	type result struct {
		err       error
		fetched   []string
		artifacts []workspace.Artifact
	}
	var acquireAs func(t *testing.T, policy toolpolicy.Policy, files map[string][]byte, a Acquisition) result
	redirects := map[string]string{}
	acquire := func(t *testing.T, policy toolpolicy.Policy, files map[string][]byte, fingerprint string) result {
		t.Helper()
		return acquireAs(t, policy, files, Acquisition{Name: "openshift-clients-" + version, Action: "download", Source: source, Approval: toolpolicy.ApprovalSigner, Signer: "redhat", Fingerprint: fingerprint, family: "openshift-clients", version: version})
	}
	acquireAs = func(t *testing.T, policy toolpolicy.Policy, files map[string][]byte, a Acquisition) result {
		t.Helper()
		store := workspace.Store{Root: t.TempDir(), Account: "tester"}
		active, err := store.Init(ctx, "lab", nil)
		if err != nil {
			t.Fatal(err)
		}
		var r result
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
		r.err = a.acquire(ctx, store, active, policy, fetch, nil)
		if r.artifacts, err = store.Artifacts(false); err != nil {
			t.Fatal(err)
		}
		return r
	}
	refused := func(t *testing.T, r result, code string) {
		t.Helper()
		if errorCode(r.err) != code || len(r.artifacts) != 0 {
			t.Fatalf("want %s and nothing admitted, got %v and %d artifacts", code, r.err, len(r.artifacts))
		}
		if r.err != nil && strings.Contains(r.err.Error(), "gpgv:") {
			t.Fatalf("the error repeats gpgv output: %v", r.err)
		}
	}

	t.Run("signed list admits the listed file", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		message := vendor.SignMessage(list)
		r := acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": message, dir + "sha256sum.txt": []byte("not read"), source: archive}, vendor.Fingerprint)
		if r.err != nil || len(r.artifacts) != 1 {
			t.Fatalf("%v %+v", r.err, r.artifacts)
		}
		if strings.Join(r.fetched, " ") != dir+"sha256sum.txt.gpg "+source {
			t.Fatalf("fetched %v: the unsigned list or another file was read", r.fetched)
		}
		p := r.artifacts[0].Provenance
		if p == nil || p.Approval != toolpolicy.ApprovalSigner || p.Signer != "redhat" || p.Fingerprint != vendor.Fingerprint || p.Layout != toolpolicy.LayoutSignedList ||
			!bytes.Equal(p.ChecksumList, list) || p.ChecksumListSHA256 != sum(list) || !bytes.Equal(p.Signature, message) || p.SignatureSHA256 != sum(message) || p.File != file {
			t.Fatalf("provenance %+v", p)
		}
		for _, f := range p.Fetched {
			if f.Origin != "mirror.openshift.com" || strings.Contains(f.Path, "?") {
				t.Fatalf("fetched record %+v", f)
			}
		}
		if note, err := p.Recheck(ctx, policy, "", "", r.artifacts[0].Digest, ""); note != "" || err != nil {
			t.Fatalf("Recheck = %q, %v", note, err)
		}
	})

	t.Run("a revoked listed digest wins over a good signature", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed, sum(archive))
		r := acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), source: archive}, vendor.Fingerprint)
		refused(t, r, "trust.content-unavailable")
		if len(r.fetched) != 1 {
			t.Fatalf("downloaded a revoked file: %v", r.fetched)
		}
	})

	bad := map[string]struct {
		message []byte
		archive []byte
	}{
		"another key signed":   {other.SignMessage(list), archive},
		"no line names it":     {vendor.SignMessage(list[:bytes.IndexByte(list, '\n')+1]), archive},
		"two lines name it":    {vendor.SignMessage(append(bytes.Clone(list), list[bytes.IndexByte(list, '\n')+1:]...)), archive},
		"malformed list":       {vendor.SignMessage([]byte("SHA256 (" + file + ") = " + sum(archive) + "\n")), archive},
		"download differs":     {vendor.SignMessage(list), clientArchive(t, "/usr/bin/false")},
		"unsigned list":        {list, archive},
		"larger than one MiB":  {bytes.Repeat([]byte("a"), toolpolicy.MaxLayoutSize+1), archive},
		"detached as a signed": {vendor.Sign(list), archive},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			policy := trustSigner(t, vendor, signed)
			refused(t, acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": c.message, source: c.archive}, vendor.Fingerprint), "trust.signature-failed")
		})
	}

	// Proves: CONTROLLER-34
	t.Run("a signer whose key file went missing approves nothing", func(t *testing.T) {
		trustSigner(t, vendor, signed)
		if err := protected.RemoveInput(toolpolicy.SignerDir + "/redhat.asc"); err != nil {
			t.Fatal(err)
		}
		policy, err := toolpolicy.Read()
		if err != nil {
			t.Fatalf("one missing key refused the whole policy: %v", err)
		}
		r := acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), source: archive}, vendor.Fingerprint)
		refused(t, r, "trust.signature-failed")
		if !strings.Contains(r.err.Error(), "is missing") || len(r.fetched) != 0 {
			t.Fatalf("got %v after fetching %v", r.err, r.fetched)
		}
	})

	// Proves: CONTROLLER-47, TRUST-47, TRUST-48, TRUST-S21
	t.Run("a redirect must end on the signer's origins", func(t *testing.T) {
		defer clear(redirects)
		files := map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), source: archive}
		cdn := "https://cdn.example.com/ocp/" + file + "?token=x"
		redirects[source] = cdn
		r := acquire(t, trustSigner(t, vendor, signed), files, vendor.Fingerprint)
		refused(t, r, "trust.signature-failed")
		if !strings.Contains(r.err.Error(), "redirected to cdn.example.com") {
			t.Fatalf("%v", r.err)
		}
		withCDN := signed
		withCDN.Origins = []string{"cdn.example.com"}
		r = acquire(t, trustSigner(t, vendor, withCDN), files, vendor.Fingerprint)
		if r.err != nil || len(r.artifacts) != 1 {
			t.Fatalf("a redirect to a declared origin was refused: %v", r.err)
		}
		got := r.artifacts[0].Provenance.Fetched
		if len(got) != 2 || got[0] != (toolpolicy.Fetched{Origin: "cdn.example.com", Path: "/ocp/" + file}) || got[1].Origin != "mirror.openshift.com" {
			t.Fatalf("provenance records the requested host, not where the bytes came from: %+v", got)
		}
		delete(redirects, source)
		redirects[dir+"sha256sum.txt.gpg"] = "https://elsewhere.example.net/sha256sum.txt.gpg"
		r = acquire(t, trustSigner(t, vendor, withCDN), files, vendor.Fingerprint)
		refused(t, r, "trust.signature-failed")
		if len(r.fetched) != 1 {
			t.Fatalf("a redirected layout file still led to the download: %v", r.fetched)
		}
	})

	// Proves: CONTROLLER-39
	t.Run("a digest approval added since the review decides first", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		policy.Downloads = map[string]string{"openshift-clients-" + version: sum(archive)}
		r := acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), source: archive}, vendor.Fingerprint)
		refused(t, r, "trust.content-unavailable")
		if len(r.fetched) != 0 || !strings.Contains(r.err.Error(), "downloads entry") {
			t.Fatalf("the signer still decided: %v after %v", r.err, r.fetched)
		}
	})

	t.Run("a signer changed since the review", func(t *testing.T) {
		policy := trustSigner(t, vendor, signed)
		refused(t, acquire(t, policy, map[string][]byte{dir + "sha256sum.txt.gpg": vendor.SignMessage(list), source: archive}, other.Fingerprint), "trust.content-unavailable")
	})

	t.Run("checksum list with a detached signature", func(t *testing.T) {
		policy := trustSigner(t, vendor, detached)
		files := map[string][]byte{dir + "sha256sum.txt": list, dir + "sha256sum.txt.asc": vendor.Sign(list), source: archive}
		r := acquire(t, policy, files, vendor.Fingerprint)
		if r.err != nil || len(r.artifacts) != 1 || r.artifacts[0].Provenance.Layout != toolpolicy.LayoutChecksumList {
			t.Fatalf("%v %+v", r.err, r.artifacts)
		}
		files[dir+"sha256sum.txt.asc"] = other.Sign(list)
		refused(t, acquire(t, policy, files, vendor.Fingerprint), "trust.signature-failed")
	})

	t.Run("per-file signature", func(t *testing.T) {
		policy := trustSigner(t, vendor, perFile)
		files := map[string][]byte{source + ".asc": vendor.Sign(archive), source: archive}
		r := acquire(t, policy, files, vendor.Fingerprint)
		if r.err != nil || len(r.artifacts) != 1 || r.artifacts[0].Provenance.Layout != toolpolicy.LayoutPerFile {
			t.Fatalf("%v %+v", r.err, r.artifacts)
		}
		files[source+".asc"] = vendor.Sign(append(bytes.Clone(archive), 0))
		refused(t, acquire(t, policy, files, vendor.Fingerprint), "trust.signature-failed")
		delete(files, source+".asc")
		refused(t, acquire(t, policy, files, vendor.Fingerprint), "trust.signature-failed")
	})

	// Proves: CONTROLLER-47, TRUST-S22
	t.Run("the genuine list of another version never approves a versionless file", func(t *testing.T) {
		mirror, _ := toolpolicy.VendorURL("oc-mirror", version)
		mirrorDir := mirror[:strings.LastIndexByte(mirror, '/')+1]
		tool := toolArchive(t, "/usr/bin/true", "oc-mirror")
		a := Acquisition{Name: "oc-mirror-" + version, Action: "download", Source: mirror, Approval: toolpolicy.ApprovalSigner, Signer: "redhat", Fingerprint: vendor.Fingerprint, family: "oc-mirror", version: version}
		policy := trustSigner(t, vendor, signed)
		older := []byte(sum([]byte("old client")) + "  openshift-client-linux-4.22.2.tar.gz\n" + sum(tool) + "  oc-mirror.tar.gz\n")
		r := acquireAs(t, policy, map[string][]byte{mirrorDir + "sha256sum.txt.gpg": vendor.SignMessage(older), mirror: tool}, a)
		refused(t, r, "trust.signature-failed")
		if !strings.Contains(r.err.Error(), "names no file of version "+version) || len(r.fetched) != 1 {
			t.Fatalf("got %v after fetching %v", r.err, r.fetched)
		}
		current := []byte(sum([]byte("client")) + "  openshift-client-linux-" + version + ".tar.gz\n" + sum(tool) + "  oc-mirror.tar.gz\n")
		r = acquireAs(t, policy, map[string][]byte{mirrorDir + "sha256sum.txt.gpg": vendor.SignMessage(current), mirror: tool}, a)
		if r.err != nil || len(r.artifacts) != 1 {
			t.Fatalf("the list of the requested version was refused: %v", r.err)
		}
		policy = trustSigner(t, vendor, perFile)
		r = acquireAs(t, policy, map[string][]byte{mirror + ".asc": vendor.Sign(tool), mirror: tool}, a)
		refused(t, r, "trust.signature-failed")
		if len(r.fetched) != 0 {
			t.Fatalf("fetched %v for a file whose signature cannot bind its version", r.fetched)
		}
	})
}

// Proves: CONTROLLER-47
func TestCarriesVersion(t *testing.T) {
	for name, want := range map[string]bool{
		"openshift-client-linux-4.22.23.tar.gz":  true,
		"helm-v4.3.10-linux-amd64.tar.gz":        true,
		"kustomize_v5.4.3_linux_amd64.tar.gz":    true,
		"openshift-client-linux-4.22.230.tar.gz": false,
		"openshift-client-linux-14.22.23.tar.gz": false,
		"openshift-client-linux-4.22.23.1.tar":   false,
		"x-1.4.22.23-y":                          false,
		"oc-mirror.tar.gz":                       false,
	} {
		version := "4.22.23"
		if strings.HasPrefix(name, "helm") {
			version = "4.3.10"
		} else if strings.HasPrefix(name, "kustomize") {
			version = "5.4.3"
		}
		if got := toolpolicy.CarriesVersion(name, version); got != want {
			t.Errorf("CarriesVersion(%s, %s) = %v", name, version, got)
		}
	}
}

// Proves: CONTROLLER-47
func TestPerFileCopyMatchesTheAdmittedBytes(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "copy")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString("an earlier attempt"); err != nil {
		t.Fatal(err)
	}
	if err = restart(f); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("bytes"); err != nil {
		t.Fatal(err)
	}
	if err = sameBytes(f, sum([]byte("bytes"))); err != nil {
		t.Fatalf("a retried copy kept bytes of the earlier attempt: %v", err)
	}
	if err = sameBytes(f, sum([]byte("other bytes"))); errorCode(err) != "trust.signature-failed" {
		t.Fatalf("a copy that differs from the admitted bytes: %v", err)
	}
}
