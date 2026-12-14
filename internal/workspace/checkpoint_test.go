package workspace

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

func TestScopedRecoverySelection(t *testing.T) {
	objects := []api.Object{{Kind: api.GitRepository, Spec: &api.GitRepositorySpec{}}}
	objects[0].Metadata.Name = "apps"
	state := &engine.State{Records: map[string]engine.Record{"GitRepository/apps": {Outcome: "done", Receipts: []engine.Receipt{{Kind: "GitBranch", UID: "id", Basis: "released"}}}}, Last: &engine.Operation{Command: "apply", Complete: true, Commit: "full", Commits: map[string]string{api.Blueprint: "full", "apps": "released"}}}
	CaptureCheckpoint(state)
	state.Last = &engine.Operation{Command: "apply", Scope: "one", Complete: true, Commit: "full", Commits: map[string]string{api.Blueprint: "full"}}
	p := Point{Selected: selection(state).Commits}
	p.coverage(objects, state)
	if len(p.Gaps) != 0 {
		t.Fatal(p.Gaps)
	}
	state.Records["GitRepository/apps"].Receipts[0].UID = "substitution"
	p.coverage(objects, state)
	if len(p.Gaps) == 0 {
		t.Fatal("changed generation accepted")
	}
}
