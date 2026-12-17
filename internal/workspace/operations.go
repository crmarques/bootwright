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

	Supersedes   string `json:"supersedes,omitempty"`
	SupersededBy string `json:"supersededBy,omitempty"`
}

func Summary(op *engine.Operation) OperationSummary {
	return OperationSummary{ID: op.ID, Command: op.Command, Account: op.Account, Complete: op.Complete, Started: op.Started, Ended: op.Ended, PlanID: op.PlanID(), Commit: op.Commit, Supersedes: op.Supersedes}
}

// SupersededBy names the operation that closed an unfinished one, if any.
func (c Context) SupersededBy(ctx context.Context, id string) (string, error) {
	rows, err := c.Operations(ctx)
	for _, row := range rows {
		if row.ID == id {
			return row.SupersededBy, err
		}
	}
	return "", err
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
	closers := map[string]string{}
	for _, row := range rows {
		if row.Supersedes != "" {
			closers[row.Supersedes] = row.ID
		}
	}
	for i := range rows {
		rows[i].SupersededBy = closers[rows[i].ID]
	}
	slices.SortFunc(rows, func(a, b OperationSummary) int {
		if d := b.Started.Compare(a.Started); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows, nil
}
