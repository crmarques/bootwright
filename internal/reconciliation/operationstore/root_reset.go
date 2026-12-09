package operationstore

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	RootResetVersion   = 1
	MaxRootResetBytes  = MaxAttemptBytes + 4<<10
	rootResetPrefix    = "root-reset-"
	maxRootResetsPerID = 999
)

type RootReset struct {
	Version  int             `json:"version"`
	Block    string          `json:"block"`
	Number   int             `json:"number"`
	Removal  string          `json:"removal"`
	Step     string          `json:"step"`
	Evidence json.RawMessage `json:"evidence"`
	Recorded string          `json:"recorded"`
}

func validateRootReset(record RootReset) error {
	switch {
	case record.Version != RootResetVersion:
		return recordError("root reset record names another version")
	case !reconciliation.ValidSegment(record.Block) || !reconciliation.ValidSegment(record.Step) || !reconciliation.ValidOperationID(record.Removal):
		return recordError("root reset record names an invalid block, removal or step")
	case record.Number < 1 || record.Number > maxRootResetsPerID:
		return recordError("root reset record number is out of range")
	case len(record.Evidence) == 0 || len(record.Evidence) > MaxAttemptBytes || record.Evidence[0] != '{' || !compact(record.Evidence):
		return recordError("root reset record holds no bounded compact evidence object")
	}
	return validateTimestamps(record.Recorded)
}

func compact(data []byte) bool {
	var buffer bytes.Buffer
	return json.Compact(&buffer, data) == nil && bytes.Equal(buffer.Bytes(), data)
}

func (s *Store) rootResetPath(id, block string, number int) (string, error) {
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return "", err
	}
	return path.Join(id, "blocks", block, rootResetPrefix+name+".json"), nil
}

func (s *Store) RootResets(ctx context.Context, id, block string) ([]RootReset, error) {
	if !reconciliation.ValidOperationID(id) || !reconciliation.ValidSegment(block) {
		return nil, defectError("root reset identity is invalid")
	}
	entries, err := s.area.Entries(ctx, path.Join(id, "blocks", block))
	if err != nil {
		return nil, err
	}
	last := 0
	for _, entry := range entries {
		digits, found := strings.CutPrefix(entry.Name, rootResetPrefix)
		if entry.Directory || !found {
			continue
		}
		if digits, found = strings.CutSuffix(digits, ".json"); !found {
			continue
		}
		number, err := reconciliation.ParseNumber(digits)
		if err != nil {
			return nil, err
		}
		last = max(last, number)
	}
	var records []RootReset
	for number := 1; number <= last; number++ {
		target, err := s.rootResetPath(id, block, number)
		if err != nil {
			return nil, err
		}
		data, found, err := s.area.Read(ctx, target, MaxRootResetBytes)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, recordError("the root reset records have a gap")
		}
		var record RootReset
		if err := s.decodeIn(ctx, id, data, MaxRootResetBytes, &record); err != nil {
			return nil, err
		}
		if err := validateRootReset(record); err != nil {
			return nil, err
		}
		if record.Block != block || record.Number != number {
			return nil, recordError("root reset record contradicts its location")
		}
		records = append(records, record)
	}
	return records, nil
}

func (s *Store) RecordRootReset(ctx context.Context, id, block, removal, step string, evidence json.RawMessage) error {
	state, recorded, err := s.readBlockRecord(ctx, id, block)
	if err != nil {
		return err
	}
	if !recorded || state.State != reconciliation.BlockDone {
		return recordError("a root reset is recorded only against a done block")
	}
	held, err := s.RootResets(ctx, id, block)
	if err != nil {
		return err
	}
	for _, record := range held {
		if record.Removal == removal && record.Step == step {
			if !bytes.Equal(record.Evidence, evidence) {
				return recordError("the removal's step already recorded a different root reset")
			}
			return nil
		}
	}
	now, err := s.now()
	if err != nil {
		return err
	}
	record := RootReset{Version: RootResetVersion, Block: block, Number: len(held) + 1, Removal: removal, Step: step, Evidence: slices.Clone(evidence), Recorded: now}
	if err := validateRootReset(record); err != nil {
		return err
	}
	encoded, err := encode(record, MaxRootResetBytes)
	if err != nil {
		return err
	}
	target, err := s.rootResetPath(id, block, record.Number)
	if err != nil {
		return err
	}
	return s.area.WriteExclusive(ctx, target, encoded)
}
