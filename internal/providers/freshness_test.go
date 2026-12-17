package providers

import (
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

type freshnessSite struct {
	name   string
	window time.Duration
	check  func(checked, expires, now time.Time) bool
}

func freshnessSites() []freshnessSite {
	const quarter = 15 * time.Minute
	const half = 30 * time.Minute
	return []freshnessSite{
		{"worker join", quarter, func(c, e, now time.Time) bool {
			p := joinProof{Attempt: "attempt", MachineIdentity: "machine", Hostname: "worker.example.test", ClusterID: "cluster", ImageSHA256: "image", Role: "client", Name: "csr-1", UID: "one", Checked: c, Expires: e}
			return p.current(now, p)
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
		{"root inspection", half, func(c, e, now time.Time) bool {
			hw := &api.MachineHardware{RootDisk: &api.RootDisk{Discover: &api.DiskDiscovery{}}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: 512}}}
			p := rootInspection{Claim: "owner", Checked: c, Expires: e, Disks: []inspectedDisk{{Serial: "root", Size: 1024, Blank: true}, {Serial: "data", Size: 512}}}
			_, err := p.selectRoot(now, "owner", hw)
			return err == nil
		}},
	}
}

// The kinds that keep their own window besides admission (protected.Kind
// holds the others, see TestEveryEvidenceKindLoads). Every evidence window accepts from `checked` inclusive to `expires`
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
