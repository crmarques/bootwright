package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Native ownership must be reverified at recovery, even when published
// revisions were current at capture.
func Survivors(objects []api.Object) []string {
	var names []string
	for _, o := range objects {
		if recoveryEvidence(o) != plan.RecoveryNone {
			names = append(names, o.Identity())
		}
	}
	slices.Sort(names)
	return names
}

// The kind's Contract row names the evidence; the spec only narrows it.
func recoveryEvidence(o api.Object) plan.RecoveryEvidence {
	contract, ok := plan.Contract(o.Kind)
	if !ok {
		return plan.RecoveryNone
	}
	switch spec := o.Spec.(type) {
	case *api.GitServerSpec:
		if spec.Managed == nil {
			return plan.RecoveryNone
		}
	case *api.MachineSpec:
		if spec.OS.Provided != nil {
			return plan.RecoveryNone
		}
	}
	return contract.Recovery
}

// Exclude volatile observation timestamps and operation IDs. A changed
// member, native receipt, credential or effective input invalidates coverage.
func observationDigest(state *engine.State) string {
	records := map[string]any{}
	for id, r := range state.Records {
		fields := []any{r.Creator, r.InstallRequest, r.CreationCommit, r.Pins, r.Identity, r.Initial, r.Immutable, r.Request, r.Outcome, r.Receipts, r.ApprovedPin}
		// Preserve existing checkpoints when the record has neither kind of evidence.
		if len(r.ImmutableMembers) > 0 || r.PreviousProducer != "" || r.PreviousRequest != "" || r.PreviousAttempt != 0 {
			fields = append(fields, r.ImmutableMembers, r.PreviousProducer, r.PreviousRequest, r.PreviousAttempt)
		}
		records[id] = fields
	}
	data, _ := json.Marshal(records)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func VerifiedCheckpoint(state *engine.State, op *engine.Operation) bool {
	cp := state.Checkpoint
	return cp != nil && cp.Complete && cp.Command == "apply" && cp.Commit == op.Commit && maps.Equal(cp.Commits, op.Commits) && maps.Equal(cp.SecretVersions, op.SecretVersions) && state.CheckpointEvidence == observationDigest(state)
}

func CaptureCheckpoint(state *engine.State) {
	if op := state.Last; op != nil && len(op.PendingEnrollment) == 0 && (op.Scope == "" || op.Scope == "[null,false]") && op.Command == "apply" && op.Complete && op.Commit != "" && op.Commits[api.Blueprint] == op.Commit {
		snapshot := *op
		snapshot.SecretVersions = maps.Clone(op.SecretVersions)
		snapshot.Commits = maps.Clone(op.Commits)
		state.Checkpoint = &snapshot
		state.CheckpointEvidence = observationDigest(state)
	}
}
func selection(state *engine.State) *engine.Operation {
	if state.Checkpoint != nil {
		return state.Checkpoint
	}
	if state.Last != nil && state.Last.Scope == "" {
		return state.Last
	}
	return nil
}

func (p *Point) coverage(objects []api.Object, state *engine.State) {
	p.Survivors = Survivors(objects)
	if state.OpenIntents().HasReplacement() {
		p.Gaps = append(p.Gaps, "member replacement in progress")
	}
	if state.Last != nil && !state.Last.Complete {
		p.Gaps = append(p.Gaps, "unfinished operation "+state.Last.ID)
	}
	if state.OpenIntents().HasRotation() {
		p.Gaps = append(p.Gaps, "credential rotation in progress")
	}
	if state.Checkpoint != nil && (state.Last == nil || state.CheckpointEvidence != observationDigest(state)) {
		p.Gaps = append(p.Gaps, "observations changed since the last complete verification")
	}
	if len(p.Survivors) == 0 {
		return
	}
	op := selection(state)
	if op == nil || op.Command != "apply" || !op.Complete || op.Commit != p.Selected[api.Blueprint] ||
		!maps.Equal(op.Commits, p.Selected) || len(state.Records) == 0 {
		p.Gaps = append(p.Gaps, "no completed apply at the archived revisions")
	}
	for _, o := range objects {
		switch recoveryEvidence(o) {
		case plan.RecoveryReceipt:
			rec := state.Records[o.Identity()]
			if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Receipts[0].Kind != "GitBranch" ||
				rec.Receipts[0].UID == "" || rec.Receipts[0].Basis == "" || rec.Receipts[0].Basis != p.Selected[o.Metadata.Name] {
				p.Gaps = append(p.Gaps, o.Identity()+": missing publication receipt for archived head")
			}
		case plan.RecoveryBackup:
			if !slices.ContainsFunc(p.Backups, func(b ExternalBackup) bool { return b.Service == o.Identity() }) {
				p.Gaps = append(p.Gaps, o.Identity()+": missing external backup reference")
			}
		}
	}
	slices.Sort(p.Gaps)
}
