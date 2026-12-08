package operationstore

import (
	"context"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	PowerIntentsVersion  = "power-intents-v1"
	PowerIntentsPath     = "power-intents.json"
	MaxPowerIntents      = 1024
	MaxPowerIntentsBytes = 384 << 10
	PowerFoundOff        = "off"
)

type PowerIntents struct {
	Intents []PowerIntent `json:"intents"`
	Version string        `json:"version"`
}

type PowerIntent struct {
	Block     string `json:"block"`
	Found     string `json:"found"`
	Machine   string `json:"machine"`
	Operation string `json:"operation"`
	Step      string `json:"step"`
}

func validatePowerIntents(record PowerIntents) error {
	if record.Version != PowerIntentsVersion {
		return recordError("power intent record names another version")
	}
	if len(record.Intents) == 0 || len(record.Intents) > MaxPowerIntents {
		return recordError("power intent record holds no intent or more than its bound")
	}
	for i, intent := range record.Intents {
		switch {
		case !reconciliation.ValidSegment(intent.Machine) || !reconciliation.ValidSegment(intent.Block) || !reconciliation.ValidSegment(intent.Step):
			return recordError("power intent record names an invalid Machine, block or step")
		case !reconciliation.ValidOperationID(intent.Operation):
			return recordError("power intent record names an invalid operation")
		case intent.Found != PowerFoundOff:
			return recordError("power intent record names a found power other than off")
		case i > 0 && strings.Compare(record.Intents[i-1].Machine, intent.Machine) >= 0:
			return recordError("power intent record is not sorted by unique Machine")
		}
	}
	return nil
}

func (s *Store) ReadPowerIntents(ctx context.Context) (PowerIntents, error) {
	data, found, err := s.area.Read(ctx, PowerIntentsPath, MaxPowerIntentsBytes)
	if err != nil {
		return PowerIntents{}, err
	}
	if !found {
		s.remember(PowerIntentsPath, nil)
		return PowerIntents{Version: PowerIntentsVersion, Intents: []PowerIntent{}}, nil
	}
	var record PowerIntents
	if err := decodeUnder(data, MaxPowerIntentsBytes, &record, s.running); err != nil {
		return PowerIntents{}, err
	}
	if err := validatePowerIntents(record); err != nil {
		return PowerIntents{}, err
	}
	s.remember(PowerIntentsPath, slices.Clone(data))
	return record, nil
}

func (s *Store) PublishPowerIntents(ctx context.Context, record PowerIntents) error {
	expected, read := s.expectation(PowerIntentsPath)
	if !read {
		return defectError("power intent publication lacks its exact read expectation")
	}
	if len(record.Intents) == 0 {
		if expected == nil {
			return nil
		}
		if err := s.area.RemoveRecord(ctx, PowerIntentsPath, expected); err != nil {
			return err
		}
		s.remember(PowerIntentsPath, nil)
		return nil
	}
	if err := validatePowerIntents(record); err != nil {
		return err
	}
	encoded, err := encode(record, MaxPowerIntentsBytes)
	if err != nil {
		return err
	}
	if err := s.area.Replace(ctx, PowerIntentsPath, encoded, expected); err != nil {
		return err
	}
	s.remember(PowerIntentsPath, slices.Clone(encoded))
	return nil
}
