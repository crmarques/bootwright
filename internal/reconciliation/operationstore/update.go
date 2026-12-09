package operationstore

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type UpdateMember struct {
	Over  string       `json:"over"`
	Prior string       `json:"prior,omitempty"`
	Moves []UpdateMove `json:"moves"`
}

type UpdateMove struct {
	Step    string   `json:"step"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Secrets []string `json:"secrets"`
}

const MaxUpdateSecrets = 64

type LineageUpdate struct {
	Operation Operation
	Plan      reconciliation.Plan
	States    reconciliation.BlockStates
}

func validateUpdate(operation Operation) error {
	if operation.Verb != reconciliation.Update {
		if operation.Update != nil {
			return recordError("only an update operation records an update member")
		}
		return nil
	}
	member := operation.Update
	if member == nil || operation.Source != "" || operation.Predecessor != "" || operation.Restores != "" || operation.Replaces != "" ||
		operation.Stage != nil || len(operation.Rebound) != 0 || len(operation.DeferredSourceProofs) != 0 {
		return recordError("an update operation records only the operation it rides and its moves")
	}
	if !reconciliation.ValidOperationID(member.Over) || member.Over == operation.ID ||
		member.Prior != "" && (!reconciliation.ValidOperationID(member.Prior) || member.Prior == operation.ID || member.Prior == member.Over) {
		return recordError("an update operation names an invalid operation it rides or update before it")
	}
	if len(member.Moves) == 0 || len(member.Moves) > reconciliation.MaxBlocks ||
		!slices.IsSortedFunc(member.Moves, func(x, y UpdateMove) int { return strings.Compare(x.Step, y.Step) }) {
		return recordError("an update operation's moves must form a bounded set ordered by step")
	}
	var issued []string
	for index, move := range member.Moves {
		if !reconciliation.ValidSegment(move.Step) || index != 0 && member.Moves[index-1].Step == move.Step ||
			move.From == "" || move.To == "" || len(move.From) > maxIdentifier || len(move.To) > maxIdentifier || move.From == move.To {
			return recordError("an update move names an invalid step or binding")
		}
		if len(move.Secrets) == 0 || len(move.Secrets) > MaxUpdateSecrets || !slices.IsSorted(move.Secrets) ||
			len(slices.Compact(slices.Clone(move.Secrets))) != len(move.Secrets) ||
			slices.ContainsFunc(move.Secrets, func(name string) bool { return name == "" || len(name) > maxIdentifier }) {
			return recordError("an update move's Secrets must form a bounded ordered set")
		}
		issued = append(issued, move.To)
	}
	slices.Sort(issued)
	if !slices.Equal(slices.Compact(issued), operation.Bindings) {
		return recordError("an update operation records exactly the bindings its moves issue")
	}
	return nil
}

func (s *Store) RegisterUpdate(ctx context.Context, operation Operation, plan reconciliation.Plan) error {
	owner := s.area.ContextOwnershipID()
	if !reconciliation.ValidContextOwnershipID(owner) || operation.OwnershipID != "" && operation.OwnershipID != owner {
		return defectError("lifecycle registration has no matching context ownership identity")
	}
	operation.OwnershipID = owner
	if operation.Verb != reconciliation.Update || operation.Update == nil {
		return defectError("only an update operation registers beside the current operation")
	}
	retainedIndex, err := s.Index(ctx)
	if err != nil {
		return err
	}
	if operation.Update.Over != retainedIndex.Current || operation.Update.Prior != retainedIndex.Update {
		return defectError("an update registers only over the context's current operation and after its latest update")
	}
	operation.PreviousPublished, operation.Invocation = retainedIndex.Current, invocationFrom(ctx)
	if err := validateRegistration(operation); err != nil {
		return err
	}
	current, _, err := s.readOperation(ctx, retainedIndex.Current)
	if err != nil {
		return err
	}
	if !UpdatesRide(current) {
		return defectError("an update rides only a completed apply or a done staged destroy")
	}
	unfinished, err := UnfinishedUpdate(ctx, s, retainedIndex)
	if err != nil {
		return err
	}
	if unfinished != "" {
		return defectError("an update registers only once the update " + unfinished + " riding the current operation is done")
	}
	digest, err := plan.Digest()
	if err != nil {
		return err
	}
	if digest != operation.PlanDigest || plan.Verb != operation.Verb {
		return defectError("lifecycle operation does not carry its own plan digest")
	}
	if err := checkContracts(operation, plan, s.kept); err != nil {
		return err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return err
	}
	if err := admitOperations(len(slices.DeleteFunc(claimed, func(directory string) bool { return directory == operation.ID })), plan); err != nil {
		return err
	}
	encodedPlan, err := encode(plan, MaxPlanBytes)
	if err != nil {
		return boundError("lifecycle plan exceeds its encoded plan limit")
	}
	encoded, err := encodeOperation(operation)
	if err != nil {
		return err
	}
	retainedIndex.Update = operation.ID
	retainedIndex.Executable = operation.Executable
	index, err := encode(retainedIndex, MaxIndexBytes)
	if err != nil {
		return err
	}
	if err := s.admitUpdate(ctx, operation, plan, len(encodedPlan)+len(encoded.registration)+encoded.statusLimit()+len(index)); err != nil {
		return err
	}
	if err := s.ensureOperation(ctx, operation.ID); err != nil {
		return err
	}
	if err := s.area.WriteExclusive(ctx, path.Join(operation.ID, "plan.json"), encodedPlan); err != nil {
		return err
	}
	if err := s.area.WriteExclusive(ctx, s.operationPath(operation.ID), encoded.registration); err != nil {
		return err
	}
	if err := s.area.WriteExclusive(ctx, s.operationStatusPath(operation.ID), encoded.status); err != nil {
		return err
	}
	s.remember(s.operationPath(operation.ID), slices.Clone(encoded.registration))
	s.remember(s.operationStatusPath(operation.ID), slices.Clone(encoded.status))
	expected, _ := s.expectation(indexPath)
	if err := s.area.Replace(ctx, indexPath, index, expected); err != nil {
		return err
	}
	s.remember(indexPath, slices.Clone(index))
	if retention, retains := s.logs.(LogRetention); retains {
		retention.Retain(ctx, []string{retainedIndex.Current, operation.ID})
	}
	return nil
}

func UnfinishedUpdate(ctx context.Context, reader UpdateReader, index Index) (string, error) {
	if index.Update == "" || index.Current == "" {
		return "", nil
	}
	over, err := WalkUpdates(ctx, reader, index.Update)
	if err != nil {
		return "", err
	}
	for _, member := range over[index.Current] {
		for _, block := range member.Plan.Blocks {
			if member.States.Of(block.ID) != reconciliation.BlockDone {
				return member.Operation.ID, nil
			}
		}
	}
	return "", nil
}

func UpdatesRide(operation Operation) bool {
	return operation.State == reconciliation.OperationDone &&
		(operation.Verb == reconciliation.Apply || operation.Verb == reconciliation.Destroy && operation.Stage != nil)
}

func (s *Store) admitUpdate(ctx context.Context, operation Operation, plan reconciliation.Plan, registration int) error {
	held, size, err := s.held(ctx, "", operation.ID)
	if err != nil {
		return err
	}
	if entries := FirstPassEntries(plan) + ReservedEntries; held+entries > MaxEntries {
		return refuseAtTheBound(retainedMaximum + ": its operation area cannot hold the first attempts of this update")
	}
	if needed := int64(registration) + int64(len(plan.Blocks))*AttemptBytes + ReservedBytes; size+needed > MaxBytes {
		return refuseAtTheBound(retainedMaximum + ": its operation area cannot hold the records of this update")
	}
	return nil
}

func (s *Store) UpdatesOver(ctx context.Context) (map[string][]LineageUpdate, error) {
	index, err := s.Index(ctx)
	if err != nil {
		return nil, err
	}
	return WalkUpdates(ctx, s, index.Update)
}

func WalkUpdates(ctx context.Context, reader UpdateReader, tip string) (map[string][]LineageUpdate, error) {
	seen := map[string]bool{}
	var chain []LineageUpdate
	for id := tip; id != ""; {
		if err := visitLineageLink(ctx, seen, id, "the updates the context records"); err != nil {
			return nil, err
		}
		record, err := reader.ReadOperation(ctx, id)
		if err != nil {
			return nil, err
		}
		if record.Verb != reconciliation.Update || record.Update == nil || record.ID != id {
			return nil, RecordsDamaged.Fail("the update chain names the operation "+id+", which is no update", "")
		}
		plan, err := reader.ReadPlan(ctx, id)
		if err != nil {
			return nil, err
		}
		states, err := reader.BlockStates(ctx, id, plan)
		if err != nil {
			return nil, err
		}
		chain = append(chain, LineageUpdate{Operation: record, Plan: plan, States: states})
		id = record.Update.Prior
	}
	slices.Reverse(chain)
	var over map[string][]LineageUpdate
	for _, member := range chain {
		if over == nil {
			over = map[string][]LineageUpdate{}
		}
		over[member.Operation.Update.Over] = append(over[member.Operation.Update.Over], member)
	}
	return over, nil
}
