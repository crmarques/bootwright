package installation

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// update rewrites each golden this package compares instead of comparing it:
// ./scripts/go test ./internal/managedos/installation -run Golden -update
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

// passesTheTemplateGuard plans a frozen request through the guard every plan
// applies, which refuses a template delimiter in any string Bootwright derives.
func passesTheTemplateGuard(t *testing.T, canonical []byte) {
	t.Helper()
	definition := reconciliation.BlockDefinition{Kind: "Machine", Object: "rhel-01", Request: canonical}
	if err := lifecycle.RefuseTemplateDelimiters(testContext, []reconciliation.BlockDefinition{definition}); err != nil {
		t.Errorf("the plan guard refuses the request: %v", diagnostics.Of(err))
	}
}

// A physical installation that imports the server's certificate through a
// controller anchored by its own bundle publishes its installer image only
// beneath its private subtree, so it freezes no public image. It is pinned
// from a literal so every key it freezes is in a golden the role's argument
// specification is checked against, and the golden must decode as this
// build's request.
func TestAPhysicalLiteralRequestReadsBackFromItsGolden(t *testing.T) {
	request := Request{
		Address: "198.51.100.41/24", BootMedia: Media{Name: bootImageName, SHA256: bootDigest, Size: 1105199104}, Budgets: installationBudgets,
		ExpectedRelease: "9.8",
		FleetKeyRef:     "bootwright-machine-key", HostKeyPath: HostKeyPath, Hostname: "metal-01.lab.example.test",
		Identity:           Identity{Block: BlockID("metal-01"), Context: testContext, Object: "metal-01", Profile: "rhel-9-8"},
		InstallerArguments: []string{"ifname=enp1s0:52:54:00:9a:1b:01"},
		Kickstart:          "text\n",
		MarkerPath:         MarkerPath,
		Network: Network{
			CheckpointSeconds: networkCheckpointSeconds,
			Document: map[string]any{"interfaces": []any{map[string]any{
				"name": "enp1s0", "type": "ethernet", "state": "up", "mtu": int64(1500),
				"ipv4": map[string]any{"enabled": true, "dhcp": false, "address": []any{map[string]any{"ip": "198.51.100.41", "prefix-length": int64(24)}}},
			}}},
			DocumentPath: NetworkDocumentPath,
			MarkerPath:   NetworkMarkerPath,
		},
		Placement:  machineref.Placement{Connection: machineref.ConnectionLocal, Machine: "controller"},
		Requires:   Requires{SELinux: true},
		SELinux:    machineref.SELinuxManaged,
		Private:    &Publication{Path: "/srv/private/os/metal-01", URL: "https://artifacts.lab.example.test/private/os/metal-01"},
		ServedRoot: "/srv",
		Target: Target{
			Channel: substrate.ChannelDeliveredKey,
			Controller: Controller{
				CredentialsRef: "lab-bmc-credentials", Endpoint: "https://bmc-01.lab.example.test/redfish/v1/Systems/1",
				TLSVerify: true, TrustBundleRef: "lab-bmc-ca", TLSVerification: "certificate",
				VirtualMedia: VirtualMedia{EnableVerification: true, RemoveCertificate: true, Trust: substrate.TrustImportCertificate},
			},
			Hardware: &Hardware{ClearOnInstall: []ClearTarget{clearTarget("5000000000000001", "SYNTHETIC-CEPH-01", 2000398934016)},
				Interfaces: []Interface{{MACAddress: "52:54:00:9a:1b:01", Name: "enp1s0"}}, RootDevice: "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4",
				SerialNumber: "SYNTHETIC-ROOT-01", SizeBytes: 480103981056, WWN: "0x5000c500a1b2c3d4"},
			HostKeyRef: "metal-01-host-key", HostKeyType: "ed25519", Physical: true, Substrate: substrate.ArmBaremetal,
		},
		TLSCertificateRef: "lab-artifacts-tls",
		User:              installUser,
		Version:           RequestVersion,
	}
	request.Target.MachinePort = substrate.NewMachinePort(substrate.ArmBaremetal, substrate.Controller{
		Endpoint: request.Target.Controller.Endpoint, TLSVerify: true, TrustBundleRef: "lab-bmc-ca", TLSVerification: "certificate"}, "")
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatalf("freezing: %v", diagnostics.Of(err))
	}
	matchesGolden(t, "request-physical-literal", canonical, false)
	golden, err := os.ReadFile(filepath.Join("testdata", "request-physical-literal.golden"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, golden); err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRequest(compact.Bytes())
	if err != nil {
		t.Fatalf("decoding the golden: %v", diagnostics.Of(err))
	}
	if clear := decoded.Target.Hardware.ClearOnInstall; len(clear) != 1 || len(clear[0].Intervals) != 6 || clear[0].Intervals[5].Offset != 2000264716288 {
		t.Fatalf("the golden lost its clear target: %+v", clear)
	}
	if decoded.Target.Controller.TrustBundleRef != "lab-bmc-ca" || !slices.Contains(decoded.SecretReferences(), "lab-bmc-ca") {
		t.Fatalf("the golden lost its controller bundle: %+v", decoded.Target.Controller)
	}
}

// The frozen request is what a plan's digest covers and what the adapter
// reads, Kickstart included, so every byte of it is contract. Each request is
// compared with its golden and still decodes as the version this build writes.
// Each is frozen at the fixture's store records, as a plan freezes it, so its
// golden carries every image's recorded size and SHA-256. The checksummed case
// declares its boot media digest in the prefixed, uppercase form admission
// accepts, which matches the record and so freezes exactly what the plain case
// freezes; a hosted tree declares no digest. The site-services case
// resolves names and time through external services at their declared
// addresses. The SSH-placed case puts the artifact server on a host declaring
// every field a placement freezes. That shape is refused before registration,
// because the installer image is built on the controller, so no plan freezes
// it; it is pinned only for the request's SSH placement arm, which the role's
// argument specification still admits.
func TestTheFrozenRequestsMatchTheirGoldens(t *testing.T) {
	checksummed := api.NewObject(api.MachineImage, "rhel-9-8-boot", api.Value{}, api.MapValue(
		text("bootMedia", "local-media:rhel-9.8-x86_64-boot.iso"),
		text("checksum", "SHA256:"+strings.ToUpper(strings.Repeat("0123456789abcdef", 4))),
	))
	sshPlaced := labCatalog(servicesHost(), artifactServer(text("machineRef", "services"), text("bindAddress", "192.0.2.2")))
	want := []lifecycle.Refusal{{Kind: "Machine", Name: "rhel-01",
		Reason: "a managed-OS installation builds and publishes its installer image on the controller, and ArtifactServer/lab-artifacts is placed on Machine/services",
		Remediation: "place ArtifactServer/lab-artifacts on the controller Machine, or select a server placed there in " +
			"spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint on MachineInstallProfile/rhel-9-8"}}
	if refused := Refusals(sshPlaced); !slices.Equal(refused, want) {
		t.Fatalf("the SSH-placed shape is refused by %+v, want only the off-controller image server", refused)
	}
	for name, catalog := range map[string]api.Catalog{
		"lab-rhel": labCatalog(), "lab-rhel-checksummed": labCatalog(checksummed),
		"lab-rhel-ssh-placed": sshPlaced, "lab-rhel-site-services": siteServicesCatalog(),
		"lab-rhel-https-tree":             labCatalog(httpsTreeProfile(installProfile())),
		"lab-rhel-encrypted":              labCatalog(encryptingProfile()),
		"lab-rhel-nohome":                 labCatalog(withHomePartition(installProfile(), "none")),
		"lab-rhel-encrypted-nohome":       labCatalog(withHomePartition(encryptingProfile(), "none")),
		"lab-rhel-registered":             labCatalog(registeringProfile(), rhelEntitlement()),
		"lab-rhel-updated":                labCatalog(updatingProfile(), rhelEntitlement()),
		"lab-rhel-satellite":              labCatalog(updatingProfile(), satelliteEntitlement()),
		"lab-rhel-satellite-content-view": labCatalog(updatingProfile(), selectedSatelliteEntitlement()),
		"lab-rhel-subscription-source":    subscriptionSourceCatalog(),
	} {
		t.Run(name, func(t *testing.T) {
			request := pinnedRequest(t, catalog)
			canonical, err := request.Canonical()
			if err != nil {
				t.Fatalf("freezing: %v", diagnostics.Of(err))
			}
			matchesGolden(t, "request-"+name, canonical, false)
			passesTheTemplateGuard(t, canonical)
			if _, err := DecodeRequest(canonical); err != nil {
				t.Fatalf("decoding: %v", diagnostics.Of(err))
			}
		})
	}
}

// The protocol plugin publishes evidence through a channel that encodes with
// sorted keys and no spaces (plugins/module_utils/controller_channel.py), which
// Freeze proves is also how Go encodes it. Each golden is what
// managedos_install_protocol.py publishes for one run over the lab-rhel
// request, whose profile hosts a package tree, and the reading that run's
// resolution takes accepts exactly those bytes.
func TestEvidenceMatchesItsGoldens(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	digest := strings.Repeat("1", 64)
	marker, err := MarkerFor(request, digest)
	if err != nil {
		t.Fatal(err)
	}
	updated := pinnedRequest(t, labCatalog(updatingProfile(), rhelEntitlement()))
	updatedMarker, err := MarkerFor(updated, digest)
	if err != nil {
		t.Fatal(err)
	}
	satellite := pinnedRequest(t, labCatalog(updatingProfile(), satelliteEntitlement()))
	satelliteMarker, err := MarkerFor(satellite, digest)
	if err != nil {
		t.Fatal(err)
	}
	satelliteUpdate := completedUpdate(satellite)
	satelliteUpdate.Pin = pinContentView
	for name, test := range map[string]struct {
		evidence Evidence
		validate func([]byte) error
	}{
		// presence() after an apply: the guest answers with the frozen marker
		// on its own key, runs with its media ejected, and the image and the
		// whole tree, extracted from the frozen DVD, are published.
		"completed": {
			Evidence{
				Address: NewAddressText(request.Address), HostKey: NewGuestText("ssh-ed25519 AAAAHOST"), Image: true, Marker: NewGuestText(string(marker)),
				Postcondition: true, Power: "On", Reachable: true, Request: Digest(digest), Tree: true, TreeContent: true,
				TreeIdentity: Digest(dvdDigest), Network: true, NetworkReading: NetworkCompared, NetworkReboot: true, NetworkDifferences: []NetworkDifference{}, SELinux: true,
				OS:     OSEvidence{ID: "rhel", Kernel: "5.14.0-570.12.1.el9_6.x86_64", VersionID: "9.8"},
				Update: UpdateEvidence{State: updateNone},
			},
			func(data []byte) error { return ValidatePresence(data, request, digest, string(marker)) },
		},
		// presence() after an apply that updated within its release: the
		// worker recorded the update complete after the reboot it needed.
		"completed-updated": {
			Evidence{
				Address: NewAddressText(updated.Address), HostKey: NewGuestText("ssh-ed25519 AAAAHOST"), Image: true, Marker: NewGuestText(string(updatedMarker)),
				Postcondition: true, Power: "On", Reachable: true, Request: Digest(digest), Tree: true, TreeContent: true,
				TreeIdentity: Digest(dvdDigest), Network: true, NetworkReading: NetworkCompared, NetworkReboot: true, NetworkDifferences: []NetworkDifference{}, SELinux: true,
				Registration: RegistrationEvidence{Consumer: "11111111-2222-4333-8444-555555555555", State: registrationOwned},
				Update:       completedUpdate(updated),
				OS:           OSEvidence{ID: "rhel", VersionID: OSToken(updated.ExpectedRelease)},
			},
			func(data []byte) error { return ValidatePresence(data, updated, digest, string(updatedMarker)) },
		},
		// presence() after an apply registered with a Satellite that offers
		// no such release, so the activation key's content view pins it.
		"completed-satellite": {
			Evidence{
				Address: NewAddressText(satellite.Address), HostKey: NewGuestText("ssh-ed25519 AAAAHOST"), Image: true, Marker: NewGuestText(string(satelliteMarker)),
				Postcondition: true, Power: "On", Reachable: true, Request: Digest(digest), Tree: true, TreeContent: true,
				TreeIdentity: Digest(dvdDigest), Network: true, NetworkReading: NetworkCompared, NetworkReboot: true, NetworkDifferences: []NetworkDifference{}, SELinux: true,
				Registration: RegistrationEvidence{Consumer: "11111111-2222-4333-8444-555555555555", State: registrationOwned},
				Update:       satelliteUpdate,
				OS:           OSEvidence{ID: "rhel", VersionID: OSToken(satellite.ExpectedRelease)},
			},
			func(data []byte) error { return ValidatePresence(data, satellite, digest, string(satelliteMarker)) },
		},
		// absence() once every published path is gone.
		"removed": {
			Evidence{Absent: true, NetworkDifferences: []NetworkDifference{}, Postcondition: true, Request: Digest(digest)},
			func(data []byte) error { return ValidateAbsence(data, digest) },
		},
		// An observed presence() for an apply stopped before it published
		// anything: the controller reports the machine off and nothing else
		// is found, which is positive no effect.
		"no-effect": {
			Evidence{Address: NewAddressText(request.Address), NetworkDifferences: []NetworkDifference{}, Power: "Off", Request: Digest(digest)},
			func(data []byte) error { return ValidateNoEffect(data, digest) },
		},
		// Shared tree content survives this machine's completed withdrawal.
		"removal-partial-tree": {
			Evidence{Address: NewAddressText(request.Address), NetworkDifferences: []NetworkDifference{}, Request: Digest(digest), TreeContent: true},
			func(data []byte) error { return ValidateWithdrawn(data, digest) },
		},
		// Only the machine's work area is unfinished withdrawal here.
		"removal-remnants": {
			Evidence{Address: NewAddressText(request.Address), NetworkDifferences: []NetworkDifference{}, Request: Digest(digest), TreeStaging: true, Work: true},
			func(data []byte) error { return ValidateWithdrawalUnfinished(data, digest) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			canonical, err := reconciliation.Freeze(test.evidence, "installation evidence")
			if err != nil {
				t.Fatalf("encoding: %v", diagnostics.Of(err))
			}
			matchesGolden(t, "evidence-"+name, canonical, false)
			if err := test.validate(canonical); err != nil {
				t.Fatalf("the %s evidence was refused: %v", name, diagnostics.Of(err))
			}
		})
	}
}
