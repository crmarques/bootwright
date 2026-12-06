package lifecycle

import (
	"reflect"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// WP7.4: an edit over a completed apply that holds a claimed addition names
// first the edit that narrows it to its claimed additions, then the destroy.
func TestAChangedInputRemedyNamesTheEditBeforeADestroy(t *testing.T) {
	t.Parallel()
	f := newAdditiveFixture(t, serverObject("s", "v1"))
	f.root(t)
	f.publish("rev-2", serverObject("s", "v2"), addonBinding("cluster", "nmstate"))
	_, err := apply(f.harness)
	reported := refusedAs(t, err, applyInputChanged, "adds ClusterAddonBinding/binding", "changes ArtifactServer/s")
	edit := diagnostics.Exit{Kind: diagnostics.ExitChangeInput, Args: []string{inputEdit(inputRevert, "ArtifactServer/s spec.image")}}
	if want := []diagnostics.Exit{edit, {Kind: diagnostics.ExitDestroy}}; !reflect.DeepEqual(reported.Exits, want) {
		t.Fatalf("the refusal carries the exits %+v, want %+v", reported.Exits, want)
	}
	want := "narrow the edit to its claimed additions: revert ArtifactServer/s spec.image, keeping ClusterAddonBinding/binding added, then run bootwright apply --context lab; or " + changedRemedy
	if !strings.HasPrefix(reported.Remediation, want) {
		t.Fatalf("the remedy reads %q, want it to start with %q", reported.Remediation, want)
	}
}

// WP7.4 (D-A4-S2): an edit with no claimed addition offers no change-input
// exit, since reverting it leaves a new revision refused the same way.
func TestAChangedInputWithNoClaimedAdditionOffersOnlyTheDestroy(t *testing.T) {
	t.Parallel()
	for name, next := range map[string][]api.Object{
		"a changed object":          {serverObject("s", "v2")},
		"an unclaimed added object": {serverObject("s", "v1"), serverObject("t", "v1")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdditiveFixture(t, serverObject("s", "v1"))
			f.root(t)
			f.publish("rev-2", next...)
			_, err := apply(f.harness)
			reported := refusedAs(t, err, applyInputChanged)
			if want := []diagnostics.Exit{{Kind: diagnostics.ExitDestroy}}; !reflect.DeepEqual(reported.Exits, want) {
				t.Fatalf("the refusal carries the exits %+v, want only the destroy", reported.Exits)
			}
			if !strings.HasPrefix(reported.Remediation, changedRemedy) {
				t.Fatalf("the remedy reads %q", reported.Remediation)
			}
		})
	}
}
