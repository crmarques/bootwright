package providers

import (
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
)

// Proves: SAFETY-62, SAFETY-39
func TestUnfinishedInstallSaysWhyItStaysBlocked(t *testing.T) {
	r := engine.Record{Outcome: "unknown", Attempt: 1, Operation: "op-1"}
	o, err := unfinishedInstall("srv-01", r, installUnverified)
	var remedy engine.Remedy
	if !errors.Is(err, installUnverified) || !errors.As(err, &remedy) || remedy.Next != "bootwright destroy --context <context> --kind Machine --name srv-01 --dry-run" || !strings.Contains(o.Note, "attempt 1 by operation op-1") || o.State != "" {
		t.Fatal(o, err)
	}
	other := errors.New("the BMC did not answer")
	if o, err = unfinishedInstall("srv-01", r, other); err != other || o.Note != "" {
		t.Fatal("an unanswered observation keeps its own cause", o, err)
	}
	r.Outcome = "done"
	if o, err = unfinishedInstall("srv-01", r, installUnverified); err != installUnverified || o.Note != "" {
		t.Fatal("a done installation is not unfinished", o, err)
	}
}
