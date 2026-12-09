package installation

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/substrate"
)

// An apply names to its runner every refusal its target's pre-boot proof may
// make, each with the diagnostic that names this Machine, its controller and
// the remedy, so a refused proof reaches the operator as that diagnostic
// rather than as an adapter failure. A removal and an observation boot
// nothing, so they name none.
func TestAnApplyRemediesItsTargetsPreBootRefusalsByName(t *testing.T) {
	for _, arm := range []substrate.Arm{substrate.ArmLibvirt, substrate.ArmBaremetal} {
		for _, operation := range []string{"apply", "destroy", "observe"} {
			t.Run(string(arm)+" "+operation, func(t *testing.T) {
				call, request := execution(t, fixtureDigest)
				request.Target.Substrate, request.Target.Physical = arm, arm == substrate.ArmBaremetal
				call.Proved, call.Context = dependencyProof(), "lab-b"
				call.Continuation = "bootwright apply --context lab-b --authorize data-loss"
				marker, _ := MarkerFor(request, fixtureDigest)
				runner := &fakeRunner{}
				capability := New(nil).WithIdentities(&pinReader{})
				capability.runner = runner
				if _, err := capability.run(context.Background(), call, operation, request, marker, ""); err != nil {
					t.Fatalf("run: %v", diagnostics.Of(err))
				}
				got := map[string][]diagnostics.Diagnostic{}
				for reason, err := range runner.requests[0].Refusals {
					got[reason] = diagnostics.Of(err)
				}
				want := map[string][]diagnostics.Diagnostic{}
				if operation == "apply" {
					for reason, err := range substrate.PreBootRefusals(arm, "lab-b", call.Continuation, "rhel-01", request.Target.Controller.Endpoint) {
						want[reason] = diagnostics.Of(err)
					}
					if len(want[substrate.RefusalMachineRunning]) != 1 || request.Target.Controller.Endpoint == "" {
						t.Fatalf("the %s proof names %v at %q", arm, want, request.Target.Controller.Endpoint)
					}
					if running := got[substrate.RefusalMachineRunning]; len(running) != 1 ||
						!strings.HasSuffix(running[0].Remediation, ", then run bootwright apply --context lab-b --authorize data-loss") {
						t.Fatalf("the %s running refusal names %#v, not the apply's continuation", arm, running)
					}
					want["foreign-installation"] = diagnostics.Of(foreignInstallation("lab-b", request))
					want["installer-unfinished"] = diagnostics.Of(installerUnfinished("lab-b", call.Continuation, request))
					for reason, err := range mediaRefusals("lab-b", request) {
						want[reason] = diagnostics.Of(err)
					}
					for reason, err := range convergenceRefusals(call, request) {
						want[reason] = diagnostics.Of(err)
					}
					for reason, err := range keyPolicyRefusals(request, runner.requests[0].MaterialValues) {
						want[reason] = diagnostics.Of(err)
					}
					if request.Requires.SELinux {
						want["selinux-unproved"] = diagnostics.Of(selinuxUnproved(request))
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("the run names %#v, want %#v", got, want)
				}
			})
		}
	}
}
