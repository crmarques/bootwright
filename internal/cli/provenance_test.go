package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/toolpolicy/signertest"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Proves: TRUST-48, TRUST-49
func TestCatalogVerifyRechecksProvenance(t *testing.T) {
	signertest.Require(t)
	ctx := t.Context()
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	other := signertest.New(t, "Other <other@example.com>", signertest.Options{})
	declare := func(t *testing.T, signers bool) {
		t.Helper()
		root := protected.Sandbox(t)
		var policy toolpolicy.Policy
		if signers {
			policy.Signers = map[string]toolpolicy.Signer{"redhat": {
				KeyFile: toolpolicy.KeyFile("redhat"), Fingerprint: vendor.Fingerprint,
				Tools: []string{"openshift-clients"}, Origins: []string{"mirror.openshift.com"},
				SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"},
			}}
		}
		data, err := toolpolicy.Encode(policy)
		if err != nil {
			t.Fatal(err)
		}
		keys := filepath.Join(root, toolpolicy.SignerDir)
		if err = os.MkdirAll(keys, 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(keys, "redhat.asc"), vendor.Armored, 0644); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(root, toolpolicy.File), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	content := []byte("client archive")
	digest := sha256.Sum256(content)
	list := []byte(hex.EncodeToString(digest[:]) + "  client.tar.gz\n")
	admit := func(t *testing.T, signer *signertest.Signer) App {
		t.Helper()
		store := workspace.Store{Root: t.TempDir(), Account: "operator"}
		s := toolpolicy.Signer{Fingerprint: vendor.Fingerprint, SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"}}
		p := toolpolicy.SignedProvenance("redhat", s, "client.tar.gz", []toolpolicy.Fetched{{Origin: "mirror.openshift.com", Path: "/pub/sha256sum.txt.gpg"}}, list, signer.SignMessage(list))
		source := func(w io.Writer) error { _, err := w.Write(content); return err }
		if _, err := store.AdmitArtifact(ctx, "client.tar.gz", "https://mirror.openshift.com/pub/client.tar.gz", "", workspace.Packaging{}, source, func(workspace.Artifact) (*toolpolicy.Provenance, error) { return &p, nil }); err != nil {
			t.Fatal(err)
		}
		return App{Store: store}
	}
	run := func(t *testing.T, app App, args ...string) (int, string) {
		t.Helper()
		var out bytes.Buffer
		app.Out, app.Err = &out, &out
		return app.Run(ctx, args), out.String()
	}
	recorded := func(t *testing.T, app App) string {
		t.Helper()
		entries, err := app.Store.Artifacts(false)
		if err != nil || len(entries) != 1 || entries[0].Provenance == nil {
			t.Fatal(entries, err)
		}
		return base64.StdEncoding.EncodeToString(entries[0].Provenance.Signature)
	}

	t.Run("a good record verifies and shows no signature bytes", func(t *testing.T) {
		declare(t, true)
		app := admit(t, vendor)
		signature := recorded(t, app)
		for _, args := range [][]string{{"catalog", "verify", "-o", "json"}, {"catalog", "artifact", "list", "-o", "json"}, {"catalog", "artifact", "show", "--name", "client.tar.gz", "-o", "json"}} {
			code, out := run(t, app, args...)
			if code != 0 || strings.Contains(out, signature) || strings.Contains(out, "provenance-unchecked") || !strings.Contains(out, vendor.Fingerprint) {
				t.Fatalf("%v: %d %s", args, code, out)
			}
		}
	})

	t.Run("a removed signer is a note", func(t *testing.T) {
		declare(t, false)
		app := admit(t, vendor)
		if code, out := run(t, app, "catalog", "verify"); code != 0 || !strings.Contains(out, "trust.provenance-unchecked") {
			t.Fatalf("%d %s", code, out)
		}
	})

	// Proves: TRUST-49, CONTROLLER-40, CONTROLLER-S29
	t.Run("an extracted installer is a note, and a revoked release image fails verify", func(t *testing.T) {
		image := strings.Repeat("e", 64)
		for _, revoked := range []bool{false, true} {
			t.Run(map[bool]string{false: "usable", true: "revoked"}[revoked], func(t *testing.T) { verifyExtracted(t, ctx, image, revoked, run) })
		}
	})

	t.Run("a signature by another key is a changed provenance", func(t *testing.T) {
		declare(t, true)
		app := admit(t, other)
		if code, out := run(t, app, "catalog", "verify"); code == 0 || !strings.Contains(out, "trust.provenance-changed") || !strings.Contains(out, "client.tar.gz") {
			t.Fatalf("%d %s", code, out)
		}
	})
}

func verifyExtracted(t *testing.T, ctx context.Context, image string, revoked bool, run func(*testing.T, App, ...string) (int, string)) {
	t.Helper()
	content, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	root := protected.Sandbox(t)
	var policy toolpolicy.Policy
	if revoked {
		policy.Revoked = []string{image}
	}
	data, err := toolpolicy.Encode(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, toolpolicy.File), data, 0644); err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Root: t.TempDir(), Account: "operator"}
	p := toolpolicy.Provenance{Approval: toolpolicy.ApprovalDigest, SHA256: image}
	source := func(w io.Writer) error { _, err := w.Write(content); return err }
	if _, err = store.AdmitArtifact(ctx, "openshift-install-fips-4.22.22", toolpolicy.ReleaseRepository+"@sha256:"+image, "", workspace.Packaging{}, source, func(workspace.Artifact) (*toolpolicy.Provenance, error) { return &p, nil }); err != nil {
		t.Fatal(err)
	}
	code, out := run(t, App{Store: store}, "catalog", "verify")
	if !strings.Contains(out, "trust.provenance-extracted") || revoked != (code != 0) || revoked != strings.Contains(out, "trust.content-unavailable") {
		t.Fatalf("revoked %v: %d %s", revoked, code, out)
	}
}
