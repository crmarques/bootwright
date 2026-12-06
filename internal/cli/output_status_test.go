package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Every cluster and shared service status reads with its own token, a failed
// one as a definite failure, and a value outside the vocabulary as an outcome
// that cannot be proved, never as a failure or a success. A setup check the
// first apply has yet to settle reads pending.
func TestStatusTokensCoverTheVocabulary(t *testing.T) {
	for status, want := range map[lifecycle.RealizationStatus]string{
		lifecycle.RealizationDone:        "[OK]",
		lifecycle.RealizationPending:     "[PENDING]",
		lifecycle.RealizationRetained:    "[RETAINED]",
		lifecycle.RealizationFailed:      "[FAIL]",
		lifecycle.RealizationUnknown:     "[UNKNOWN]",
		lifecycle.RealizationUnsupported: "[SKIPPED]",
		"realized":                       "[UNKNOWN]",
	} {
		if got := serviceStatusToken(status); got != want {
			t.Errorf("status %q reads %s, want %s", status, got, want)
		}
	}
	for status, want := range map[string]string{"ready": "[OK]", "not-ready": "[FAIL]", "pending": "[PENDING]", "unverified": "[UNKNOWN]"} {
		if got := checkToken(status); got != want {
			t.Errorf("check %q reads %s, want %s", status, got, want)
		}
	}
}

func TestPendingAndWarningsUseAmberDistinctFromErrors(t *testing.T) {
	options := PresentationOptions{Color: "always"}
	for _, token := range []string{"[PENDING]", "[WAITING]", "[WARN]", "[UNKNOWN]"} {
		if got := styleState(token, options); got != "\x1b[38;5;214m"+token+"\x1b[0m" {
			t.Errorf("%s uses %q, want amber", token, got)
		}
	}
	if got := styleState("[FAIL]", options); got != "\x1b[38;5;160m[FAIL]\x1b[0m" {
		t.Errorf("[FAIL] uses %q, want red", got)
	}
}

func TestStatusOmitsUnknownDeclarationMembership(t *testing.T) {
	status := &lifecycle.StatusResult{
		Context: lifecycle.ContextIdentity{Name: "synthetic"},
		Owned:   []lifecycle.OwnedObjectSummary{{Kind: "Machine", Name: "fixture-65", Life: "realized", DeclarationUnreadable: true}},
	}
	var out bytes.Buffer
	if err := writeLifecycleStatus(&out, status, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Machine/fixture-65") || strings.Contains(out.String(), "no longer declared") {
		t.Fatalf("status inferred declaration membership from unreadable input: %s", &out)
	}
	out.Reset()
	if err := writeLifecycleStatus(&out, status, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"owned":[{"kind":"Machine","name":"fixture-65","life":"realized"}]`) {
		t.Fatalf("status lost the owned object or added an unknown declaration value: %s", &out)
	}
}
