package providers

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/protected"
)

func writeEvidence(t *testing.T, file string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Proves: SAFETY-49, SAFETY-50, SAFETY-51.
func TestEveryEvidenceKindLoads(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	kinds := []struct {
		name string
		kind protected.Kind
		file string
		out  func() any
	}{
		{"inventory", protected.Inventory, "node", func() any { return new(rootInspection) }},
		{"joins", protected.Joins, "attempt-client", func() any { return new(joinProof) }},
		{"reviews", protected.Reviews, "blueprint", func() any { return new(publicationReview) }},
		{"closures", protected.Closures, "blueprint", func() any { return new(closure) }},
		{"engine-upgrades", protected.EngineUpgrades, "east", func() any { return new(engineUpgrade) }},
		{"fleets", protected.Fleets, "fleet", func() any { return new(fleetProof) }},
		{"releases", protected.Releases, "east.replay", func() any { return new(releaseReview) }},
		{"cluster retirements", protected.ClusterRetirements, "step", func() any { return new(clusterClearance) }},
		{"add-on run retirements", protected.AddonRetirements, "step", func() any { return new(retirementReview) }},
		{"replacements", protected.Replacements, "intent.verify", func() any { return new(replacementEvidence) }},
		{"stopped", protected.Stopped, "step", func() any { return new(workerStop) }},
		{"controller reviews", protected.Recoveries, "point.controller", func() any { return new(ControllerReview) }},
		{"recovery passes", protected.Recoveries, "point", func() any { return new(historyReview) }},
		{"services", protected.Services, "key", func() any { return new(serviceReview) }},
		{"authorities", protected.Authorities, "trust", func() any { return new(authorityReview) }},
		{"rotations", protected.Rotations, "server", func() any { return new(rotationReview) }},
		{"repairs", protected.Repairs, "server", func() any { return new(repairProof) }},
	}
	covered := map[protected.Kind]bool{protected.Reconstruction: true}
	for _, k := range kinds {
		covered[k.kind] = true
	}
	for _, k := range protected.Kinds {
		if !covered[k] {
			t.Errorf("kind %s/%s has no loader row", k.Dir, k.Sub)
		}
	}
	lifetime := func(k protected.Kind) time.Duration {
		if k.Lifetime > 0 {
			return k.Lifetime
		}
		return protected.DefaultLifetime
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			protected.Sandbox(t)
			file := k.kind.Path("ctx-a", k.file)
			doc := func(drop string) []byte {
				d := map[string]any{"context": "ctx-a", "checked": now.Add(-time.Minute)}
				if !k.kind.Lasting {
					d["expires"] = now.Add(lifetime(k.kind) - time.Minute)
				}
				delete(d, drop)
				data, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			admit := func(at time.Time) (protected.Admission, error) {
				return k.kind.Admit(file, "ctx-a", at, k.out(), nil)
			}
			for _, tc := range []struct {
				name, drop string
				want       error
			}{{"missing context", "context", protected.ErrContext}, {"missing checked", "checked", protected.ErrTime}} {
				writeEvidence(t, file, doc(tc.drop))
				if _, err := admit(now); !errors.Is(err, tc.want) {
					t.Fatal(tc.name, err)
				}
			}
			writeEvidence(t, file, doc(""))
			a, err := admit(now)
			if err != nil {
				t.Fatal("valid file refused", err)
			}
			if !k.kind.Lasting {
				if _, err = admit(now.Add(lifetime(k.kind))); !errors.Is(err, protected.ErrExpired) {
					t.Fatal("expired", err)
				}
			}
			if err = a.Recheck(); err != nil {
				t.Fatal("unchanged recheck after expiry", err)
			}
			writeEvidence(t, file, append(doc(""), '\n'))
			if err = a.Recheck(); !errors.Is(err, protected.ErrChanged) {
				t.Fatal("changed after admission", err)
			}
		})
	}
}
