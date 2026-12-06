package contexts_test

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func TestUpdateAndDeleteRefuseWithTheReasonTheRecordsGive(t *testing.T) {
	t.Parallel()
	const (
		running     = `{"version":1,"operation":"pending","ownership":"retained"}` + "\n"
		failed      = `{"version":1,"operation":"failed","ownership":"retained"}` + "\n"
		unknown     = `{"version":1,"operation":"unknown","ownership":"retained"}` + "\n"
		applied     = `{"version":1,"operation":"applied","ownership":"retained"}` + "\n"
		interrupted = "context example's apply op-1 is running, and a change would alter the input it continues from"
		continues   = "bootwright status --context example names the command that continues or resolves it, or bootwright destroy --context example takes back what it owns"
		orphans     = ", then repeat the deletion; where the records refuse, abandon what it owns with bootwright context delete --name example --purge --allow-orphans"
	)
	apply := func(state string) *contexts.CurrentOperation {
		return &contexts.CurrentOperation{Operation: "op-1", Verb: "apply", State: state}
	}
	orphan := diagnostics.Of(contexts.UnsafeDeleteWithRemediation("context example still owns realized objects; deleting it would orphan them", ""))[0].Message
	for name, row := range map[string]struct {
		evidence      string
		current       *contexts.CurrentOperation
		update        [2]string
		delete        [2]string
		deleteDefault bool
	}{
		"an interrupted apply": {running, apply("running"), [2]string{interrupted, continues + ", then repeat the update"},
			[2]string{interrupted + "; deleting it would orphan what it owns", continues + orphans}, false},
		"a failed apply": {failed, apply("failed"), [2]string{"context example's apply op-1 is failed, and a change would alter the input it continues from", continues + ", then repeat the update"},
			[2]string{"context example's apply op-1 is failed, and a change would alter the input it continues from; deleting it would orphan what it owns", continues + orphans}, false},
		"an unknown apply": {unknown, apply("unknown"), [2]string{"context example's apply op-1 is unknown, and a change would alter the input it continues from", continues + ", then repeat the update"},
			[2]string{"context example's apply op-1 is unknown, and a change would alter the input it continues from; deleting it would orphan what it owns", continues + orphans}, false},
		"a completed apply whose finalization is owed": {running, apply("done"),
			[2]string{"context example's apply op-1 completed and its bookkeeping did not finish", "bootwright apply --context example finishes it without effects, then repeat the update"},
			[2]string{"context example's apply op-1 completed and its bookkeeping did not finish; deleting it would orphan what it owns", "bootwright apply --context example finishes it without effects" + orphans}, false},
		"a completed destroy whose finalization is owed": {running, &contexts.CurrentOperation{Operation: "op-2", Verb: "destroy", State: "done"},
			[2]string{"context example's destroy op-2 completed and its bookkeeping did not finish", "bootwright destroy --context example finishes it without effects, then repeat the update"},
			[2]string{"context example's destroy op-2 completed and its bookkeeping did not finish; deleting it would orphan what it owns", "bootwright destroy --context example finishes it without effects" + orphans}, false},
		"an interrupted registration": {running, nil,
			[2]string{"an apply of context example stopped before it registered an operation and still holds the context", "bootwright destroy --context example releases what it reserved, then repeat the update"},
			[2]string{"an apply of context example stopped before it registered an operation and still holds the context; deleting it would orphan what it owns", "bootwright destroy --context example releases what it reserved" + orphans}, false},
		"a completed apply": {applied, apply("done"), [2]string{}, [2]string{orphan, ""}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := existingRepository(t)
			r.evidence["example"] = []byte(row.evidence)
			if row.current != nil {
				r.current = map[string]contexts.CurrentOperation{"example": *row.current}
			}
			_, err := service(t, r, sourceFixture("/synthetic/input")).Update(context.Background(), contexts.UpdateRequest{Name: "example", InputDirectory: "/synthetic/input", SkipConfirmation: true})
			if row.update != ([2]string{}) {
				requireRefusal(t, err, "context.state", row.update[0], row.update[1])
			}
			_, err = service(t, r, sourceFixture("/synthetic/input")).Delete(context.Background(), contexts.DeleteRequest{Name: "example", Purge: true, SkipConfirmation: true})
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "context.unsafe-delete" {
				t.Fatalf("deletion = %#v (%v)", reported, err)
			}
			if row.deleteDefault {
				if reported[0].Message != row.delete[0] {
					t.Fatalf("deletion message = %q", reported[0].Message)
				}
				return
			}
			requireRefusal(t, err, "context.unsafe-delete", row.delete[0], row.delete[1])
		})
	}
}
