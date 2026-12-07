//go:build linux && amd64

package contextfs

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// update rewrites each golden this package compares instead of comparing it:
// ./scripts/go test ./internal/workspace/contextfs -run Golden -update
var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

// matchesGolden compares one compact JSON document with testdata/<name>.golden,
// which holds it indented for review. A terminated format ends in exactly one
// LF, which is stripped before the comparison; any other format ends in no
// whitespace at all. Indenting is lossless only for compact input, so the body
// must equal its json.Compact form before its indented golden can stand for
// the exact bytes.
func matchesGolden(t *testing.T, name string, data []byte, terminated bool) {
	t.Helper()
	body := data
	if terminated {
		trimmed, found := bytes.CutSuffix(data, []byte("\n"))
		if !found || bytes.HasSuffix(trimmed, []byte("\n")) {
			t.Fatalf("%s: a terminated format ends in exactly one LF: %q", name, data[max(0, len(data)-16):])
		}
		body = trimmed
	} else if len(bytes.TrimRight(data, " \t\r\n")) != len(data) {
		t.Fatalf("%s: an unterminated format ends in no whitespace: %q", name, data[max(0, len(data)-16):])
	}
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		t.Fatalf("%s: the bytes are not one JSON document: %v", name, err)
	}
	if !bytes.Equal(compact.Bytes(), body) {
		t.Fatalf("%s: the bytes are not compact JSON, so an indented golden cannot pin them:\n%s", name, body)
	}
	if err := json.Indent(&indented, body, "", "  "); err != nil {
		t.Fatalf("%s: indenting: %v", name, err)
	}
	indented.WriteByte('\n')
	matchesTextGolden(t, name, indented.Bytes())
}

// matchesTextGolden compares bytes that are not one compact JSON document, such
// as JSON Lines, YAML or indented JSON, with testdata/<name>.golden byte for
// byte. git diff --check refuses a line ending in a space or tab and a blank
// line at the end of a file, so a golden holding either could never be
// committed.
func matchesTextGolden(t *testing.T, name string, data []byte) {
	t.Helper()
	text := string(data)
	if text == "\n" || strings.HasSuffix(text, "\n\n") {
		t.Fatalf("%s: the bytes end in a blank line, which git diff --check refuses", name)
	}
	for number, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Fatalf("%s: line %d ends in a space or tab, which git diff --check refuses", name, number+1)
		}
	}
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != text {
		t.Errorf("%s differs (-golden +got); rerun with -update if the change is intended:\n%s%s",
			path, lineDiff(string(want), text), firstDifference(string(want), text))
	}
}

// firstDifference quotes both texts around the first byte they differ at,
// which locates a change inside one long line such as an embedded document.
func firstDifference(want, got string) string {
	at := 0
	for at < len(want) && at < len(got) && want[at] == got[at] {
		at++
	}
	excerpt := func(text string) string { return text[max(0, at-40):min(len(text), at+40)] }
	return fmt.Sprintf("first difference at byte %d: golden %q, got %q", at, excerpt(want), excerpt(got))
}

// lineDiff lists the lines only the golden holds (-) and only the output holds
// (+), each numbered in its own text, along a longest common subsequence.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	common := make([][]int, len(w)+1)
	for i := range common {
		common[i] = make([]int, len(g)+1)
	}
	for i := len(w) - 1; i >= 0; i-- {
		for j := len(g) - 1; j >= 0; j-- {
			if w[i] == g[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out strings.Builder
	for i, j := 0, 0; i < len(w) || j < len(g); {
		switch {
		case i < len(w) && j < len(g) && w[i] == g[j]:
			i, j = i+1, j+1
		case i < len(w) && (j == len(g) || common[i+1][j] >= common[i][j+1]):
			fmt.Fprintf(&out, "-%d: %s\n", i+1, w[i])
			i++
		default:
			fmt.Fprintf(&out, "+%d: %s\n", j+1, g[j])
			j++
		}
	}
	return out.String()
}

// The records in the specs/contexts.md table are compact canonical JSON with
// one final LF, and every reader refuses any other bytes, so each is compared
// with its golden as encodeRecord writes it and read back as the repository
// reads it: decodeRecord, which hands a registry to decodeRegistry, then the
// record's own validator.
func TestWorkspaceRecordsMatchTheirGoldens(t *testing.T) {
	t.Parallel()
	const (
		input       = "/home/operator/platform"
		environment = "/home/operator/platform/environments/lab"
		revision    = "rev-0123456789abcdef0123456789abcdef"
		owner       = "ctx-0123456789abcdef0123456789abcdef"
	)
	populated := emptyRegistry()
	populated.Contexts = []contexts.Record{
		// An interrupted init holds no input and no directory yet.
		{Name: "edge", OwnershipID: "ctx-" + strings.Repeat("1", 32), Mode: contexts.Initializing, SecretStoreType: "local-keyring"},
		{Name: "lab", OwnershipID: owner, EnvironmentDirectory: environment, Revision: revision, Mode: contexts.Ready,
			SecretStoreType: "local-keyring", DirectoryDevice: 2049, DirectoryInode: 131074, DirectoryBirth: "b1761490000.000000005",
			SelectionSequence: 1, SelectionDigest: strings.Repeat("c", 64)},
		{Name: "retired", OwnershipID: "ctx-" + strings.Repeat("2", 32), EnvironmentDirectory: environment, Revision: "rev-fedcba9876543210fedcba9876543210",
			Mode: contexts.Deleting, SecretStoreType: "local-keyring", DirectoryDevice: 2049, DirectoryInode: 131075, DirectoryBirth: "b1761490000.000000005",
			SelectionSequence: 1, SelectionDigest: strings.Repeat("d", 64)},
	}
	controlled := cloneRegistry(populated)
	controlled.Controller = contexts.ControllerDescriptor{Version: 1, Mode: "ready", DirectoryDevice: 2049, DirectoryInode: 131072, DirectoryBirth: "b1761490000.000000005"}
	for name, registry := range map[string]contexts.Registry{
		"registry-empty": emptyRegistry(), "registry-contexts": populated, "registry-controller": controlled,
	} {
		data, err := encodeRecord(registry, maxRegistry)
		if err != nil {
			t.Fatalf("%s: %v", name, diagnostics.Of(err))
		}
		matchesGolden(t, name, data, true)
		var read contexts.Registry
		if err := decodeRecord(data, maxRegistry, &read); err != nil {
			t.Fatalf("%s: decoding: %v", name, diagnostics.Of(err))
		}
		if err := validateRegistry(read); err != nil || !reflect.DeepEqual(read, registry) {
			t.Fatalf("%s read back as %+v (%v)", name, read, err)
		}
	}

	receipt := selectionReceipt{Version: SelectionReceiptVersion, Incarnation: "2049:131074:b1795950000.000000000",
		OwnershipID: owner, Sequence: 1, Revision: revision, Recorded: "2026-11-29T12:00:00Z"}
	data, err := encodeRecord(receipt, maxSelectionReceipt)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "desired-selection-receipt", data, true)
	var selection selectionReceipt
	if err := decodeRecord(data, maxSelectionReceipt, &selection); err != nil || selection != receipt ||
		!validSelectionReceipt(selection, receipt.Incarnation, owner, 1, revision) {
		t.Fatalf("selection receipt read back as %+v (%v)", selection, err)
	}

	data, err = encodeRecord(reservation{Version: ReservationVersion, Name: "lab", OwnershipID: owner}, maxRecord)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "reservation", data, true)
	var reserved reservation
	if err := decodeRecord(data, maxRecord, &reserved); err != nil || validateReservation(reserved, populated.Contexts[1]) != nil {
		t.Fatalf("the reservation read back as %+v (%v)", reserved, err)
	}

	// Publish builds a manifest this way, then names the revision it reserved.
	frozen, _, err := prepareManifest("lab", environment, desiredstate.Sources{
		Roots: []string{input},
		Files: []desiredstate.SourceFile{
			desiredstate.NewSourceFile(environment+"/environment.yaml", []byte("kind: Environment\n")),
		},
		Markers: []desiredstate.SourceFile{
			desiredstate.NewSourceFile(input+"/add-ons/_store/example/.bootwright-addon", []byte("example\n")),
		},
	})
	if err != nil {
		t.Fatalf("preparing the manifest: %v", diagnostics.Of(err))
	}
	frozen.Revision = revision
	data, err = encodeRecord(frozen, maxManifest)
	if err != nil {
		t.Fatal(err)
	}
	matchesGolden(t, "manifest", data, true)
	var read manifest
	if err := decodeRecord(data, maxManifest, &read); err != nil {
		t.Fatalf("decoding the manifest: %v", diagnostics.Of(err))
	}
	if err := validateManifest(read, "lab", revision, environment); err != nil || !reflect.DeepEqual(read, frozen) {
		t.Fatalf("the manifest read back as %+v (%v)", read, err)
	}
}

// The controller record is private shared-host evidence proved canonical by
// re-encoding, so its golden holds a binding naming the tool area its last
// stage sealed, retained tool sources, both tool area reservation shapes and
// both a shared and an exclusive host reservation.
func TestControllerRecordMatchesItsGolden(t *testing.T) {
	t.Parallel()
	value := syntheticControllerState(t)
	hostDigest, err := value.Host.PrivateDigest()
	if err != nil {
		t.Fatal(err)
	}
	sealed := strings.Repeat("c", 64)
	value.Bindings = []prerequisites.ControllerBinding{{Context: "lab", Machine: "controller", HostDigest: hostDigest, Tools: sealed}}
	value.ToolSources = []prerequisites.DependencySource{
		{ID: "tool-helm-v3.19.0", URL: "https://get.helm.sh/helm-v3.19.0-linux-amd64.tar.gz", SHA256: strings.Repeat("a", 64), Bytes: 4096},
	}
	value.Reservations = []infrastructureservices.HostReservation{
		{Context: "lab", Kind: "media", Service: "media", Keys: []string{"media:rhel-9.6-x86_64-boot.iso"}, Shared: true},
		{Context: "lab", Kind: "os-install", Service: "node-01", Keys: []string{"path:/srv/lab/node-01.iso", "path:/srv/lab/rhel"}},
	}
	areas := []controllerBundleReservation{
		{ID: strings.Repeat("0", 63) + "1", Mode: "reserved", Owner: &toolAreaOwner{Context: "lab", OwnershipID: "ctx-" + strings.Repeat("a", 32)}},
		{ID: sealed, Mode: "sealed", DirectoryDevice: 2049, DirectoryInode: 131080, DirectoryBirth: "b1761490000.000000005"},
	}
	data, err := encodeRecord(controllerRecord(value, areas), maxControllerState)
	if err != nil {
		t.Fatalf("encoding: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "controller-record", data, true)
	read, readAreas, err := decodeControllerRecord(data)
	if err != nil {
		t.Fatalf("decoding: %v", diagnostics.Of(err))
	}
	if !reflect.DeepEqual(read, value) || !reflect.DeepEqual(readAreas, areas) {
		t.Fatalf("the controller record read back as %+v, %+v", read, readAreas)
	}
	again, err := encodeRecord(controllerRecord(read, readAreas), maxControllerState)
	if err != nil || !bytes.Equal(again, data) {
		t.Fatalf("the controller record read back as different bytes (%v)", err)
	}
}
