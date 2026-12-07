package operationstore

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type HistoryAttempt struct {
	Number, Resolution int
	ApplyInvocation    int
	DuringRemoval      bool
	Phase              string
	Outcome            reconciliation.Outcome
	Effect             reconciliation.EffectState
	FailureCode, Build string
	Started, Updated   string
}

type BlockHistory struct {
	State    reconciliation.BlockState
	Attempts []HistoryAttempt
}

func (s *Store) AttemptHistory(ctx context.Context, id, block string) (BlockHistory, error) {
	if !reconciliation.ValidOperationID(id) || !reconciliation.ValidSegment(block) {
		return BlockHistory{}, defectError("the lifecycle history identity is invalid")
	}
	state, recorded, err := s.readBlockRecord(ctx, id, block)
	if err != nil {
		return BlockHistory{}, err
	}
	directory := path.Join(id, "blocks", block)
	entries, err := s.area.Entries(ctx, directory)
	if err != nil {
		return BlockHistory{}, err
	}
	if len(entries) > MaxEntries {
		return BlockHistory{}, boundError("the lifecycle history exceeds the operation area entry limit")
	}

	history := []HistoryAttempt{}
	slices.SortFunc(entries, func(a, b Entry) int {
		return strings.Compare(strings.TrimSuffix(a.Name, ".json"), strings.TrimSuffix(b.Name, ".json"))
	})
	attempt, resolution := 0, 0
	var last Attempt
	for _, entry := range entries {
		if !attemptRecordEntry(entry) {
			continue
		}
		record, err := s.readHistoryAttempt(ctx, id, block, directory, entry)
		if err != nil {
			return BlockHistory{}, err
		}
		if record.Resolution == 0 {
			if record.Number != attempt+1 {
				return BlockHistory{}, recordError("the lifecycle attempt history has a gap")
			}
			attempt, resolution = record.Number, 0
		} else {
			if record.Number != attempt || record.Resolution != resolution+1 {
				return BlockHistory{}, recordError("the lifecycle resolution history has a gap")
			}
			resolution = record.Resolution
		}
		last = record
		build := BuildIdentity(record.Build.Executable)
		if record.Build.Executable.Modified && build != "" {
			build += " (modified)"
		}
		var code string
		if record.Failure != nil {
			code = record.Failure.Code
		}
		history = append(history, HistoryAttempt{
			Number: record.Number, Resolution: record.Resolution, ApplyInvocation: record.ApplyInvocation, DuringRemoval: record.Removal, Phase: record.Phase,
			Outcome: record.Outcome, Effect: record.Effect, FailureCode: code, Build: build, Started: record.Started, Updated: record.Updated,
		})
	}
	current, present, err := s.readBlockRecord(ctx, id, block)
	if err != nil {
		return BlockHistory{}, err
	}
	if current != state || present != recorded {
		return BlockHistory{}, HistoryMoved()
	}
	if attempt != 0 && !recorded {
		return BlockHistory{}, recordError("the lifecycle attempt history has no block record")
	}
	if attempt < state.Attempts {
		return BlockHistory{}, recordError("the lifecycle attempt history ends before the block cursor")
	}
	if attempt > state.Attempts {
		if attempt != state.Attempts+1 || last.Phase != "running" || last.Resolution != 0 || len(last.Preparation) != 0 {
			return BlockHistory{}, recordError("a lifecycle history record contradicts the block cursor")
		}
		history[len(history)-1].Phase = "start-uncommitted"
	}
	return BlockHistory{State: state.State, Attempts: history}, nil
}

func (s *Store) readHistoryAttempt(ctx context.Context, id, block, directory string, entry Entry) (Attempt, error) {
	data, found, err := s.area.Read(ctx, path.Join(directory, entry.Name), MaxAttemptBytes)
	if err != nil {
		return Attempt{}, err
	}
	if !found {
		return Attempt{}, recordError("a listed lifecycle history record is missing")
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return Attempt{}, err
	}
	if err := validateAttempt(record); err != nil {
		return Attempt{}, err
	}
	number, err := reconciliation.FormatNumber(record.Number)
	if err != nil {
		return Attempt{}, err
	}
	name := "attempt-" + number
	if record.Resolution != 0 {
		number, err = reconciliation.FormatNumber(record.Resolution)
		if err != nil {
			return Attempt{}, err
		}
		name += "-resolution-" + number
	}
	if entry.Name != name+".json" || record.Block != block {
		return Attempt{}, recordError("a lifecycle history record contradicts its location")
	}
	return record, nil
}
