package lifecycle

import (
	"strings"
	"testing"
)

// Every closed cause of unknown renders its own reason and a remedy, never
// the generic one, and names what it read and where.
func TestEveryUnknownCauseRendersItsOwnReasonAndRemedy(t *testing.T) {
	t.Parallel()
	seen := map[string]UnknownKind{}
	for _, kind := range UnknownKinds() {
		explained := UnknownCause{Kind: kind, Subject: "the pool", Host: "node-1", Detail: "it said so"}.Unresolved()
		if explained == unexplained || explained.Remedy == "" || explained.Reason == "" {
			t.Fatalf("%s renders %+v", kind, explained)
		}
		if other, ok := seen[explained.Reason]; ok {
			t.Fatalf("%s and %s render one reason %q", kind, other, explained.Reason)
		}
		seen[explained.Reason] = kind
		for _, part := range []string{"the pool on node-1", ": it said so"} {
			if !strings.Contains(explained.Reason, part) {
				t.Fatalf("%s renders %q without %q", kind, explained.Reason, part)
			}
		}
	}
	if (UnknownCause{Kind: "invented"}).Unresolved() != unexplained {
		t.Fatal("a kind outside the closed set renders a reason of its own")
	}
	if len(unknownReasons) != len(UnknownKinds()) {
		t.Fatal("the closed kinds and their reasons disagree")
	}
}
