package main

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

func TestRegisteredArmRequestsPreserveCanonicalBytes(t *testing.T) {
	vsphere, _, _ := registeredVSphereProof(t)
	proofs := []lifecycle.BlockEvidence{
		substratePowerProof(t, "baremetal", baremetal.Implementation, "server", "request-claim-bundle.golden", "evidence-proved.golden",
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"),
		kubevirtPowerProof(t, nil),
		kubevirtPowerProof(t, func(request *kubevirt.MachineRequest, _ *kubevirt.MachineEvidence) {
			request.KubeconfigRef, request.HostCluster = "", "host"
		}),
		substratePowerProof(t, "libvirt", libvirt.MachineImplementation, "rhel-01", "request-machine-ssd.golden", "evidence-machine-ssd.golden",
			"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"),
		vsphere,
	}
	var output bytes.Buffer
	for _, proof := range proofs {
		request, _, err := registeredMachineRequest(proof, power.Stop)
		if err != nil {
			t.Fatal(err)
		}
		canonical, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "%s %s\n", proof.Implementation, canonical)
	}
	matchesTextGolden(t, "registered-power-requests", output.Bytes())
}
