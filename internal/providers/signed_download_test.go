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
	exe, err := os.ReadFile(executable)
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
	s.Tools, s.Origins = []string{"openshift-clients"}, []string{"mirror.openshift.com"}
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
	acquire := func(t *testing.T, policy toolpolicy.Policy, files map[string][]byte, fingerprint string) result {
		t.Helper()
		store := workspace.Store{Root: t.TempDir(), Account: "tester"}
		active, err := store.Init(ctx, "lab", nil)
		if err != nil {
			t.Fatal(err)
		}
		var r result
		fetch := func(_ context.Context, a Acquisition, _ []byte, w io.Writer) error {
			r.fetched = append(r.fetched, a.Source)
			data, ok := files[a.Source]
			if !ok {
				return errors.New("not found")
			}
			_, err := w.Write(data)
			return err
		}
		a := Acquisition{Name: "openshift-clients-" + version, Action: "download", Source: source, Approval: toolpolicy.ApprovalSigner, Signer: "redhat", Fingerprint: fingerprint, family: "openshift-clients", version: version}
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
		if note, err := p.Recheck(ctx, policy, r.artifacts[0].Digest, ""); note != "" || err != nil {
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
}
