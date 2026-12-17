package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/toolpolicy/signertest"
	"github.com/crmarques/bootwright/internal/workspace"
)

const (
	digestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type trustRig struct {
	t    *testing.T
	root string
	app  App
}

func newTrustRig(t *testing.T) *trustRig {
	t.Helper()
	return &trustRig{t: t, root: protected.Sandbox(t), app: App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}}}
}

// run executes one command. A non-nil answer stands for an operator at a
// terminal who types it at the question.
func (r *trustRig) run(answer io.Reader, args ...string) (int, string) {
	r.t.Helper()
	saved := interactive
	interactive = func(any, any) bool { return answer != nil }
	defer func() { interactive = saved }()
	var out bytes.Buffer
	app := r.app
	app.Out, app.Err, app.In = &out, &out, answer
	return app.Run(r.t.Context(), args), out.String()
}

func (r *trustRig) document(args ...string) document {
	r.t.Helper()
	code, out := r.run(nil, append(args, "-o", "json")...)
	var doc document
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Exit != code {
		r.t.Fatalf("%v: %d %s", args, code, out)
	}
	return doc
}

func (r *trustRig) acceptance(args ...string) string {
	r.t.Helper()
	doc := r.document(append(args, "--dry-run")...)
	if doc.Operation == nil || doc.Operation.AcceptanceID == "" {
		r.t.Fatalf("no acceptance id: %+v", doc)
	}
	return doc.Operation.AcceptanceID
}

func (r *trustRig) policy() toolpolicy.Policy {
	r.t.Helper()
	p, err := toolpolicy.Read()
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *trustRig) write(p toolpolicy.Policy) {
	r.t.Helper()
	data, err := toolpolicy.Encode(p)
	if err != nil {
		r.t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(r.root, toolpolicy.File), data, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *trustRig) untouched() {
	r.t.Helper()
	for _, name := range []string{toolpolicy.File, toolpolicy.SignerDir} {
		if _, err := os.Lstat(filepath.Join(r.root, name)); !os.IsNotExist(err) {
			r.t.Fatalf("%s was written: %v", name, err)
		}
	}
}

func changeOf(t *testing.T, doc document) (trustChange, string) {
	t.Helper()
	raw, err := json.Marshal(doc.Result)
	var v struct {
		Change trustChange `json:"change"`
	}
	if err != nil || json.Unmarshal(raw, &v) != nil {
		t.Fatalf("%+v", doc)
	}
	return v.Change, string(raw)
}

func hasLine(lines []string, want string) bool {
	return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, want) })
}

func code(doc document) string {
	if len(doc.Diagnostics) == 0 {
		return ""
	}
	return doc.Diagnostics[0].Code
}

func keyFile(t *testing.T, data []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "release-key.asc")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func spacedFingerprint(fpr string) string {
	var groups []string
	for i := 0; i < len(fpr); i += 4 {
		groups = append(groups, strings.ToLower(fpr[i:i+4]))
	}
	return strings.Join(groups, " ")
}

// Proves: CONTROLLER-48, CONTROLLER-49, CONTROLLER-S20, CLI-31, CLI-32
func TestTrustSignerAdd(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	r := newTrustRig(t)
	file := keyFile(t, vendor.Armored)
	add := []string{"controller", "trust", "signer", "add", "--name", "redhat", "--from-file", file, "--fingerprint", spacedFingerprint(vendor.Fingerprint),
		"--tools", "openshift-clients,openshift-install,oc-mirror", "--signed-list", "sha256sum.txt.gpg"}

	doc := r.document(append(add, "--dry-run")...)
	change, preview := changeOf(t, doc)
	for _, want := range []string{`+       "fingerprint": "` + vendor.Fingerprint, `+         "mirror.openshift.com"`, `+         "file": "sha256sum.txt.gpg"`} {
		if !hasLine(change.Diff, want) {
			t.Fatalf("the diff lacks %s: %q", want, change.Diff)
		}
	}
	if !doc.OK || len(change.Keys) != 1 || change.Keys[0] != (keyChange{"add", toolpolicy.KeyFile("redhat"), vendor.Fingerprint, digestOf(vendor.Armored), ""}) ||
		len(change.NewApprovals) != 1 || change.NewApprovals[0].Field != "signers.redhat" || strings.Contains(preview, "BEGIN PGP") {
		t.Fatalf("%s", preview)
	}
	r.untouched()

	if c, out := r.run(nil, add...); c == 0 || !strings.Contains(out, "cli.not-confirmed") {
		t.Fatalf("unattended: %d %s", c, out)
	}
	if c, out := r.run(strings.NewReader("x\n"), append(add, "--yes")...); c != 2 || !strings.Contains(out, "cli.usage") {
		t.Fatalf("--yes: %d %s", c, out)
	}
	r.untouched()
	if c, out := r.run(strings.NewReader("000000000000\n"), add...); c == 0 || !strings.Contains(out, "cli.not-confirmed") {
		t.Fatalf("a wrong acceptance id: %d %s", c, out)
	}
	r.untouched()

	id := r.acceptance(add...)
	if c, out := r.run(strings.NewReader(id+"\n"), add...); c != 0 {
		t.Fatalf("attended: %d %s", c, out)
	}
	for _, name := range []string{toolpolicy.File, toolpolicy.SignerDir + "/redhat.asc"} {
		info, err := os.Lstat(filepath.Join(r.root, name))
		if err != nil || info.Mode().Perm() != 0o644 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
			t.Fatal(name, info, err)
		}
	}
	if info, err := os.Lstat(filepath.Join(r.root, toolpolicy.SignerDir)); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatal(info, err)
	}
	p := r.policy()
	if s := p.Signers["redhat"]; s.Fingerprint != vendor.Fingerprint || !slices.Equal(s.Origins, []string{"mirror.openshift.com"}) || s.SignedList == nil || !bytes.Equal(p.Key("redhat"), vendor.Armored) {
		t.Fatalf("%+v", p.Signers)
	}

	show := r.document("controller", "trust", "show")
	shown, _ := json.Marshal(show.Result)
	if !show.OK || !strings.Contains(string(shown), `"key":"usable"`) || !strings.Contains(string(shown), vendor.Fingerprint) || strings.Contains(string(shown), "BEGIN PGP") {
		t.Fatalf("%s", shown)
	}
	// Proves: CONTROLLER-50
	if !strings.Contains(string(shown), `"releaseImageSigner":"redhat"`) {
		t.Fatalf("trust show does not name the signer of release images: %s", shown)
	}
	if c, out := r.run(nil, "controller", "trust", "show", "-o", "yaml"); c != 0 || !strings.Contains(out, "signedList:") || !strings.Contains(out, "key: usable") {
		t.Fatalf("%d %s", c, out)
	}

	changed := append(slices.Clone(add[:len(add)-2]), "--checksum-list", "sha256sum.txt", "--checksum-signature", "sha256sum.txt.sig", "--dry-run")
	_, preview = changeOf(t, r.document(changed...))
	if !strings.Contains(preview, `"field":"signers.redhat.layout"`) || !strings.Contains(preview, `"old":{"signedList"`) || !strings.Contains(preview, `"new":{"checksumList"`) {
		t.Fatalf("the layout change is a new approval: %s", preview)
	}
	if c, out := r.run(nil, append(slices.Clone(add[:4]), "--name", "redhat", "--from-url", "https://example.com/key.asc", "--fingerprint", vendor.Fingerprint, "--tools", "helm", "--signature-suffix", ".asc", "--dry-run")...); c != 2 || !strings.Contains(out, "preview with --from-file") {
		t.Fatalf("--from-url with --dry-run: %d %s", c, out)
	}
}

// Proves: CONTROLLER-48, CONTROLLER-49, CONTROLLER-S27
func TestTrustSignerAddKeepsOnlyTheKeyBlock(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	block, err := toolpolicy.KeyBlock(vendor.Armored)
	if err != nil {
		t.Fatal(err)
	}
	r := newTrustRig(t)
	text := "pub   4096R/00000000 2009-10-22\n      Key fingerprint = 0000 0000 0000 0000 0000  0000 0000 0000 0000 0000\nuid                  Unverified Text <text@example.com>\n\n"
	wrapped := append([]byte(text), vendor.Armored...)
	wrapped = append(wrapped, "\nend of the vendor page\n"...)
	add := []string{"controller", "trust", "signer", "add", "--name", "vendor", "--from-file", keyFile(t, wrapped), "--fingerprint", vendor.Fingerprint,
		"--tools", "helm", "--signature-suffix", ".asc"}
	doc := r.document(append(add, "--dry-run")...)
	change, preview := changeOf(t, doc)
	if !doc.OK || len(change.Keys) != 1 || change.Keys[0].SHA256 != digestOf(block) || strings.Contains(preview, "Unverified Text") || strings.Contains(preview, "0000 0000") {
		t.Fatalf("%+v %s", doc.Diagnostics, preview)
	}
	id := r.acceptance(add...)
	if c, out := r.run(strings.NewReader(id+"\n"), add...); c != 0 {
		t.Fatalf("attended: %d %s", c, out)
	}
	if stored := r.policy().Key("vendor"); !bytes.Equal(stored, block) || bytes.Contains(stored, []byte("Unverified")) {
		t.Fatalf("the stored key is not the bare block: %q", stored)
	}

	private := strings.ReplaceAll(string(vendor.Armored), "PUBLIC KEY", "PRIVATE KEY")
	for name, data := range map[string]string{
		"two blocks":      string(wrapped) + string(vendor.Armored),
		"private after":   string(wrapped) + private,
		"signature after": string(wrapped) + "-----BEGIN PGP SIGNATURE-----\n\nxjMEZQ==\n-----END PGP SIGNATURE-----\n",
		"marker in text":  "the key is below -----BEGIN PGP PUBLIC KEY BLOCK-----\n" + string(wrapped),
	} {
		args := slices.Clone(add)
		args[5], args[7] = "other", keyFile(t, []byte(data))
		if doc := r.document(append(args, "--dry-run")...); code(doc) != "trust.signer-key-refused" {
			t.Errorf("%s: %+v", name, doc.Diagnostics)
		}
	}
}

// Proves: CONTROLLER-49, CONTROLLER-S21
func TestTrustSignerAddRefusesKeys(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	expired := signertest.New(t, "Expired <expired@example.com>", signertest.Options{Expired: true})
	r := newTrustRig(t)
	attempt := func(key []byte, fpr string, extra ...string) document {
		t.Helper()
		args := append([]string{"controller", "trust", "signer", "add", "--name", "vendor", "--from-file", keyFile(t, key), "--fingerprint", fpr, "--tools", "helm", "--signature-suffix", ".asc", "--dry-run"}, extra...)
		return r.document(args...)
	}
	wrong := vendor.Fingerprint[:39] + "0"
	if wrong == vendor.Fingerprint {
		wrong = vendor.Fingerprint[:39] + "1"
	}
	for _, typed := range []string{vendor.Fingerprint[32:], wrong} {
		doc := attempt(vendor.Armored, typed)
		if code(doc) != "trust.signer-fingerprint-mismatch" || strings.Contains(doc.Diagnostics[0].Message, vendor.Fingerprint) {
			t.Fatalf("%s: %+v", typed, doc.Diagnostics)
		}
	}
	if doc := attempt(expired.Armored, expired.Fingerprint); code(doc) != "trust.signer-key-refused" || !strings.Contains(doc.Diagnostics[0].Message, "expired") {
		t.Fatalf("%+v", doc.Diagnostics)
	}
	for _, host := range []string{"CDN.example.com", "cdn.example.com:443", "https://cdn.example.com"} {
		if doc := attempt(vendor.Armored, vendor.Fingerprint, "--origins", host); code(doc) != "cli.usage" {
			t.Fatalf("an origin that is not a host name: %+v", doc.Diagnostics)
		}
	}
	// Proves: CONTROLLER-49
	doc := attempt(vendor.Armored, vendor.Fingerprint, "--origins", "cdn.example.com")
	change, preview := changeOf(t, doc)
	if !doc.OK || !slices.ContainsFunc(change.NewApprovals, func(a toolpolicy.Approval) bool { return a.Field == "signers.vendor.origins" }) ||
		!hasLine(change.Diff, `"cdn.example.com"`) || !hasLine(change.Diff, `"get.helm.sh"`) {
		t.Fatalf("an extra origin is a new approval beside the fixed host: %s", preview)
	}
	if doc := attempt(vendor.Armored, vendor.Fingerprint, "--tools", "virtctl"); code(doc) != "cli.usage" {
		t.Fatalf("a family that cannot be signed: %+v", doc.Diagnostics)
	}
	r.untouched()
	r.write(toolpolicy.Policy{})
	if err := os.MkdirAll(filepath.Join(r.root, toolpolicy.SignerDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.root, toolpolicy.SignerDir, "other.asc"), vendor.Armored, 0o644); err != nil {
		t.Fatal(err)
	}
	r.write(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"other": {KeyFile: toolpolicy.KeyFile("other"), Fingerprint: vendor.Fingerprint, Tools: []string{"kustomize"}, Origins: []string{"github.com"}, PerFile: &toolpolicy.PerFile{Suffix: ".asc"}}}})
	if doc := attempt(vendor.Armored, vendor.Fingerprint); code(doc) != "cli.usage" || !strings.Contains(doc.Diagnostics[0].Message, "other") {
		t.Fatalf("a fingerprint another signer declares: %+v", doc.Diagnostics)
	}
}

// Proves: CONTROLLER-48, CONTROLLER-50, CONTROLLER-S23
func TestTrustApproveAndWithdraw(t *testing.T) {
	r := newTrustRig(t)
	approve := []string{"controller", "trust", "approve", "--artifact", "helm-4.3.10", "--sha256", strings.ToUpper(digestA)}
	if doc := r.document(append(approve, "--dry-run")...); !doc.OK {
		t.Fatalf("%+v", doc)
	}
	r.untouched()
	if c, out := r.run(nil, approve...); c == 0 || !strings.Contains(out, "cli.not-confirmed") {
		t.Fatalf("%d %s", c, out)
	}
	if c, out := r.run(nil, append(approve, "--yes")...); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	if got := r.policy().Downloads["helm-4.3.10"]; got != digestA {
		t.Fatal(got)
	}
	if c, out := r.run(nil, append(approve, "--yes")...); c != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("a repeated approval: %d %s", c, out)
	}
	for _, bad := range [][]string{
		{"controller", "trust", "approve", "--artifact", "virtctl-1.0.0", "--sha256", digestA},
		{"controller", "trust", "approve", "--artifact", "helm-4.3", "--sha256", digestA},
		{"controller", "trust", "approve", "--artifact", "helm-4.3.10", "--sha256", "abc"},
		{"controller", "trust", "approve", "--artifact", "helm-4.3.10", "--sha256", digestA, "--remove"},
		{"controller", "trust", "approve", "--artifact", "helm-4.3.11", "--remove", "--yes"},
		{"controller", "trust", "approve", "--artifact", "helm-4.3.10", "--from-url", "https://get.helm.sh/helm.tar.gz", "--dry-run"},
		{"controller", "trust", "approve", "--artifact", "helm-4.3.10", "--from-url", "https://get.helm.sh/helm.tar.gz", "--yes"},
	} {
		if c, out := r.run(nil, bad...); c != 2 || !strings.Contains(out, "cli.usage") {
			t.Errorf("%v: %d %s", bad, c, out)
		}
	}
	if c, out := r.run(nil, "controller", "trust", "approve", "--artifact", "helm-4.3.10", "--from-url", "https://get.helm.sh/helm.tar.gz"); c == 0 || !strings.Contains(out, "cli.not-confirmed") {
		t.Fatalf("--from-url unattended: %d %s", c, out)
	}
	change, _ := changeOf(t, r.document("controller", "trust", "approve", "--artifact", "helm-4.3.10", "--remove", "--dry-run"))
	if !hasLine(change.Diff, `-     "helm-4.3.10": "`+digestA+`"`) {
		t.Fatalf("%q", change.Diff)
	}
	if c, out := r.run(nil, "controller", "trust", "approve", "--artifact", "helm-4.3.10", "--remove", "--yes"); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	if _, ok := r.policy().Downloads["helm-4.3.10"]; ok {
		t.Fatal("the approval stayed")
	}
	r.write(toolpolicy.Policy{Revoked: []string{digestB}})
	if c, out := r.run(nil, "controller", "trust", "approve", "--artifact", "helm-4.3.10", "--sha256", digestB, "--yes"); c != 2 || !strings.Contains(out, "revoked") {
		t.Fatalf("a revoked digest: %d %s", c, out)
	}
}

// Proves: CONTROLLER-50
func TestTrustApproveFromURL(t *testing.T) {
	content := []byte("vendor archive")
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(content) }))
	defer origin.Close()
	trustDownloadCA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: origin.Certificate().Raw})
	defer func() { trustDownloadCA = nil }()
	withEnvironment(t, nil)
	r := newTrustRig(t)
	args := []string{"controller", "trust", "approve", "--artifact", "kustomize-5.8.3", "--from-url", origin.URL + "/kustomize.tar.gz"}
	if c, out := r.run(strings.NewReader("000000000000\n"), args...); c == 0 || !strings.Contains(out, "cli.not-confirmed") || !strings.Contains(out, digestOf(content)) {
		t.Fatalf("%d %s", c, out)
	}
	r.untouched()
	id := ""
	for _, line := range strings.Split(func() string { _, out := r.run(strings.NewReader("x\n"), args...); return out }(), "\n") {
		if label, value, ok := strings.Cut(strings.TrimSpace(line), "Acceptance ID"); ok && label == "" {
			id = strings.TrimSpace(value)
		}
	}
	if c, out := r.run(strings.NewReader(id+"\n"), args...); c != 0 || r.policy().Downloads["kustomize-5.8.3"] != digestOf(content) || !strings.Contains(out, "not from github.com, the vendor location of kustomize-5.8.3") {
		t.Fatalf("%q: %d %s", id, c, out)
	}
}

// Proves: CONTROLLER-50, CONTROLLER-51, CONTROLLER-S24, CLI-31, CLI-32
func TestTrustRevokeAndUndo(t *testing.T) {
	r := newTrustRig(t)
	if c, out := r.run(nil, "controller", "trust", "revoke", "--sha256", digestA, "--yes"); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	if !r.policy().IsRevoked(digestA) {
		t.Fatal("not revoked")
	}
	undo := []string{"controller", "trust", "revoke", "--sha256", digestA, "--remove"}
	if c, out := r.run(nil, undo...); c == 0 || !strings.Contains(out, "cli.not-confirmed") {
		t.Fatalf("unattended: %d %s", c, out)
	}
	if c, out := r.run(strings.NewReader("x\n"), append(undo, "--yes")...); c != 2 || !strings.Contains(out, "cli.usage") {
		t.Fatalf("--yes: %d %s", c, out)
	}
	if !r.policy().IsRevoked(digestA) {
		t.Fatal("an unattended undo changed the file")
	}
	change, preview := changeOf(t, r.document(append(undo, "--dry-run")...))
	if !strings.Contains(change.Warning, "usable again") || !strings.Contains(preview, `"unrevoke":"`+digestA) || !hasLine(change.Diff, "- ") {
		t.Fatalf("%s", preview)
	}
	id := r.acceptance(undo...)
	if c, out := r.run(strings.NewReader(id+"\n"), undo...); c != 0 || !strings.Contains(out, "usable again") {
		t.Fatalf("%d %s", c, out)
	}
	if r.policy().IsRevoked(digestA) {
		t.Fatal("still revoked")
	}
	if c, out := r.run(strings.NewReader("x\n"), "controller", "trust", "revoke", "--sha256", digestB, "--remove", "--dry-run"); c != 2 || !strings.Contains(out, "revoked does not hold") {
		t.Fatalf("%d %s", c, out)
	}
}

type answerAfter struct {
	answer string
	before func()
	done   bool
}

func (a *answerAfter) Read(p []byte) (int, error) {
	if !a.done {
		a.done = true
		a.before()
	}
	if a.answer == "" {
		return 0, io.EOF
	}
	n := copy(p, a.answer)
	a.answer = a.answer[n:]
	return n, nil
}

// Proves: CONTROLLER-48, CONTROLLER-S22
func TestTrustCompareAndSwap(t *testing.T) {
	r := newTrustRig(t)
	r.write(toolpolicy.Policy{})
	other := toolpolicy.Policy{Downloads: map[string]string{"helm-4.3.10": digestB}}
	in := &answerAfter{answer: "yes\n", before: func() { r.write(other) }}
	if c, out := r.run(in, "controller", "trust", "revoke", "--sha256", digestA); c == 0 || !strings.Contains(out, "safety.object-busy") {
		t.Fatalf("%d %s", c, out)
	}
	p := r.policy()
	if p.IsRevoked(digestA) || p.Downloads["helm-4.3.10"] != digestB {
		t.Fatalf("the other session's change was lost: %+v", p)
	}
	change, _ := changeOf(t, r.document("controller", "trust", "revoke", "--sha256", digestA, "--dry-run"))
	if !hasLine(change.Diff, `      "helm-4.3.10": "`+digestB) {
		t.Fatalf("the new diff keeps the approval: %q", change.Diff)
	}
	release, err := protected.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if c, out := r.run(nil, "controller", "trust", "revoke", "--sha256", digestA, "--yes"); c == 0 || !strings.Contains(out, "safety.object-busy") {
		t.Fatalf("a held writer lock: %d %s", c, out)
	}
	release()
	if c, out := r.run(nil, "controller", "trust", "revoke", "--sha256", digestA, "--yes"); c != 0 || !r.policy().IsRevoked(digestA) {
		t.Fatalf("%d %s", c, out)
	}
}

// Proves: CONTROLLER-48
func TestTrustTakesTheControllerLockOnlyAfterConfirmation(t *testing.T) {
	r := newTrustRig(t)
	locked, finished := 0, 0
	var lockErr error
	r.app.trustLock = func(context.Context) (func(error) error, error) {
		locked++
		if lockErr != nil {
			return nil, lockErr
		}
		return func(err error) error { finished++; return err }, nil
	}
	undo := []string{"controller", "trust", "revoke", "--sha256", digestA, "--remove"}
	r.write(toolpolicy.Policy{Revoked: []string{digestA}})
	id := r.acceptance(undo...)
	in := &answerAfter{answer: id + "\n", before: func() {
		if locked != 0 {
			t.Error("the lock was held while the operator read the change")
		}
	}}
	if c, out := r.run(in, undo...); c != 0 || locked != 1 || finished != 1 || r.policy().IsRevoked(digestA) {
		t.Fatalf("%d %s: locked %d, finished %d", c, out, locked, finished)
	}
	r.write(toolpolicy.Policy{Revoked: []string{digestA}})
	if c, _ := r.run(strings.NewReader("000000000000\n"), undo...); c == 0 || locked != 1 {
		t.Fatalf("a refused confirmation took the lock: %d", locked)
	}
	lockErr = errors.New("controller.busy: injected")
	if c, out := r.run(strings.NewReader(r.acceptance(undo...)+"\n"), undo...); c == 0 || !strings.Contains(out, "injected") || locked != 2 || !r.policy().IsRevoked(digestA) {
		t.Fatalf("a refused lock still wrote: %d %s", c, out)
	}
}

// Proves: CONTROLLER-50
func TestTrustClientsAndReleaseImages(t *testing.T) {
	r := newTrustRig(t)
	for _, args := range [][]string{
		{"client", "set", "--release", "4.22.23", "--version", "4.22.24", "--sha256", digestA, "--yes"},
		{"client", "set", "--provider", "kubevirt", "--version", "1.10.0", "--sha256", digestB, "--server-version", "v1.10.1", "--yes"},
		{"release-image", "set", "--version", "4.22.23", "--sha256", digestA, "--yes"},
	} {
		if c, out := r.run(nil, append([]string{"controller", "trust"}, args...)...); c != 0 {
			t.Fatalf("%v: %d %s", args, c, out)
		}
	}
	p := r.policy()
	if p.RunningClients["4.22.23"].SHA256 != digestA || p.Virtualization["kubevirt"].ServerVersion != "v1.10.1" || p.ReleaseImages["4.22.23"] != digestA {
		t.Fatalf("%+v", p)
	}
	for _, bad := range [][]string{
		{"client", "set", "--release", "4.22.23", "--version", "4.23.0", "--sha256", digestA, "--yes"},
		{"client", "set", "--release", "4.22.23", "--provider", "kubevirt", "--version", "4.22.24", "--sha256", digestA, "--yes"},
		{"client", "set", "--provider", "kubevirt", "--version", "1.10.0", "--sha256", digestB, "--yes"},
		{"client", "remove", "--release", "4.21.0", "--yes"},
		{"release-image", "remove", "--version", "4.21.0", "--yes"},
		{"signer", "remove", "--name", "absent", "--yes"},
	} {
		if c, out := r.run(nil, append([]string{"controller", "trust"}, bad...)...); c != 2 || !strings.Contains(out, "cli.usage") {
			t.Errorf("%v: %d %s", bad, c, out)
		}
	}
	for _, args := range [][]string{{"client", "remove", "--release", "4.22.23", "--yes"}, {"client", "remove", "--provider", "kubevirt", "--yes"}, {"release-image", "remove", "--version", "4.22.23", "--yes"}} {
		if c, out := r.run(nil, append([]string{"controller", "trust"}, args...)...); c != 0 {
			t.Fatalf("%v: %d %s", args, c, out)
		}
	}
	if p = r.policy(); len(p.RunningClients)+len(p.Virtualization)+len(p.ReleaseImages) != 0 {
		t.Fatalf("%+v", p)
	}
}

// Proves: CONTROLLER-48, CONTROLLER-50
func TestTrustSignerRemove(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	r := newTrustRig(t)
	if err := os.MkdirAll(filepath.Join(r.root, toolpolicy.SignerDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.root, toolpolicy.SignerDir, "helm.asc"), vendor.Armored, 0o644); err != nil {
		t.Fatal(err)
	}
	r.write(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"helm": {KeyFile: toolpolicy.KeyFile("helm"), Fingerprint: vendor.Fingerprint, Tools: []string{"helm"}, Origins: []string{"get.helm.sh"}, PerFile: &toolpolicy.PerFile{Suffix: ".asc"}}}})
	change, preview := changeOf(t, r.document("controller", "trust", "signer", "remove", "--name", "helm", "--dry-run"))
	if len(change.Keys) != 1 || change.Keys[0].Action != "remove" || change.Keys[0].Fingerprint != vendor.Fingerprint {
		t.Fatalf("%s", preview)
	}
	if c, out := r.run(nil, "controller", "trust", "signer", "remove", "--name", "helm", "--yes"); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	if _, err := os.Lstat(filepath.Join(r.root, toolpolicy.SignerDir, "helm.asc")); !os.IsNotExist(err) || len(r.policy().Signers) != 0 {
		t.Fatal("the signer stayed", err)
	}
}

// Proves: CONTROLLER-50
func TestTrustShowNamesAnUnusableReleaseImageSigner(t *testing.T) {
	r := newTrustRig(t)
	redhat := toolpolicy.Signer{KeyFile: toolpolicy.KeyFile("redhat"), Fingerprint: "A1B2C3D4E5F60718293A4B5C6D7E8F9001122334", Tools: []string{"openshift-install"}, Origins: []string{"mirror.openshift.com"}, SignedList: &toolpolicy.SignedList{File: "sha256sum.txt.gpg"}}
	r.write(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"redhat": redhat}})
	show := r.document("controller", "trust", "show")
	shown, _ := json.Marshal(show.Result)
	if !show.OK || strings.Contains(string(shown), `"releaseImageSigner"`) || !strings.Contains(string(shown), `"releaseImageSignerProblem":"signer redhat is unusable because`) {
		t.Fatalf("show offers an unusable signer for release images: %s", shown)
	}
}

// Proves: CONTROLLER-34, CONTROLLER-48, CONTROLLER-50, CONTROLLER-S25
func TestTrustRepairsAnUnusableKey(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	r := newTrustRig(t)
	keys := filepath.Join(r.root, toolpolicy.SignerDir)
	if err := os.MkdirAll(keys, 0o755); err != nil {
		t.Fatal(err)
	}
	helm := toolpolicy.Signer{KeyFile: toolpolicy.KeyFile("helm"), Fingerprint: vendor.Fingerprint, Tools: []string{"helm"}, Origins: []string{"get.helm.sh"}, PerFile: &toolpolicy.PerFile{Suffix: ".asc"}}
	r.write(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"helm": helm}})

	show := r.document("controller", "trust", "show")
	shown, _ := json.Marshal(show.Result)
	if !show.OK || !strings.Contains(string(shown), `"key":"unusable"`) || !strings.Contains(string(shown), "is missing") {
		t.Fatalf("show names the unusable signer: %s", shown)
	}
	if c, out := r.run(nil, "controller", "trust", "revoke", "--sha256", digestA, "--yes"); c != 0 || !r.policy().IsRevoked(digestA) {
		t.Fatalf("another signer's missing key blocked an unrelated change: %d %s", c, out)
	}

	key := filepath.Join(keys, "helm.asc")
	if err := os.WriteFile(key, vendor.Armored, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0o666); err != nil {
		t.Fatal(err)
	}
	add := []string{"controller", "trust", "signer", "add", "--name", "helm", "--from-file", keyFile(t, vendor.Armored), "--fingerprint", vendor.Fingerprint, "--tools", "helm", "--signature-suffix", ".asc"}
	change, preview := changeOf(t, r.document(append(add, "--dry-run")...))
	if len(change.Keys) != 1 || change.Keys[0].Action != "replace" || !strings.Contains(change.Keys[0].Problem, "unsafe") {
		t.Fatalf("the preview shows the repair: %s", preview)
	}
	id := r.acceptance(add...)
	if c, out := r.run(strings.NewReader(id+"\n"), add...); c != 0 {
		t.Fatalf("re-adding a signer whose own key is unsafe: %d %s", c, out)
	}
	if info, err := os.Lstat(key); err != nil || info.Mode().Perm() != 0o644 || r.policy().KeyProblem("helm") != "" {
		t.Fatalf("the unsafe key was not replaced: %v %v", info, err)
	}

	if err := os.WriteFile(key, []byte("not a key"), 0o644); err != nil {
		t.Fatal(err)
	}
	change, preview = changeOf(t, r.document("controller", "trust", "signer", "remove", "--name", "helm", "--dry-run"))
	if len(change.Keys) != 1 || change.Keys[0].SHA256 != "" || change.Keys[0].Problem == "" {
		t.Fatalf("%s", preview)
	}
	if c, out := r.run(nil, "controller", "trust", "signer", "remove", "--name", "helm", "--yes"); c != 0 {
		t.Fatalf("removing a signer whose key is broken: %d %s", c, out)
	}
	if _, err := os.Lstat(key); !os.IsNotExist(err) || len(r.policy().Signers) != 0 {
		t.Fatal("the broken signer stayed", err)
	}
}

// Proves: CONTROLLER-49
func TestTrustSignerAddShowsTheReplacedKey(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	other := signertest.New(t, "Other <other@example.com>", signertest.Options{})
	fresh := bytes.Clone(vendor.Armored)
	vendor.Revoke()
	r := newTrustRig(t)
	if err := os.MkdirAll(filepath.Join(r.root, toolpolicy.SignerDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.root, toolpolicy.SignerDir, "helm.asc"), vendor.Armored, 0o644); err != nil {
		t.Fatal(err)
	}
	r.write(toolpolicy.Policy{Signers: map[string]toolpolicy.Signer{"helm": {KeyFile: toolpolicy.KeyFile("helm"), Fingerprint: vendor.Fingerprint, Tools: []string{"helm"}, Origins: []string{"get.helm.sh"}, PerFile: &toolpolicy.PerFile{Suffix: ".asc"}}}})
	add := func(key []byte, fpr string) (trustChange, string) {
		t.Helper()
		return changeOf(t, r.document("controller", "trust", "signer", "add", "--name", "helm", "--from-file", keyFile(t, key), "--fingerprint", fpr, "--tools", "helm", "--signature-suffix", ".asc", "--dry-run"))
	}
	change, preview := add(fresh, vendor.Fingerprint)
	if !strings.Contains(change.Warning, "records that this key is revoked") || !strings.Contains(preview, `"currentKey":{`) || !strings.Contains(preview, `"state":"revoked"`) {
		t.Fatalf("a copy without the revocation is not flagged: %s", preview)
	}
	change, preview = add(other.Armored, other.Fingerprint)
	if change.Warning != "" || !strings.Contains(preview, `"state":"revoked"`) || !strings.Contains(preview, `"created":`) {
		t.Fatalf("another key replaces a revoked one without a warning, showing its state: %s", preview)
	}
}

// Proves: CONTROLLER-48, CONTROLLER-S25
func TestTrustKeepsAPublishedChangeWhenTheSyncFails(t *testing.T) {
	signertest.Require(t)
	vendor := signertest.New(t, "Vendor Release <release@example.com>", signertest.Options{})
	r := newTrustRig(t)
	add := []string{"controller", "trust", "signer", "add", "--name", "helm", "--from-file", keyFile(t, vendor.Armored), "--fingerprint", vendor.Fingerprint, "--tools", "helm", "--signature-suffix", ".asc"}
	id := r.acceptance(add...)
	fired := false
	replaceInput = func(ctx context.Context, name string, data []byte) error {
		err := protected.ReplaceInput(ctx, name, data)
		if err == nil && name == toolpolicy.File {
			fired = true
			return &nativefs.UnsyncedError{Err: errors.New("injected sync failure")}
		}
		return err
	}
	defer func() { replaceInput = protected.ReplaceInput }()
	c, out := r.run(strings.NewReader(id+"\n"), add...)
	if !fired {
		t.Fatal("the sync failure was not injected")
	}
	if c == 0 || !strings.Contains(out, "could not be synced") {
		t.Fatalf("the failed sync is reported: %d %s", c, out)
	}
	p := r.policy()
	if _, ok := p.Signers["helm"]; !ok || !bytes.Equal(p.Key("helm"), vendor.Armored) || p.KeyProblem("helm") != "" {
		t.Fatalf("the published tools.json names a key that was restored away: %+v %q", p.Signers, p.KeyProblem("helm"))
	}
}

// Proves: CONTROLLER-34, CONTROLLER-48
func TestTrustRefusesAnUnsafePolicy(t *testing.T) {
	r := newTrustRig(t)
	if err := os.WriteFile(filepath.Join(r.root, toolpolicy.File), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(r.root, toolpolicy.File), 0o666); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"controller", "trust", "show"}, {"controller", "trust", "revoke", "--sha256", digestA, "--yes"}} {
		if doc := r.document(args...); code(doc) != "trust.content-unavailable" || strings.Contains(doc.Diagnostics[0].Message, "{}") {
			t.Fatalf("%v: %+v", args, doc.Diagnostics)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(r.root, toolpolicy.File)); string(data) != "{}\n" {
		t.Fatal("an unsafe file was replaced")
	}
}

// Proves: CONTROLLER-48, CLI-38
func TestTrustCommandsElevate(t *testing.T) {
	for path, rule := range commandPolicy {
		if strings.HasPrefix(path, "controller trust ") && (rule.local(&command{}) || rule.entry != entryController) {
			t.Errorf("%s must run as root behind the controller", path)
		}
	}
	withEnvironment(t, map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128"})
	for _, c := range []*command{
		{path: "controller trust signer add", options: options{url: "https://example.com/key.asc"}},
		{path: "controller trust approve", options: options{url: "https://example.com/a.tar.gz"}},
	} {
		route, err := c.ambientRoute()
		if err != nil || route.Host() != "proxy.example.com:3128" {
			t.Fatalf("%s: %v %v", c.path, route, err)
		}
		argv := sudoArgv("/usr/bin/sudo", route.Assignments(), "/proc/1/exe", []string{"controller", "trust", "approve"})
		if !slices.Equal(argv, []string{"/usr/bin/sudo", "HTTPS_PROXY=http://proxy.example.com:3128", "--", "/proc/1/exe", "controller", "trust", "approve"}) {
			t.Fatalf("%q", argv)
		}
	}
	for _, c := range []*command{{path: "controller trust signer add", options: options{file: "/key.asc"}}, {path: "controller trust revoke"}} {
		if route, err := c.ambientRoute(); err != nil || !route.Direct() {
			t.Fatalf("%s: %v %v", c.path, route, err)
		}
	}
}
