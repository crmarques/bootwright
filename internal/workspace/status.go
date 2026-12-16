package workspace

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/parallel"
)

// RepositoryStatus separates the local head from the last server observation.
// Display marks are never authority to deploy or replace a branch.
type RepositoryStatus struct {
	Head         string    `json:"head"`
	Applied      string    `json:"applied,omitempty"`
	CommitsAfter *int      `json:"commitsAfter,omitempty"`
	Diverged     bool      `json:"divergedFromApplied,omitempty"`
	Compatible   string    `json:"compatible,omitempty"`
	LastSync     time.Time `json:"lastSync,omitzero"`
	LastFailure  time.Time `json:"lastFailure,omitzero"`
	SyncState    string    `json:"syncState"`
	Fetched      string    `json:"lastFetched,omitempty"`
}

func (c Context) LocalRevisions(ctx context.Context) (map[string]RepositoryStatus, error) {
	copies, err := c.repositories()
	if err != nil {
		return nil, err
	}
	result := map[string]RepositoryStatus{}
	names := slices.Sorted(maps.Keys(copies))
	rows := make([]RepositoryStatus, len(names))
	err = parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		head, err := copies[names[i]].Head(ctx)
		rows[i] = RepositoryStatus{Head: head, SyncState: "unknown"}
		return err
	})
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		result[name] = rows[i]
	}
	// Reuse the local heads across compatibility checks. No network access,
	// blueprint compilation or unbounded enumeration of Git history.
	lookup := func(name string) (string, error) { return result[name].Head, nil }
	err = parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		copy := copies[name]
		row := result[name]
		sync, err := copy.SyncStatus()
		if err != nil {
			return err
		}
		row.LastSync, row.LastFailure = sync.LastSync, sync.Failed
		if sync.State != "" {
			row.SyncState = sync.State
		}
		row.Fetched = sync.Server
		applied, compatible, err := copy.Marks(ctx)
		if err != nil {
			return err
		}
		if compatible != "" && sync.Compatible == compatible && compatibleWith(name, sync, lookup) {
			row.Compatible = compatible
		}
		row.Applied = applied
		if applied != "" {
			// A nonzero left count means the applied commit is not an ancestor.
			raw, err := copy.oid(ctx, nil, "rev-list", "--count", "--left-right", applied+"..."+row.Head)
			if err != nil {
				return err
			}
			left, right, ok := strings.Cut(raw, "\t")
			if !ok {
				return Diverged
			}
			if left != "0" {
				row.Diverged = true
			} else {
				ahead, err := strconv.Atoi(right)
				if err != nil {
					return err
				}
				row.CommitsAfter = &ahead
			}
		}
		rows[i] = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		result[name] = rows[i]
	}
	return result, nil
}
