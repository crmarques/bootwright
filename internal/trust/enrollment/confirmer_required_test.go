package enrollment

import (
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// A service built with no confirmer refuses every question as a composition
// defect, so no caller can skip the confirmation it owes.
func TestTheServiceRefusesAMissingConfirmer(t *testing.T) {
	err := New(nil, nil, nil, Options{}).options.Confirmer.Confirm(t.Context(), confirm.Question{Kind: confirm.Trust})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "runtime.internal" {
		t.Fatalf("a missing confirmer answered %+v (%v)", reported, err)
	}
}
