package installation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos"
)

func TestInstallationHasOneReleaseExpectationForEveryUpdatePolicy(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		policy, declaration, accepted, refused string
	}{
		{managedos.UpdateNone, "9.8", "9.8", "9.9"},
		{managedos.UpdateWithinRelease, "9.8", "9.8", "9.9"},
		{managedos.UpdateToRelease, "9.8", "9.8", "9.7"},
		{managedos.UpdateToLatest, "9", "9.12", "90.1"},
	} {
		t.Run(test.policy, func(t *testing.T) {
			expected, ok := expectedRelease(test.policy, test.declaration)
			if !ok || expected != test.declaration || !installedReleaseMatches(expected, test.accepted) || installedReleaseMatches(expected, test.refused) {
				t.Fatalf("expectation %q (%t) did not accept %q and refuse %q", expected, ok, test.accepted, test.refused)
			}
			for _, malformed := range []string{"", "9", "9.08", "9.8 ", "9.8\n", "rhel-9.8"} {
				if installedReleaseMatches(expected, malformed) {
					t.Errorf("accepted an incomplete or malformed installed release %q", malformed)
				}
			}
		})
	}
	if _, ok := expectedRelease(managedos.UpdateNone, "9"); ok {
		t.Error("a non-updating installation admitted a major-only declaration")
	}
	if _, ok := expectedRelease(managedos.UpdateToLatest, "9.8"); ok {
		t.Error("toLatest admitted a pinned minor")
	}
	if _, ok := expectedRelease("unknown", "9.8"); ok {
		t.Error("an unknown policy admitted a release")
	}
}

func TestInstallWithoutUpdateCannotCompleteOnAnotherMinor(t *testing.T) {
	t.Parallel()
	request := pinnedRequest(t, labCatalog(withPolicy(installProfile(), managedos.UpdateNone)))
	marker, err := MarkerFor(request, fixtureDigest)
	if err != nil {
		t.Fatal(err)
	}
	var evidence Evidence
	if err := json.Unmarshal(completeEvidence(request, fixtureDigest, string(marker)), &evidence); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePresence(encode(t, evidence), request, fixtureDigest, string(marker)); err != nil {
		t.Fatalf("matching release was refused: %+v", diagnostics.Of(err))
	}
	evidence.OS.VersionID = "9.9"
	reported := diagnostics.Of(ValidatePresence(encode(t, evidence), request, fixtureDigest, string(marker)))
	if len(reported) != 1 || reported[0].Code != "install.update-refused" || !strings.Contains(reported[0].Message, "reports VERSION_ID 9.9") {
		t.Fatalf("an update-none release mismatch was not identified: %+v", reported)
	}
}
