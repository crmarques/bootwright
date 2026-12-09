package infrastructureservices

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestUseConflictsReportEachHeldKeyOnceAgainstAUse(t *testing.T) {
	held := []HostReservation{
		{Context: "alpha", Kind: "substrate-physical", Service: "node", Keys: []string{"bmc:bmc.example:443/abc", "bmc:bmc.example:443/abc"}},
		{Context: "lab", Kind: "substrate-physical", Service: "own", Keys: []string{"bmc:bmc.example:443/abc"}},
		{Context: "beta", Kind: "substrate-physical", Service: "shared", Keys: []string{"bmc:bmc.example:443/abc"}, Shared: true},
		{Context: "gamma", Kind: "substrate-physical", Service: "far", Keys: []string{"bmc:other.example:443/abc"}},
	}
	use := HostReservation{Context: "lab", Kind: "substrate-physical", Service: "node", Keys: []string{"bmc:bmc.example:443/abc"}}
	found := UseConflicts(held, use)
	if len(found) != 2 || found[0].Held.Context != "alpha" || found[1].Held.Context != "beta" || found[0].HeldKey != "bmc:bmc.example:443/abc" || found[0].WantedKey != use.Keys[0] {
		t.Fatalf("conflicts = %+v", found)
	}
	shared := use
	shared.Shared = true
	if found := UseConflicts(held[2:3], shared); len(found) != 0 {
		t.Errorf("two shared claims conflict: %+v", found)
	}
	if found := UseConflicts(held[2:3], use); len(found) != 1 || found[0].Held.Context != "beta" {
		t.Errorf("an exclusive use beside a shared holder = %+v", found)
	}
}

func TestUseDiagnosticNamesWhatTheUsedKeyClassMeans(t *testing.T) {
	for class, want := range map[string]string{
		"bmc":        "the management controller endpoint Machine/node is driven through",
		"bmc-media":  "the management controller's shared media and verification settings Machine/node uses",
		"bmc-system": "the system UUID Machine/node's pin records",
		"bmc-mac":    "a MAC address Machine/node declares",
		"socket":     "socket 0.0.0.0:53 that Machine/node uses",
	} {
		key := class + ":x"
		if class == "socket" {
			key = "socket:0.0.0.0:53"
		}
		conflict := Conflict{
			Held:      HostReservation{Context: "alpha", Kind: "substrate-physical", Service: "held", Keys: []string{key}},
			Wanted:    HostReservation{Context: "lab", Kind: "substrate-physical", Service: "node", Keys: []string{key}},
			HeldKey:   key,
			WantedKey: key,
		}
		got := UseDiagnostic(conflict)
		if got.Code != "controller.conflict" || got.Severity != "error" || !strings.Contains(got.Message, "context alpha holds "+want+", for Machine/held") ||
			!strings.HasSuffix(got.Message, "so this context may not drive that machine and nothing was sent to it") {
			t.Errorf("%s: message = %q", class, got.Message)
		}
		if !strings.HasPrefix(got.Remediation, "act on the machine through context alpha, or run bootwright destroy --context alpha first") {
			t.Errorf("%s: remediation = %q", class, got.Remediation)
		}
		if class == "bmc" && !strings.HasSuffix(got.Remediation, ", or change spec.hardware.bmc.address on Machine/node") {
			t.Errorf("bmc remediation = %q", got.Remediation)
		}
		if got.Object == nil || got.Object.Kind != "Machine" || got.Object.Name != "node" {
			t.Errorf("%s: object = %+v", class, got.Object)
		}
	}
	unnamed := Conflict{
		Held:    HostReservation{Context: "alpha", Kind: "custom", Service: "h"},
		Wanted:  HostReservation{Context: "lab", Kind: "custom", Service: "w"},
		HeldKey: "path:/x", WantedKey: "path:/x",
	}
	if got := UseDiagnostic(unnamed); got.Object != nil || !strings.Contains(got.Message, "a path reservation that custom w uses") {
		t.Errorf("an unnamed claim kind = %+v", got)
	}
}

func TestClaimKindNamesObjectOnlyForKindsWithAnAPIObject(t *testing.T) {
	for kind, want := range map[string]bool{"proxy": true, "dns": true, "substrate-machine": true, "os-install": true, "cluster-media": false, "": false, "unknown": false} {
		if got := ClaimKindNamesObject(kind); got != want {
			t.Errorf("ClaimKindNamesObject(%q) = %t, want %t", kind, got, want)
		}
	}
}

func TestReleaseFailureNamesTheRemovalsAnotherContextStillUses(t *testing.T) {
	held := []HostReservation{
		{Context: "lab", Kind: "substrate-host", Service: "remote", Keys: []string{"bridge:virbr-lab"}},
		{Context: "lab", Kind: "substrate-host", Service: "other", Keys: []string{"bridge:virbr-two"}},
		{Context: "alpha", Kind: "substrate-machine-use", Service: "near", Keys: []string{"bridge-use:virbr-lab", "bridge-use:virbr-two"}, Shared: true},
	}
	if err := ReleaseFailure(held, "lab", "", ""); err == nil {
		t.Fatal("no failure for two guarded bridges")
	} else if failure, ok := err.(interface{ Error() string }); !ok || failure.Error() == "" {
		t.Errorf("failure = %#v", err)
	}
	if err := ReleaseFailure(held, "lab", string(api.InfraProvider), "remote"); err == nil || strings.Contains(err.Error(), "virbr-two") {
		t.Errorf("the named object's removal = %v", err)
	}
	if err := ReleaseFailure(held, "lab", string(api.InfraProvider), "absent"); err != nil {
		t.Errorf("an unrelated removal = %v", err)
	}
	if err := ReleaseFailure(held, "beta", "", ""); err != nil {
		t.Errorf("a context holding nothing = %v", err)
	}
}

func TestUnqualifiedSubjectAndHasClassReadOneClassPrefix(t *testing.T) {
	if subject, found := UnqualifiedSubject("unit:bootwright-dns", UnitClass); !found || subject != "bootwright-dns" {
		t.Errorf("UnqualifiedSubject = %q, %t", subject, found)
	}
	if subject, found := UnqualifiedSubject("path:/srv", UnitClass); found || subject != "path:/srv" {
		t.Errorf("another class = %q, %t", subject, found)
	}
	if !HasClass("bridge:virbr-lab", BridgeClass) || HasClass("bridge-use:virbr-lab", BridgeClass) || HasClass("", BridgeClass) {
		t.Error("HasClass reads more or less than the class and its colon")
	}
}

// Two contexts that each use a bridge the other holds refuse each other's
// destroy; the refusal names that cycle and the deletion that breaks it, never
// the other context's destroy, which refuses the same way. Purging one
// context releases its keys (TestADeletedContextsReservationsAreReleasedForAnotherContext),
// and the other's release is then admitted.
func TestReleaseFailureNamesTheDeletionThatBreaksAUseCycle(t *testing.T) {
	held := []HostReservation{
		{Context: "lab", Kind: "substrate-host", Service: "lab-libvirt", Keys: []string{"bridge:virbr-lab"}},
		{Context: "lab", Kind: "substrate-machine-use", Service: "lab-uses", Keys: []string{"bridge-use:virbr-alpha"}, Shared: true},
		{Context: "alpha", Kind: "substrate-host", Service: "alpha-libvirt", Keys: []string{"bridge:virbr-alpha"}},
		{Context: "alpha", Kind: "substrate-machine-use", Service: "alpha-uses", Keys: []string{"bridge-use:virbr-lab"}, Shared: true},
	}
	for name, other := range map[string]string{"lab": "alpha", "alpha": "lab"} {
		reported := diagnostics.Of(ReleaseFailure(held, name, "", ""))
		if len(reported) != 1 || !strings.Contains(reported[0].Remediation, "bootwright context delete --name "+other+" --purge --allow-orphans or bootwright context delete --name "+name+" --purge --allow-orphans,") ||
			strings.Contains(reported[0].Remediation, "<context>") || strings.Contains(reported[0].Remediation, "bootwright destroy") {
			t.Fatalf("%s: the release over a use cycle reported %+v", name, reported)
		}
		var survivors []HostReservation
		for _, reservation := range held {
			if reservation.Context != other {
				survivors = append(survivors, reservation)
			}
		}
		if err := ReleaseFailure(survivors, name, "", ""); err != nil {
			t.Fatalf("%s: once the purge of %s released its reservations, the release still refused: %v", name, other, err)
		}
	}
	acyclic := held[:3]
	if reported := diagnostics.Of(ReleaseFailure(acyclic, "lab", "", "")); len(reported) != 0 {
		t.Fatalf("lab's release with no use of its bridge reported %+v", reported)
	}
	if reported := diagnostics.Of(ReleaseFailure(acyclic, "alpha", "", "")); len(reported) != 1 || reported[0].Remediation != "run bootwright destroy --context lab --from-stage machines first, which takes back what holds that use, or bootwright destroy --context lab" {
		t.Fatalf("alpha's release under lab's one-way use reported %+v", reported)
	}
}

// A bridge's release refused by another context's use names the holder and the
// staged destroy that takes the holder back: a provider host's use is released
// only by the substrates floor, so that floor wins over a Machine's.
func TestABridgeUseRefusalNamesTheStagedDestroyThatReleasesIt(t *testing.T) {
	bridge := HostReservation{Context: "lab", Kind: "substrate-host", Service: "lab-libvirt", Keys: []string{"bridge:virbr-lab"}}
	provider := HostReservation{Context: "other", Kind: "substrate-host-use", Service: "edge-libvirt", Keys: []string{"bridge-use:virbr-lab"}, Shared: true}
	machine := HostReservation{Context: "other", Kind: "substrate-machine-use", Service: "edge", Keys: []string{"bridge-use:virbr-lab"}, Shared: true}
	for name, scenario := range map[string]struct {
		held   []HostReservation
		holder string
		floor  string
	}{
		"a provider with no attached Machine": {held: []HostReservation{bridge, provider}, holder: "InfraProvider/edge-libvirt", floor: "substrates"},
		"an attaching Machine alone":          {held: []HostReservation{bridge, machine}, holder: "Machine/edge", floor: "machines"},
		"a provider and its Machine":          {held: []HostReservation{bridge, provider, machine}, holder: "InfraProvider/edge-libvirt", floor: "substrates"},
	} {
		reported := diagnostics.Of(ReleaseFailure(scenario.held, "lab", "", ""))
		if len(reported) == 0 || !strings.Contains(reported[0].Message, "through "+scenario.holder) {
			t.Fatalf("%s: reported %+v, want the refusal naming %s", name, reported, scenario.holder)
		}
		for _, diagnostic := range reported {
			want := "run bootwright destroy --context other --from-stage " + scenario.floor + " first, which takes back what holds that use, or bootwright destroy --context other"
			if diagnostic.Remediation != want {
				t.Fatalf("%s: remediation = %q, want %q", name, diagnostic.Remediation, want)
			}
		}
	}
}
