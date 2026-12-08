package installation

import (
	"testing"

	"github.com/crmarques/bootwright/internal/substrate"
)

// An enforced firmware cycle declares the stop grace its ForceOff needs, and
// the deadline counts it, so a stop near the deadline still sends it.
func TestTheFirmwareGraceIsCountedInTheDeadline(t *testing.T) {
	request := Request{Target: Target{Substrate: substrate.ArmBaremetal, Physical: true, Firmware: &Firmware{Mode: substrate.FirmwareModeEnforce}}}
	request.freezeDerived()
	if got := request.Termination.Grace(); got != substrate.FirmwareStopGrace {
		t.Fatalf("an enforced firmware cycle declares a %v grace, want %v", got, substrate.FirmwareStopGrace)
	}
	ungraced := request
	ungraced.Termination = nil
	if request.Deadline() != ungraced.Deadline()+substrate.FirmwareStopGrace {
		t.Fatalf("the deadline %v does not count the %v grace over %v", request.Deadline(), substrate.FirmwareStopGrace, ungraced.Deadline())
	}
	for _, firmware := range []*Firmware{nil, {Mode: substrate.FirmwareModeProve}} {
		request.Target.Firmware = firmware
		request.freezeDerived()
		if request.Termination != nil {
			t.Fatalf("firmware %+v declares a stop grace", firmware)
		}
	}
}
