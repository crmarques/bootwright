package agentinstall

import (
	"testing"

	"github.com/crmarques/bootwright/internal/substrate"
)

// A node whose firmware cycle is enforced gives the install its stop grace,
// which the install's deadline counts.
func TestTheFirmwareGraceIsCountedInTheInstallDeadline(t *testing.T) {
	nodes := []Node{{}, {Firmware: &Firmware{Mode: substrate.FirmwareModeEnforce}}}
	request := InstallRequest{Nodes: nodes, Termination: firmwareTermination(nodes)}
	if got := request.Termination.Grace(); got != substrate.FirmwareStopGrace {
		t.Fatalf("an enforced node declares a %v grace, want %v", got, substrate.FirmwareStopGrace)
	}
	if request.Deadline() != installDeadline(request.Budgets, len(nodes))+substrate.FirmwareStopGrace {
		t.Fatalf("the install deadline %v does not count its grace", request.Deadline())
	}
	if firmwareTermination([]Node{{}, {Firmware: &Firmware{Mode: substrate.FirmwareModeProve}}}) != nil {
		t.Fatal("a proved firmware declares a stop grace")
	}
}
