package physicalerase

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const eraseBootNetworkVectors = "../../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/physical_erase_boot_networks.json"

// The installations whose boot-network facts the erase image's profile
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

type bootNetworkVector struct {
	Name string                   `json:"name"`
	Fact installation.BootNetwork `json:"fact"`
}

func bootNetworkVectors(t *testing.T) (carried, refused []bootNetworkVector) {
	t.Helper()
	data, err := os.ReadFile(eraseBootNetworkVectors)
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Carried []struct {
			bootNetworkVector
			Profiles   map[string]string `json:"profiles"`
			Activation []string          `json:"activation"`
		} `json:"carried"`
		Refused []bootNetworkVector `json:"refused"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors.Carried {
		carried = append(carried, vector.bootNetworkVector)
	}
	return carried, vectors.Refused
}

// Every boot-network fact the erase image's profile vectors hold is the fact
// of an installation the installer accepts, and the Go predicate and the
// Python renderer (test_physical_erase_boot.py) read the same refused facts.
func TestEraseBootNetworkVectorsAreTheInstallersOwnFacts(t *testing.T) {
	carried, refused := bootNetworkVectors(t)
	if len(carried) != len(installerNetworks) || len(refused) == 0 {
		t.Fatalf("the vectors hold %d carried and %d refused facts, want one for each of %d installations and some refused", len(carried), len(refused), len(installerNetworks))
	}
	for _, vector := range carried {
		input, found := installerNetworks[vector.Name]
		if !found {
			t.Fatalf("vector %q names no installation", vector.Name)
		}
		if _, err := installation.NetworkLine(input); err != nil {
			t.Fatalf("%s: the installer refuses its own input: %v", vector.Name, diagnostics.Of(err))
		}
		if fact := installation.BootNetworkOf(input); !reflect.DeepEqual(fact, vector.Fact) {
			t.Errorf("%s: the installer's fact is %+v, the vector holds %+v", vector.Name, fact, vector.Fact)
		}
		if reason := installation.ValidateBootNetwork(vector.Fact); reason != "" {
			t.Errorf("%s: a carried fact refuses: %s", vector.Name, reason)
		}
	}
	for _, vector := range refused {
		if installation.ValidateBootNetwork(vector.Fact) == "" {
			t.Errorf("%s: a refused fact %+v is carried", vector.Name, vector.Fact)
		}
	}
}

func plannedErase(t *testing.T, catalog api.Catalog, machine string) (EraseRequest, []string) {
	t.Helper()
	input := planInput(reconciliation.Destroy)
	input.State = compilation.NewState(catalog, catalog, nil)
	plan, err := New(nil).WithMedia(labMedia()).Plan(context.Background(), input)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	for index, definition := range plan.Definitions {
		if definition.Object == machine {
			request, err := DecodeEraseRequest(definition.Request)
			if err != nil {
				t.Fatal(err)
			}
			return request, plan.Reservations[index].Keys
		}
	}
	t.Fatalf("no erase of %s planned", machine)
	return EraseRequest{}, nil
}

// The planned erase freezes the typed boot-network fact of the installation's
// own inputs and its own private publication, which it reserves, beside and
// never inside the installation's.
func TestThePlannedEraseFreezesATypedBootNetworkAndItsOwnReservedPublication(t *testing.T) {
	machine := eraseMachine()
	catalog := labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue()))))
	request, keys := plannedErase(t, catalog, machine.Name())
	installed := requestOf(t, catalog, machine.Name())
	if reason := installation.ValidateBootNetwork(request.Network); reason != "" || request.Network.Address != request.Source.Address {
		t.Fatalf("network = %+v (%s), want the carried fact of %s", request.Network, reason, request.Source.Address)
	}
	for _, line := range strings.Split(installed.Kickstart, "\n") {
		if strings.HasPrefix(line, "network ") && !strings.Contains(line, "--device="+request.Network.Interface+" ") && request.Network.Type == "ethernet" {
			t.Fatalf("the fact names %s, the installer's line %q another device", request.Network.Interface, line)
		}
	}
	erase, install := request.Publication.Path, installed.Private.Path
	if !strings.Contains(erase, "/private/os-erase/machines/"+machine.Name()+"/") || strings.HasPrefix(erase, install) || strings.HasPrefix(install, erase) ||
		request.Publication.CertificateRef == "" || !strings.HasPrefix(request.Publication.URL, "https://") {
		t.Fatalf("erase publication %+v, install publication %s", request.Publication, install)
	}
	if !slices.Contains(keys, infrastructureservices.PathReservationKey(erase).String()) {
		t.Fatalf("the erase reserves %v, not its publication %s", keys, erase)
	}
	if request.Root != (EraseRoot{Disposition: RootErased, Target: 0}) || len(request.Targets) == 0 {
		t.Fatalf("root = %+v over %+v", request.Root, request.Targets)
	}
}

// An erase whose frozen boot network the erase image cannot raise is an unmet
// removal prerequisite naming the Machine and spec.network, which the engine
// refuses as plan.removal-unavailable before anything is bound.
func TestAnEraseNetworkTheImageCannotRaiseIsAnUnmetRemovalPrerequisite(t *testing.T) {
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	block := func(request EraseRequest) reconciliation.Block {
		canonical, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Object: machine.Name(), Request: canonical}}
	}
	if unmet, err := New(nil).RemovalPrerequisites(block(request)); err != nil || len(unmet) != 0 {
		t.Fatalf("a carried network = %+v (%v)", unmet, err)
	}
	request.Network.BondPorts = []string{"eno2"}
	unmet, err := New(nil).RemovalPrerequisites(block(request))
	if err != nil || len(unmet) != 1 || unmet[0].Kind != string(api.Machine) || unmet[0].Object != machine.Name() || unmet[0].Field != "spec.network" ||
		!strings.Contains(unmet[0].Reason, "erase image could not raise") || !strings.Contains(unmet[0].Remedy, "onRemoval to retain") {
		t.Fatalf("an uncarried network = %+v (%v)", unmet, err)
	}
}

// Coverage reads the root disposition the request froze, and a request whose
// frozen disposition disagrees with its targets never decodes.
func TestCoverageReadsTheFrozenRootDisposition(t *testing.T) {
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	frozen := func(request EraseRequest, relaxation string) reconciliation.Block {
		canonical, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: EraseBlockID(machine.Name()), Object: machine.Name(), Kind: installation.Kind,
			Implementation: EraseImplementation, Request: canonical, Relaxation: relaxation}}
	}
	if request.Root.Disposition != RootErased {
		t.Fatalf("root = %+v", request.Root)
	}
	for relaxation, want := range map[string]string{"": reconciliation.CoverageRootErased, "metadataClear": reconciliation.CoverageRootCleared, "retain": reconciliation.CoverageWaived} {
		if got := New(nil).Coverage(frozen(request, relaxation)); got != want {
			t.Errorf("relaxation %q covers %q, want %q", relaxation, got, want)
		}
	}
	cleared := request
	cleared.Targets = slices.Clone(request.Targets)
	cleared.Targets[request.Root.Target].Method = EraseMetadataClear
	cleared.Root.Disposition = RootCleared
	if got := New(nil).Coverage(frozen(cleared, "")); got != reconciliation.CoverageRootCleared {
		t.Fatalf("a cleared root covers %q", got)
	}
	for _, tampered := range []EraseRoot{{Disposition: RootErased, Target: len(request.Targets)}, {Disposition: RootRetained, Target: -1}, {Disposition: RootCleared, Target: request.Root.Target}} {
		changed := request
		changed.Root = tampered
		canonical, _ := changed.Canonical()
		if _, err := DecodeEraseRequest(canonical); err == nil {
			t.Errorf("a request freezing %+v decoded", tampered)
		}
		if got := New(nil).Coverage(frozen(changed, "")); got != "" {
			t.Errorf("a request freezing %+v covers %q", tampered, got)
		}
	}
}
