package libvirt

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func legIndex(t *testing.T, e *HostEvidence, device string) int {
	t.Helper()
	index := slices.IndexFunc(e.Connections, func(entry ConnectionEvidence) bool { return entry.Device == device })
	if index < 0 {
		t.Fatalf("no connection on %s in %+v", device, e.Connections)
	}
	return index
}

func movedLeg(t *testing.T, vlan int, parent string) func(*HostEvidence) {
	return func(e *HostEvidence) {
		leg := &e.Connections[legIndex(t, e, "br-trunk.140")]
		leg.Active, leg.Definition, leg.ObservedVLAN, leg.ObservedParent = false, false, vlan, parent
		leg.ObservedDevice = parent + "." + strconv.Itoa(vlan)
		leg.Drift = []string{driftDevice}
		if parent != "br-trunk" {
			leg.Drift = append(leg.Drift, driftParent)
		}
		if vlan != 140 {
			leg.Drift = append(leg.Drift, driftVLAN)
		}
		e.Postcondition = false
	}
}

func TestHostEvidenceDecodesDriftStrictly(t *testing.T) {
	request := taggedHostRequest(t, taggedObjects()...)
	if _, err := decodeHostEvidence(evidenceOf(t, request, movedLeg(t, 141, "br-trunk")), evidenceDigest); err != nil {
		t.Fatalf("a drifted owned leg was refused: %v", diagnostics.Of(err))
	}
	for name, change := range map[string]func(*ConnectionEvidence){
		"an unknown drift":            func(c *ConnectionEvidence) { c.Drift = []string{"mtu"} },
		"an unsorted drift":           func(c *ConnectionEvidence) { c.Drift = []string{driftVLAN, driftDevice} },
		"a repeated drift":            func(c *ConnectionEvidence) { c.Drift = []string{driftDevice, driftDevice} },
		"no drift field":              func(c *ConnectionEvidence) { c.Drift = nil },
		"drift on a foreign profile":  func(c *ConnectionEvidence) { c.Drift, c.Owned = []string{driftDevice}, false },
		"drift on an absent profile":  func(c *ConnectionEvidence) { c.Drift, c.Present = []string{driftDevice}, false },
		"a device outside grammar":    func(c *ConnectionEvidence) { c.ObservedDevice = "../br-trunk.140" },
		"an empty answered device":    func(c *ConnectionEvidence) { c.ObservedDevice = "" },
		"a VLAN out of range":         func(c *ConnectionEvidence) { c.ObservedVLAN = 4095 },
		"a parent outside grammar":    func(c *ConnectionEvidence) { c.ObservedParent = "br.trunk" },
		"a trunk observed with VLAN":  func(c *ConnectionEvidence) { c.Role, c.Device, c.ObservedDevice = roleTrunk, "br-trunk", "br-trunk" },
		"a trunk device as a dot one": func(c *ConnectionEvidence) { c.Role, c.ObservedParent, c.ObservedVLAN = roleTrunk, "", 0 },
	} {
		data := evidenceOf(t, request, func(e *HostEvidence) { change(&e.Connections[legIndex(t, e, "br-trunk.140")]) })
		if _, err := decodeHostEvidence(data, evidenceDigest); err == nil {
			t.Errorf("decoding accepted %s", name)
		}
	}
}

func TestHostPartialAcceptsAnOwnedDriftedLegAndPresenceRefusesIt(t *testing.T) {
	request := taggedHostRequest(t, taggedObjects()...)
	drifted := evidenceOf(t, request, movedLeg(t, 141, "br-trunk"))
	if err := ValidateHostPartial(drifted, evidenceDigest); err != nil {
		t.Fatalf("an owned drifted leg was not a partial realization: %v", diagnostics.Of(err))
	}
	if err := ValidateHostPresence(drifted, request, evidenceDigest); err == nil {
		t.Fatal("presence accepted an owned leg held on another VLAN")
	}
	held := evidenceOf(t, request, func(e *HostEvidence) {
		movedLeg(t, 141, "br-trunk")(e)
		leg := &e.Connections[legIndex(t, e, "br-trunk.140")]
		leg.Active, leg.Definition, e.Postcondition = true, true, true
	})
	if err := ValidateHostPresence(held, request, evidenceDigest); err == nil {
		t.Fatal("presence accepted an active leg whose evidence names a drift")
	}
	understated := evidenceOf(t, request, func(e *HostEvidence) {
		movedLeg(t, 141, "br-trunk")(e)
		e.Connections[legIndex(t, e, "br-trunk.140")].Drift = []string{driftDevice}
	})
	if err := ValidateHostPresence(understated, request, evidenceDigest); err == nil {
		t.Fatal("presence accepted a drift that does not name the VLAN its leg holds")
	}
}

func hostBlock(t *testing.T, request HostRequest) reconciliation.Block {
	t.Helper()
	canonical, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "infraprovider-" + request.Identity.Object, Request: canonical}, RequestDigest: evidenceDigest}
}

func TestHostProjectionShowsALegsObservedVLANAndTrunk(t *testing.T) {
	request := taggedHostRequest(t, taggedObjects()...)
	block := hostBlock(t, request)
	applied := catalogOf(taggedObjects()...)
	projections, err := NewHost(nil).Project(applied, block, evidenceOf(t, request, movedLeg(t, 141, "br-other")), nil)
	if err != nil {
		t.Fatalf("project = %v", diagnostics.Of(err))
	}
	if len(projections) != 1 || projections[0].Kind != api.Network || projections[0].Name != "ceph-public" {
		t.Fatalf("project = %+v, want Network/ceph-public alone", projections)
	}
	observed := projections[0].Observed
	if got := observed.Get("vlan").Text(); got != "141" {
		t.Errorf("spec.vlan = %q, want 141", got)
	}
	if got := observed.Get("libvirt", "bridge").Text(); got != "br-other" {
		t.Errorf("spec.libvirt.bridge = %q, want br-other", got)
	}
	if len(projections[0].Notes) != 1 {
		t.Errorf("notes = %q, want the device the leg holds", projections[0].Notes)
	}
	unread := evidenceOf(t, request, func(e *HostEvidence) {
		movedLeg(t, 141, "br-other")(e)
		leg := &e.Connections[legIndex(t, e, "br-trunk.140")]
		leg.Answered, leg.ObservedDevice = false, ""
	})
	if unknown, err := NewHost(nil).Project(applied, block, unread, nil); err != nil || len(unknown) != 1 || len(unknown[0].Notes) != 1 ||
		!strings.Contains(unknown[0].Notes[0], "is held on a device the host did not report, not br-trunk.140") {
		t.Fatalf("an unread device projected %+v (%v)", unknown, diagnostics.Of(err))
	}
	held, err := NewHost(nil).Project(applied, block, hostEvidence(request, evidenceDigest), nil)
	if err != nil || len(held) != 0 {
		t.Fatalf("an undrifted host projected %+v (%v)", held, diagnostics.Of(err))
	}
	lying := evidenceOf(t, request, func(e *HostEvidence) {
		movedLeg(t, 141, "br-trunk")(e)
		e.Connections[legIndex(t, e, "br-trunk.140")].Drift = []string{driftDevice}
	})
	if _, err := NewHost(nil).Project(applied, block, lying, nil); err == nil {
		t.Fatal("a drift that does not name the VLAN its leg holds was projected")
	}
}

func TestHostObservableFieldTableMatchesProjector(t *testing.T) {
	var declared []string
	for _, path := range NewHost(nil).FieldCoverage() {
		if path.Class == lifecycle.CoverageObserved {
			declared = append(declared, string(path.Kind)+" "+path.Path)
		}
	}
	var documented []string
	for kind, paths := range tableRows(t, HostImplementation) {
		for _, path := range paths {
			documented = append(documented, string(kind)+" "+path)
		}
	}
	slices.Sort(declared)
	slices.Sort(documented)
	if !slices.Equal(declared, documented) {
		t.Errorf("the table lists %q, FieldCoverage returns %q", documented, declared)
	}
}

// The apply plan of a provider with a VLAN leg names that redefining a
// drifted leg drops any address on its old device; one without legs and the
// removal plan say nothing of it.
func TestTheApplyPlanNamesTheAddressARedefinedLegDrops(t *testing.T) {
	t.Parallel()
	request := HostRequest{Identity: Identity{Object: "lab-libvirt"}, Legs: []Leg{{Name: "leg-160", Device: "br-leg"}}}
	request.Placement.Machine = "hypervisor"
	const drops = "drops any address held on its old device"
	if description := hostDescription(reconciliation.Apply, request); !strings.Contains(description, drops) {
		t.Fatalf("the apply plan reads %q", description)
	}
	for name, description := range map[string]string{"no leg": hostDescription(reconciliation.Apply, HostRequest{}), "removal": hostDescription(reconciliation.Destroy, request)} {
		if strings.Contains(description, drops) {
			t.Fatalf("%s: the plan reads %q", name, description)
		}
	}
}
