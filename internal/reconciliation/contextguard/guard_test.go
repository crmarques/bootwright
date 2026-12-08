package contextguard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// The guard grants each recognized state its disposition from the canonical
// record Bytes publishes, and reads no other spelling of the same members.
func TestMutationEvidence(t *testing.T) {
	for _, operation := range []string{"none", "pending", "failed", "unknown", "applied"} {
		for _, ownership := range []string{"none", "retained"} {
			t.Run(operation+"/"+ownership, func(t *testing.T) {
				canonical := recordBytes(t, reconciliation.Evidence{Operation: reconciliation.MutationOperation(operation), Ownership: reconciliation.MutationOwnership(ownership)})
				got, err := (Guard{}).Check(context.Background(), canonical, nil)
				if err != nil {
					t.Fatalf("%q: %v", canonical, err)
				}
				dispose := operation == "none" && ownership == "none"
				if got.Dispose != dispose || got.Update != (operation == "none" || operation == "applied") {
					t.Fatalf("incorrect disposition of %q: %+v", canonical, got)
				}
				for _, respelled := range [][]byte{
					[]byte(`{"version":1,"operation":"` + operation + `","ownership":"` + ownership + `"}` + "\n"),
					[]byte(strings.TrimSuffix(string(canonical), "\n")),
					[]byte(" {\"ownership\" : \"" + ownership + "\",\n\t\"operation\":\"" + operation + "\", \"generation\":1, \"version\":1}\r\n"),
					[]byte(strings.Replace(string(canonical), `"version":1`, `"version" :1`, 1)),
				} {
					if _, err := (Guard{}).Check(context.Background(), respelled, nil); !errors.Is(err, contexts.ErrUnreadableEvidence) {
						t.Fatalf("a respelling %q was read: %v", respelled, err)
					}
				}
			})
		}
	}
}

func TestEvidenceRefusesUnknownAndAmbiguousRecords(t *testing.T) {
	for _, data := range []string{"", `null`, `{}`, `{"version":1,"generation":0,"operation":"none","ownership":"none"}` + "\n", `{"version":1,"generation":1,"operationId":"op-1","operation":"pending","ownership":"retained"}` + "\n", `{"version":1,"generation":1,"operation":"pending","ownership":"retained"}` + "\n", `{"version":1,"generation":1,"operation":"none","ownership":"none","operationId":"op-00112233445566778899aabbccddeeff"}` + "\n", `{"version":1,"operation":"none"}`, `{"version":1,"operation":"none","ownership":"none","extra":0}`, `{"version":1,"operation":"none","ownership":"none","operation":"failed"}`, `{"version":1.0,"operation":"none","ownership":"none"}`, `{"version":2,"operation":"none","ownership":"none"}`, `{"version":1,"operation":"future","ownership":"none"}`, `{"version":1,"operation":"none","ownership":null}`, `{"version":1,"operation":"none","ownership":"none"}{}`, `{"version":1,"operation":"none","ownership":"none"}}`, `{"version":1,"operation":"none","ownership":"none"} x`, `{"version":1,"operation":"none","ownership":"none"}` + strings.Repeat(" ", 65536)} {
		if _, err := (Guard{}).Check(context.Background(), []byte(data), nil); err == nil {
			t.Fatalf("admitted ambiguous evidence of %d bytes: %.120q", len(data), data)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Guard{}).Check(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}
