package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/parallel"
)

var unknownOperation = errors.New("apply.replan-required: unknown operation ID, check bootwright operation list")

// Operation returns a recorded snapshot, never a path supplied by the caller.
func (c Context) Operation(id string) (*engine.State, error) {
	if !operationID.MatchString(id) {
		return nil, unknownOperation
	}
	if pending, _, err := c.pendingRecords(); err != nil || pending != nil && pending.Last.ID == id {
		return pending, err
	}
	data, err := nativefs.ReadPrivate(filepath.Join(c.dir, "operations", id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, unknownOperation
	}
	if err != nil {
		return nil, err
	}
	var s engine.State
	if json.Unmarshal(data, &s) != nil || s.Last == nil || s.Last.ID != id || s.Last.Plan == nil || s.Records == nil {
		return nil, damagedRecords
	}
	return &s, nil
}

type OperationSummary struct {
	ID       string    `json:"id"`
	Command  string    `json:"command"`
	Account  string    `json:"account"`
	Complete bool      `json:"complete"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended,omitzero"`
	PlanID   string    `json:"planId"`
	Commit   string    `json:"commit"`
}

func Summary(op *engine.Operation) OperationSummary {
	return OperationSummary{op.ID, op.Command, op.Account, op.Complete, op.Started, op.Ended, op.PlanID(), op.Commit}
}

func (c Context) Operations(ctx context.Context) ([]OperationSummary, error) {
	rows := []OperationSummary{}
	entries, err := os.ReadDir(filepath.Join(c.dir, "operations"))
	if errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	pending, _, err := c.pendingRecords()
	if err != nil {
		return nil, err
	}
	if pending != nil {
		rows = append(rows, Summary(pending.Last))
	}
	var ids []string
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || pending != nil && id == pending.Last.ID {
			continue
		}
		ids = append(ids, id)
	}
	results := make([]OperationSummary, len(ids))
	err = parallel.Each(ctx, len(ids), func(ctx context.Context, i int) error {
		s, err := c.Operation(ids[i])
		if err != nil {
			return err
		}
		results[i] = Summary(s.Last)
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, results...)
	slices.SortFunc(rows, func(a, b OperationSummary) int {
		if d := b.Started.Compare(a.Started); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows, nil
}
