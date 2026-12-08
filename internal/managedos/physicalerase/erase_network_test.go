package physicalerase

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/installation"
)

const eraseNetworkLineVectors = "../../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/physical_erase_network_lines.json"

// The installations whose Kickstart network lines the erase image's profile
// vectors hold, each by the vector's name.
var installerNetworks = map[string]installation.Installation{
	"ethernet": {Address: "192.0.2.10", Prefix: 24, Hostname: "metal-01", Interface: "eno1", InterfaceType: "ethernet"},
	"bond-layer3+4": {Address: "192.0.2.10", Prefix: 24, Hostname: "metal-01", Gateway: "192.0.2.1", Nameservers: []string{"192.0.2.53"},
		Interface: "bond0", InterfaceType: "bond", BondPorts: []string{"eno1", "eno2"},
		BondOptions: []string{"mode=802.3ad", "lacp_rate=fast", "miimon=100", "xmit_hash_policy=layer3+4"}},
	"bond-arp-targets": {Address: "192.0.2.10", Prefix: 24, Hostname: "metal-01", Gateway: "192.0.2.1",
		Interface: "bond0", InterfaceType: "bond", BondPorts: []string{"eno1", "eno2"},
		BondOptions: []string{"mode=active-backup", "arp_interval=1000", "arp_ip_target=192.0.2.1,192.0.2.2"}},
	"vlan": {Address: "192.0.2.10", Prefix: 24, Hostname: "metal-01", Interface: "eno1.20", InterfaceType: "vlan", VLANBase: "eno1", VLANID: 20},
	"vlan-over-bond": {Address: "198.51.100.20", Prefix: 24, Hostname: "metal-1.example.test", Gateway: "198.51.100.1",
		Nameservers: []string{"192.0.2.1", "192.0.2.2"}, Interface: "bond0.120", InterfaceType: "vlan", VLANBase: "bond0", VLANID: 120,
		BondPorts: []string{"enp1s0", "enp2s0"}, BondOptions: []string{"mode=active-backup", "miimon=100"}},
	"vlan-over-bond-plus-names": {Address: "192.0.2.10", Prefix: 24, Hostname: "metal-01", Interface: "+v120", InterfaceType: "vlan",
		VLANBase: "bond+0", VLANID: 120, BondPorts: []string{"-p1", "p.2"}, BondOptions: []string{"mode=active-backup"}},
	"vlan-long-name": {Address: "192.0.2.10", Prefix: 26, Hostname: "metal-01", Interface: "mgmt", InterfaceType: "vlan",
		VLANBase: "enp200s0f0np0", VLANID: 4094},
}

// Every network line the erase image's profile vectors hold is the installer's
// own line for an installation, so the erase image is proved against the
// lines the installer writes, bond options it accepts included.
func TestEraseNetworkVectorsAreTheInstallersOwnLines(t *testing.T) {
	data, err := os.ReadFile(eraseNetworkLineVectors)
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Carried []struct {
			Name string `json:"name"`
			Line string `json:"line"`
		} `json:"carried"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Carried) != len(installerNetworks) {
		t.Fatalf("the vectors hold %d lines, want one for each of %d installations", len(vectors.Carried), len(installerNetworks))
	}
	for _, vector := range vectors.Carried {
		input, found := installerNetworks[vector.Name]
		if !found {
			t.Fatalf("vector %q names no installation", vector.Name)
		}
		line, err := installation.NetworkLine(input)
		if err != nil || line != vector.Line {
			t.Errorf("%s: the installer writes %q (%v), the vector holds %q", vector.Name, line, diagnostics.Of(err), vector.Line)
		}
	}
}

// The erase request freezes the installation's network line unchanged and its
// content digest stays the one the contract golden pins: the erase image
// renders its network profiles from that line in the erase automation alone.
func TestTheEraseRequestFreezesTheInstallersNetworkLineAndItsDigestStays(t *testing.T) {
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	var lines []string
	for _, line := range strings.Split(install.Kickstart, "\n") {
		if strings.HasPrefix(line, "network ") {
			lines = append(lines, line+"\n")
		}
	}
	if len(lines) != 1 || request.Network != lines[0] {
		t.Fatalf("network = %q, the Kickstart's lines = %q", request.Network, lines)
	}
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if digest := sha256.Sum256(canonical); hex.EncodeToString(digest[:]) != "8ee99efd7d9d5e05fe7e6042e2ea375b25fdadd866f6684ea460f4991282b5e0" {
		t.Fatalf("the frozen erase request moved to %x", digest)
	}
	if EraseContentDigest() != "28b54602c342664cec589e414e963b07f36d01a014bc7431798939a33826fa9e" {
		t.Fatalf("EraseContentDigest = %s", EraseContentDigest())
	}
}
