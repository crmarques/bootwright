package clients

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

var updateFrozenRequests = flag.Bool("update", false, "rewrite testdata/frozen_requests.golden")

// The Environment no longer declares a libvirt release, but the frozen
// controller request keeps its libvirt member byte for byte: latest when the
// libvirt client or the hypervisor is selected and empty otherwise, so no
// request digest moves (B676; the member leaves with WP8.56).
func TestTheFrozenControllerRequestKeepsItsLibvirtMember(t *testing.T) {
	capability := stage(&fakeTools{}, newDnf(), &fakeSetup{}, &fakeInstaller{})
	var out bytes.Buffer
	for _, block := range []reconciliation.Block{
		planBlock(t, capability, stateOf(libvirtGraph(cluster())...), reconciliation.Apply),
		planBlock(t, capability, stateOf(environment(), machine()), reconciliation.Apply),
	} {
		out.Write(block.Request)
		out.WriteByte('\n')
	}
	path := filepath.Join("testdata", "frozen_requests.golden")
	if *updateFrozenRequests {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(want, out.Bytes()) {
		t.Fatalf("the frozen controller requests moved (%v):\ngolden %s\ngot    %s", err, want, out.Bytes())
	}
}
