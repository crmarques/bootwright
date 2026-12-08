package physicalerase

import (
	"encoding/base64"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/substrate"
)

const (
	discoveredWWN    = "0x5000c500a1b2c3e7"
	discoveredSerial = "DISCOVERED-01"
	discoveredSize   = int64(480103981056)
)

func discoveredErase(t *testing.T, method string, size int64, data ...api.Value) (api.Object, installation.Request) {
	t.Helper()
	declared := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), declared, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), declared.Name())
	hardware := *install.Target.Hardware
	hardware.RootDevice, hardware.WWN, hardware.SerialNumber, hardware.SizeBytes = substrate.WWNDevicePath(discoveredWWN), discoveredWWN, discoveredSerial, size
	install.Target.Hardware = &hardware
	install.DiscoveryProof = &diskselection.Proof{Selected: diskselection.DiskIdentity{WWN: discoveredWWN, SerialNumber: discoveredSerial, SizeBytes: size}}
	return erasing(server(api.MapValue(field("discover", api.MapValue()))), method, data...), install
}

func TestADiscoveredRootIsErasedByTheIdentityTheInstallFroze(t *testing.T) {
	machine, install := discoveredErase(t, EraseLogicalOverwrite, discoveredSize, dataDisk("DATA-01", "8192", "0x5000c500a1b2c3d9", EraseMetadataClear))
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	want := EraseTarget{DeviceName: substrate.WWNDevicePath(discoveredWWN), Method: EraseLogicalOverwrite, SerialNumber: discoveredSerial, SizeBytes: discoveredSize, WWN: discoveredWWN}
	if len(request.Targets) != 2 || request.Root.Disposition != RootErased || request.Targets[request.Root.Target] != want {
		t.Fatalf("the discovered root erases %+v as %+v, want %+v", request.Targets, request.Root, want)
	}
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeEraseRequest(canonical); err != nil {
		t.Fatalf("the frozen discovered root does not decode: %v", err)
	}
	for name, tamper := range map[string]func(*EraseRequest){
		"another serial": func(r *EraseRequest) { r.Targets[r.Root.Target].SerialNumber = "DISCOVERED-02" },
		"another size":   func(r *EraseRequest) { r.Targets[r.Root.Target].SizeBytes = discoveredSize + 4096 },
		"a later proof": func(r *EraseRequest) {
			r.Install.Target.Hardware = &installation.Hardware{SerialNumber: "LATER-01", SizeBytes: discoveredSize}
		},
	} {
		changed := request
		changed.Targets = slices.Clone(request.Targets)
		changed.Install.Target.Hardware = request.Install.Target.Hardware
		tamper(&changed)
		frozen, _ := changed.Canonical()
		if _, err := DecodeEraseRequest(frozen); err == nil {
			t.Errorf("%s: a root target that is not the identity the installation froze decoded", name)
		}
	}
	unproved := install
	unproved.DiscoveryProof = nil
	if _, err := eraseRequest(machine, unproved); err == nil {
		t.Fatal("a discovered root with no frozen discovery proof planned an erase")
	}
	duplicate, again := discoveredErase(t, EraseMetadataClear, discoveredSize, dataDisk(discoveredSerial, "480103981056", "", EraseMetadataClear))
	if _, err := eraseRequest(duplicate, again); err == nil {
		t.Fatal("a data disk naming the discovered root planned a second erase target")
	}
}

func TestADiscoveredRootAbove896GiBRefusesLogicalOverwriteAtPlan(t *testing.T) {
	for _, test := range []struct {
		method  string
		size    int64
		refused bool
	}{
		{EraseLogicalOverwrite, 962072674304, false},
		{EraseLogicalOverwrite, 962072678400, true},
		{EraseMetadataClear, 962072678400, false},
	} {
		machine, install := discoveredErase(t, test.method, test.size)
		_, err := eraseRequest(machine, install)
		if test.refused {
			expectRefusal(t, err, "api.value")
			continue
		}
		if err != nil {
			t.Fatalf("%s of %d bytes: %v", test.method, test.size, diagnostics.Of(err))
		}
	}
}

func TestAMissingOrContradictoryInstallRecordRefusesBeforeTheWorker(t *testing.T) {
	completed := completedWith("")
	for name, test := range map[string]struct {
		state    reconciliation.BlockState
		evidence func(installation.Request, string) installation.Evidence
		change   func(*rootErase)
		code     string
	}{
		"no original record": {reconciliation.BlockDone, completed, func(e *rootErase) { e.execution.OriginalRemovalDependents = nil }, "erase.records-missing"},
		"another request digest": {reconciliation.BlockDone, completed, func(e *rootErase) {
			e.execution.OriginalRemovalDependents[0].Block.RequestDigest = "b" + e.execution.OriginalRemovalDependents[0].Block.RequestDigest[1:]
		}, "erase.records-missing"},
		"a completion that proves no installation": {reconciliation.BlockDone, func(install installation.Request, digest string) installation.Evidence {
			evidence := completed(install, digest)
			evidence.Postcondition = false
			return evidence
		}, nil, "install.records-missing"},
	} {
		t.Run(name, func(t *testing.T) {
			machine, install := discoveredErase(t, EraseLogicalOverwrite, discoveredSize)
			erase := frozenErase(t, machine, install, test.state, test.evidence)
			if test.change != nil {
				test.change(&erase)
			}
			runner, err := eraseRun(t, erase)
			if err == nil || len(runner.requests) != 0 || diagnostics.Of(err)[0].Code != test.code {
				t.Fatalf("the erase reached %d worker runs: %v, want %s", len(runner.requests), diagnostics.Of(err), test.code)
			}
		})
	}
	machine, install := discoveredErase(t, EraseLogicalOverwrite, discoveredSize)
	runner, err := eraseRun(t, frozenErase(t, machine, install, reconciliation.BlockDone, completed))
	if len(runner.requests) != 1 {
		t.Fatalf("a proved discovered root did not reach the worker: %v", diagnostics.Of(err))
	}
	if handed := runner.requests[0].MaterialValues["rootWWNBase64"]; handed != base64.StdEncoding.EncodeToString([]byte(discoveredWWN)) {
		t.Fatalf("the worker compares the root WWN %q, want the discovered %s", handed, discoveredWWN)
	}
}
