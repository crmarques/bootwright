package physicalerase

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const eraseNetworkLineVectors = "../../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/physical_erase_network_lines.json"

func TestEraseNetworkLineVectorsMatchTheEraseImagesBootArguments(t *testing.T) {
	data, err := os.ReadFile(eraseNetworkLineVectors)
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Carried []struct {
			Line      string   `json:"line"`
			Arguments []string `json:"arguments"`
		} `json:"carried"`
		Refused []string `json:"refused"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Carried) == 0 || len(vectors.Refused) == 0 {
		t.Fatalf("carried = %d, refused = %d", len(vectors.Carried), len(vectors.Refused))
	}
	for _, vector := range vectors.Carried {
		network, carried := ParseBootNetwork(vector.Line)
		if !carried || !slices.Equal(network.Arguments(), vector.Arguments) {
			t.Errorf("%q carries %v, %v; want %v", vector.Line, carried, network.Arguments(), vector.Arguments)
		}
	}
	for _, line := range vectors.Refused {
		if network, carried := ParseBootNetwork(line); carried {
			t.Errorf("%q is carried as %+v", line, network)
		}
	}
}

func TestAnEraseWhoseInstallNetworkTheImageCannotRaiseIsAnUnmetRemovalPrerequisite(t *testing.T) {
	machine := eraseMachine()
	install := requestOf(t, labCatalog(metalProvider(), machine, sshKeySecret(api.MapValue(field("generated", api.MapValue())))), machine.Name())
	request, err := eraseRequest(machine, install)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	carried := request.Network
	bond := "network --bootproto=static --device=bond0 --bondslaves=eno1,eno2 --ip=192.0.2.10 --netmask=255.255.255.0 --hostname=metal-01 --bondopts="
	for _, test := range []struct {
		name, network string
		unmet         bool
	}{
		{"the frozen line", carried, false},
		{"a layer3+4 bond", bond + "mode=802.3ad;xmit_hash_policy=layer3+4\n", true},
		{"a carried bond", bond + "mode=802.3ad,miimon=100\n", false},
		{"an over-long interface name", strings.Replace(carried, "--device=", "--device=enp200s0f0np0x", 1), true},
		{"an invalid VLAN", strings.TrimSuffix(carried, "\n") + " --vlanid=4095 --interfacename=eno1.4095\n", true},
		{"an unknown field", strings.TrimSuffix(carried, "\n") + " --mtu=9000\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			request.Network = test.network
			canonical, err := request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			unmet, err := New(nil).RemovalPrerequisites(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: EraseBlockID(machine.Name()), Request: canonical}})
			if err != nil || len(unmet) != map[bool]int{false: 0, true: 1}[test.unmet] {
				t.Fatalf("unmet = %+v (%v)", unmet, err)
			}
			if test.unmet && (unmet[0].Kind != string(api.Machine) || unmet[0].Object != machine.Name() || unmet[0].Field != "spec.network" || !strings.Contains(unmet[0].Remedy, "onRemoval to retain")) {
				t.Fatalf("unmet = %+v", unmet[0])
			}
		})
	}
	if _, err := New(nil).RemovalPrerequisites(reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{Request: []byte("{")}}); err == nil {
		t.Fatal("an unreadable erase request was checked")
	}
}
