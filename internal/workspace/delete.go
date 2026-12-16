package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

type Removal struct {
	Reservations map[string]string `json:"reservations,omitempty"`
	Repositories map[string]string `json:"repositories"`
	State        string            `json:"state"`
}

func (c Context) Maintenance() (func(), error) {
	unlock, err := c.PublishLock()
	if err != nil {
		return nil, err
	}
	finish, err := c.lock("keyring", false)
	if err != nil {
		unlock()
		return nil, err
	}
	return func() { finish(); unlock() }, nil
}

func (s Store) InspectDeletion(ctx context.Context, c Context) (Removal, error) {
	var p Removal
	current, err := s.Open(c.Name)
	if err != nil || current.ID != c.ID || current.dir != c.dir {
		return p, errors.New("state.context-exists")
	}
	if point, err := c.Recovery(); err != nil || point != nil {
		return p, errors.New("state.recovery-required")
	}
	state, err := c.Records()
	if err != nil {
		return p, err
	}
	if err = c.checkJournal(state); err != nil {
		return p, errors.New("destroy.in-use: operation evidence is inconsistent")
	}
	var inUse []string
	for _, r := range state.Records {
		if r.Creator != "" || r.Outcome != "done" || r.Action == "claim" {
			inUse = append(inUse, r.Object)
		}
	}
	err = s.updateClaims(true, func(claims *[]claimEntry) (bool, error) {
		reserved, held, err := contextClaims(*claims, c.ID)
		p.Reservations = reserved
		inUse = append(inUse, held...)
		return false, err
	})
	if errors.Is(err, unreadableClaims) {
		return p, errors.New("destroy.in-use: unreadable claims")
	}
	if err != nil {
		return p, err
	}
	if len(inUse) > 0 {
		slices.Sort(inUse)
		return p, fmt.Errorf("destroy.in-use: %s", strings.Join(slices.Compact(inUse), ", "))
	}
	if state.Last != nil && !state.Last.Complete {
		return p, errors.New("apply.pending-object")
	}
	copies, err := c.repositories()
	if err != nil {
		return p, err
	}
	p.Repositories = map[string]string{}
	for name, repo := range copies {
		head, err := repo.Head(ctx)
		if err != nil {
			return p, err
		}
		p.Repositories[name] = head
	}
	p.State, err = c.recoveryDigest(ctx)
	return p, err
}

// Delete removes only the reviewed incarnation, under all three maintenance
// locks. Detach its name atomically before deleting any of its files.
func (s Store) Delete(ctx context.Context, c Context, review Removal) error {
	current, err := s.InspectDeletion(ctx, c)
	if err != nil {
		return err
	}
	if current.State != review.State || !maps.Equal(current.Reservations, review.Reservations) {
		return errors.New("safety.acceptance-required")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.ReplacePolicy(c, nil); err != nil {
		return err
	}
	if err = s.releaseReservations(c.ID, review.Reservations); err != nil {
		return err
	}
	parent := filepath.Dir(c.dir)
	trash := filepath.Join(parent, ".delete-"+c.ID)
	if err = unix.Renameat2(unix.AT_FDCWD, c.dir, unix.AT_FDCWD, trash, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	if err = syncDir(parent); err != nil {
		return err
	}
	if err = os.RemoveAll(trash); err != nil {
		return err
	}
	return syncDir(parent)
}
