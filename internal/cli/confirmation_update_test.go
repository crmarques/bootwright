package cli

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/confirm"
)

// The question an apply asks before it registers an update names the held
// Secrets, the update plan's digest and its steps, not the apply's.
func TestTheUpdateQuestionNamesItsSecretsAndItsOwnPlan(t *testing.T) {
	t.Parallel()
	ask, err := questionOf(confirm.Question{Kind: confirm.UpdateSecrets, Context: "lab", Objects: []string{"bind", "tls"},
		Plan: &confirm.PlanBinding{Digest: "0123456789abcdef0123", Steps: 2}})
	if err != nil {
		t.Fatal(err)
	}
	want := "Confirm placing the current version of held secret bind, tls in context lab before the apply: plan 0123456789ab, 2 update steps? [y/N] "
	if ask.prompt != want || ask.stop.Code != commandUnconfirmed.Code || !strings.Contains(ask.review, "updates") {
		t.Fatalf("the update question = %+v, want prompt %q", ask, want)
	}
}
