package providers

import (
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type freshnessSite struct {
	name   string
	window time.Duration
	check  func(checked, expires, now time.Time) bool
}

func freshnessSites() []freshnessSite {
	const quarter = 15 * time.Minute
	const half = 30 * time.Minute
	members := map[string]string{"member": "generation"}
	consumers := map[string]string{"consumer": "identity"}
	return []freshnessSite{
		{"fleet", quarter, func(c, e, now time.Time) bool {
			p := fleetProof{Context: "context", Fleet: "fleet", Active: "hub", Members: members, ImportOwner: "operator", Fencing: "confirmed", Recovery: "verified", Checked: c, Expires: e}
			return p.valid("context", "fleet", "hub", members, now)
		}},
		{"history", quarter, func(c, e, now time.Time) bool {
			p := &workspace.Point{ID: "point", Owner: "owner", Selected: map[string]string{"layer": "commit"}}
			h := historyReview{Point: p.ID, Owner: p.Owner, Checked: c, Expires: e, Selected: p.Selected, Lost: true, Fenced: true, Held: true, Independent: true, Restored: true}
			return h.valid(p, now)
		}},
		{"export retirement", quarter, func(c, e, now time.Time) bool {
			s := plan.Step{ID: "step", Action: "detach", Request: "original"}
			r := engine.Record{Outcome: "done", Creator: "apply", Request: s.Request}
			p := retirementReview{Context: "owner", ClusterID: "cluster", Step: s.ID, Request: s.Request, Disposition: s.Action, Checked: c, Expires: e, Receiver: "new", AccessVerified: true}
			return p.validFor(now, "owner", "cluster", s, r)
		}},
		{"trust authority", quarter, func(c, e, now time.Time) bool {
			change := engine.TrustTransition{Phase: "switch", Previous: "a", Next: "b", Consumers: consumers}
			p := authorityReview{Context: "owner", Bundle: "trust", Phase: "switch", Previous: "a", Next: "b", Consumers: consumers, Checked: c, Expires: e}
			return p.matches(now, "owner", "trust", change)
		}},
		{"managed repair", quarter, func(c, e, now time.Time) bool {
			p := repairProof{Managed: true, Context: "context", Server: "server", Checked: c, Expires: e, ReadOnly: true, Version: "operation", Projects: map[string]repairProject{"layer": {}}}
			return p.valid(now, "context", "server")
		}},
		{"rotation", quarter, func(c, e, now time.Time) bool {
			p := rotationReview{Context: "owner", Server: "server", Previous: "old", Next: "new", ExternalHoldersCleared: true, Checked: c, Expires: e}
			return p.matches("owner", engine.GrantRotation{Server: "server", Previous: "old", Next: "new"}, now)
		}},
		{"controller review", quarter, func(c, e, now time.Time) bool {
			p := &workspace.Point{ID: "point", Owner: "owner", Activation: "activation", Created: c.Add(-time.Hour)}
			r := ControllerReview{Owner: p.Owner, Point: p.ID, Activation: p.Activation, Controller: "host", Mode: "fenced", Evidence: strings.Repeat("a", 64), Checked: c, Expires: e}
			return r.valid(p, "host", now)
		}},
		{"worker join", quarter, func(c, e, now time.Time) bool {
			p := joinProof{Attempt: "attempt", MachineIdentity: "machine", Hostname: "worker.example.test", ClusterID: "cluster", ImageSHA256: "image", Role: "client", Name: "csr-1", UID: "one", Checked: c, Expires: e}
			return p.current(now, p)
		}},
		{"service credential", quarter, func(c, e, now time.Time) bool {
			p := serviceReview{Context: "owner", Secret: "key", Previous: "v1", Next: "v2", OldGrant: "a", NewGrant: "b", Overlap: true, Copy: "offline", Checked: c, Expires: e, Consumers: consumers}
			return p.matches(now, "owner", "key", engine.TrustTransition{Previous: "v1", Next: "v2", Consumers: consumers})
		}},
		{"replacement", quarter, func(c, e, now time.Time) bool {
			x := engine.Replacement{ID: "review", Generation: "fsid", Version: "Y", Image: "image", Prepared: c.Add(-time.Hour)}
			v := ReplacementReview{Intent: x, Phase: "verify"}
			p := replacementEvidence{Intent: x.ID, Phase: v.Phase, Generation: x.Generation, Version: x.Version, Image: x.Image, Checked: c, Expires: e, Checks: map[string]string{}}
			for _, k := range v.checks() {
				p.Checks[k] = digest(k)
			}
			return v.accepts(p, now)
		}},
		{"worker stop", quarter, func(c, e, now time.Time) bool {
			s := plan.Step{ID: "Machine/test", Action: "allocate", Request: "req"}
			r := engine.Record{Outcome: "unknown", Attempt: 1, Request: "req", Creator: "creator", Operation: "op", ApprovedPin: "pin", StopRequired: true, ObservedAt: c.Add(-time.Hour)}
			p := workerStop{Context: "owner", Step: s.ID, Operation: "op", Attempt: 1, Request: "req", Pin: "pin", Stopped: true, Checked: c, Expires: e}
			return p.valid(now, "owner", s, r)
		}},
		{"cluster clearance", half, func(c, e, now time.Time) bool {
			s := plan.Step{ID: "CephCluster/test", Request: "req"}
			r := engine.Record{Identity: "fs", Creator: "op", Request: "req", Outcome: "done", Receipts: []engine.Receipt{{Kind: "CephDaemon", Name: "osd.0", UID: "node", Basis: "fs"}}}
			p := clusterClearance{Step: s.ID, Request: s.Request, Identity: "fs", Inventory: digest(r.Receipts), Context: "owner", Checked: c, Expires: e, WritersHeld: true, ConsumersStopped: true, RecoveryVerified: true, Exclusive: true}
			return p.valid(now, "owner", s, r)
		}},
		{"root inspection", half, func(c, e, now time.Time) bool {
			hw := &api.MachineHardware{RootDisk: &api.RootDisk{Discover: &api.DiskDiscovery{}}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: 512}}}
			p := rootInspection{Claim: "owner", Checked: c, Expires: e, Disks: []inspectedDisk{{Serial: "root", Size: 1024, Blank: true}, {Serial: "data", Size: 512}}}
			_, err := p.selectRoot(now, "owner", hw)
			return err == nil
		}},
	}
}

// Every evidence window accepts from `checked` inclusive to `expires`
// exclusive and a span up to the window inclusive. The 15-minute and
// 30-minute windows share one interval rule.
func TestEvidenceWindowEdges(t *testing.T) {
	base := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, site := range freshnessSites() {
		t.Run(site.name, func(t *testing.T) {
			w := site.window
			for _, tc := range []struct {
				name                string
				checked, expires, n time.Time
				want                bool
			}{
				{"just before checked", base, base.Add(w), base.Add(-time.Nanosecond), false},
				{"at checked", base, base.Add(w), base, true},
				{"just after checked", base, base.Add(w), base.Add(time.Nanosecond), true},
				{"just before expires", base, base.Add(w), base.Add(w - time.Nanosecond), true},
				{"at expires", base, base.Add(w), base.Add(w), false},
				{"just after expires", base, base.Add(w), base.Add(w + time.Nanosecond), false},
				{"span just under the window", base, base.Add(w - time.Nanosecond), base, true},
				{"span at the window", base, base.Add(w), base, true},
				{"span just over the window", base, base.Add(w + time.Nanosecond), base, false},
			} {
				if got := site.check(tc.checked, tc.expires, tc.n); got != tc.want {
					t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
				}
			}
		})
	}
}

func TestGrantOutlivesEdge(t *testing.T) {
	base := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	const w = 15 * time.Minute
	for _, tc := range []struct {
		expires time.Time
		want    bool
	}{{base.Add(w - time.Nanosecond), false}, {base.Add(w), false}, {base.Add(w + time.Nanosecond), true}} {
		if got := grantOutlives(tc.expires, base); got != tc.want {
			t.Errorf("%v: got %v, want %v", tc.expires.Sub(base), got, tc.want)
		}
	}
}
