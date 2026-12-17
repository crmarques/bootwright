package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Abandonment is what context delete --abandon gives up. CannotRead names
// each part Bootwright could not list, never its contents.
type Abandonment struct {
	Records      []string          `json:"records,omitempty"`
	Claims       []string          `json:"claims,omitempty"`
	Reservations map[string]string `json:"reservations,omitempty"`
	Unfinished   string            `json:"unfinishedOperation,omitempty"`
	Recovery     string            `json:"recoveryPoint,omitempty"`
	Repositories map[string]string `json:"repositories,omitempty"`
	CannotRead   []string          `json:"cannotRead,omitempty"`
	State        string            `json:"state"`
}

const unreadableLedger = "hardware claims"

func unlisted(part string, err error) string {
	code, _, _ := strings.Cut(err.Error(), ":")
	if strings.ContainsAny(code, " /") || !strings.Contains(code, ".") {
		return part
	}
	return part + " (" + code + ")"
}

// InspectAbandon lists what the context still holds. The caller holds
// HoldAll, so no command of the context can change it meanwhile.
func (s Store) InspectAbandon(ctx context.Context, c Context) (Abandonment, error) {
	var a Abandonment
	current, err := s.Open(c.Name)
	if err != nil || current.ID != c.ID || current.dir != c.dir {
		return a, errors.New("state.context-exists")
	}
	if point, err := c.Recovery(); err != nil {
		a.CannotRead = append(a.CannotRead, "recovery point")
	} else if point != nil {
		a.Recovery = point.ID
	}
	if state, err := c.Records(); err != nil {
		a.CannotRead = append(a.CannotRead, unlisted("records", err))
	} else {
		for _, r := range state.Records {
			a.Records = append(a.Records, r.Object)
		}
		slices.Sort(a.Records)
		a.Records = slices.Compact(a.Records)
		if state.Last != nil && !state.Last.Complete {
			a.Unfinished = state.Last.ID
		}
		if c.checkJournal(state) != nil {
			a.CannotRead = append(a.CannotRead, "operation history (inconsistent)")
		}
	}
	if a.Reservations, a.Claims, err = s.inspectClaims(c.ID); errors.Is(err, unreadableClaims) {
		a.CannotRead = append(a.CannotRead, unreadableLedger)
	} else if err != nil {
		return a, err
	}
	if copies, err := c.repositories(); err != nil {
		a.CannotRead = append(a.CannotRead, "repository copies")
	} else {
		a.Repositories = map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(copies)) {
			if head, err := copies[name].Head(ctx); err == nil {
				a.Repositories[name] = head
			} else if ctx.Err() != nil {
				return a, ctx.Err()
			} else {
				a.CannotRead = append(a.CannotRead, "repository "+name)
			}
		}
	}
	data, err := json.Marshal(a)
	if err != nil {
		return a, err
	}
	digest := sha256.New()
	digest.Write(data)
	// Bind the bytes that could not be listed, so a change between the
	// review and the acceptance needs a new review.
	bound := map[string]string{"records": c.dir, "records.pending": c.dir, "recovery": c.dir}
	if slices.Contains(a.CannotRead, unreadableLedger) {
		bound["claims.json"] = s.Root
	}
	for _, name := range slices.Sorted(maps.Keys(bound)) {
		raw, err := os.ReadFile(filepath.Join(bound[name], name))
		if err != nil && !os.IsNotExist(err) {
			return a, err
		}
		fmt.Fprintf(digest, "%s:%x\n", name, sha256.Sum256(raw))
	}
	a.State = fmt.Sprintf("%x", digest.Sum(nil))
	return a, nil
}

// Abandon removes the reviewed context whatever its records say. The caller
// holds HoldAll from the review through the removal.
func (s Store) Abandon(ctx context.Context, c Context, review Abandonment) error {
	current, err := s.InspectAbandon(ctx, c)
	if err != nil {
		return err
	}
	if current.State != review.State || !maps.Equal(current.Reservations, review.Reservations) || !slices.Equal(current.Claims, review.Claims) {
		return errors.New("safety.acceptance-required")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.ReplacePolicy(c, nil); err != nil {
		return err
	}
	if err = s.releaseAbandoned(c.ID, review); err != nil {
		return err
	}
	return detach(c)
}

func (s Store) releaseAbandoned(owner string, review Abandonment) error {
	unreadable := slices.Contains(review.CannotRead, unreadableLedger)
	err := s.updateClaims(unreadable, func(claims *[]claimEntry) (bool, error) {
		now, claimed, err := contextClaims(*claims, owner)
		if err != nil {
			return false, err
		}
		slices.Sort(claimed)
		if unreadable || !maps.Equal(now, review.Reservations) || !slices.Equal(claimed, review.Claims) {
			return false, errors.New("safety.acceptance-required: hardware claims changed")
		}
		*claims = slices.DeleteFunc(*claims, func(c claimEntry) bool { return c.Context == owner })
		return len(now)+len(claimed) > 0, nil
	})
	if unreadable && errors.Is(err, unreadableClaims) {
		return nil
	}
	return err
}
