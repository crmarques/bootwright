package diagnostics

import (
	"errors"
	"fmt"
	"testing"
)

// Proves: OUTPUT-22
// A twin keeps its text and carries its code to the report only. An
// observation still needs the bare refusal to name its reason.
func TestTwinKeepsTextAndHidesFromObservation(t *testing.T) {
	cause := errors.New("read failed")
	for _, test := range []struct {
		err  error
		text string
	}{
		{ErrIdentityMismatch.Twin(), "safety.identity-mismatch"},
		{ErrRecoveryIncomplete.Detail("snapshot changed"), "state.recovery-incomplete: snapshot changed"},
		{ErrReleaseNotAccepted.Detailf("%s: %w", "file", cause), "versions.release-not-accepted: file: read failed"},
	} {
		if test.err.Error() != test.text {
			t.Errorf("%q, want %q", test.err, test.text)
		}
		code, ok := Carried(test.err)
		if !ok || test.text[:len(code)] != code {
			t.Errorf("%q carries %q", test.err, code)
		}
		if !errors.Is(test.err, refusal(code)) {
			t.Errorf("%q is not %s", test.err, code)
		}
		if _, known := RefusalCode(fmt.Errorf("provider: %w", test.err)); known {
			t.Errorf("%q reached an observation as a refusal", test.err)
		}
	}
	if !errors.Is(ErrReleaseNotAccepted.Detailf("%s: %w", "file", cause), cause) {
		t.Error("lost the wrapped cause")
	}
	if code, _ := Carried(ErrAbsenceNotProved); code != "destroy.absence-not-proved" || ErrAbsenceNotProved.Error() != "destroy: absence not proved" {
		t.Error(code, ErrAbsenceNotProved)
	}
}
