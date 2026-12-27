package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
)

const repositories = "GitRepository/"

// contextFetch brings the copies up to date, by hand or by the timer (COPIES-1). It takes no lock (COPIES-3).
func contextFetch(s *session) error {
	name := s.context.Name
	b, err := build.New(build.Settings{Context: s.context, Command: s.name, Files: s.Files,
		Calls: &call.Place{Context: name, Private: s.Host.Private(name), Large: s.context.CopiesWork()}})
	if err != nil {
		return err
	}
	defer b.Drop()
	notes, err := b.FetchCopies(s.ctx, egress)
	if s.notes = append(s.notes, notes...); err != nil {
		return err
	}
	if len(notes) > 0 {
		s.code = exitFailed
	}
	records, err := s.context.Records()
	if err != nil {
		return err
	}
	shown, _, err := s.copies(records)
	if err != nil {
		return err
	}
	s.show(map[string]any{"context": name, "copies": shown}, func(w io.Writer) {
		if len(shown.list) == 0 {
			fmt.Fprintf(w, "The context %s has no platform repository yet, so there is nothing to fetch.\n", name)
		}
		shown.write(w, "Copies of the repositories:")
	})
	return nil
}

// copies lists the copy of each platform repository, with a note for each that is more than a day old (COPIES-4).
func (s *session) copies(records map[string]store.Record) (shown rows, old fail.List, err error) {
	shown.columns = "repository commit fetched"
	list, err := s.context.Copies(s.ctx)
	for _, unit := range slices.Sorted(maps.Keys(records)) { // one that no fetch has seen yet
		name, is := strings.CutPrefix(unit, repositories)
		if is && err == nil && len(build.Pushed(records[unit])) > 0 && !slices.ContainsFunc(list, func(c store.Copy) bool { return c.Name == name }) {
			list = append(list, store.Copy{Name: name})
		}
	}
	for _, c := range list {
		r, known := records[repositories+c.Name]
		if c.Commit == "" {
			shown.add(repositories+c.Name, "none", "never")
		} else {
			shown.add(repositories+c.Name, fmt.Sprintf("%.12s", c.Commit), c.Fetched)
		}
		since := c.Fetched
		if c.Commit == "" {
			since = r.Ended
		}
		if time.Since(since) <= 24*time.Hour {
			continue
		}
		e := fail.New("copies.old", "The last good fetch was on %s.", c.Fetched.Format(time.RFC3339))
		if c.Commit == "" {
			e.Message = "There is no copy, because no fetch was good yet."
		}
		switch e.Object = repositories + c.Name; {
		case !known:
			e.Message += " The context has no record of this repository, so nothing fetches it."
			e.Next = "Nothing, as long as the platform goes without this repository. After it was lost, `bootwright capture` takes this copy."
		case c.Failed != nil:
			e.Message += fmt.Sprintf(" The reason: %s (%s)", c.Failed.Message, c.Failed.Code)
			e.Detail = c.Failed.Detail
		default:
			e.Message += " No fetch ran since then."
			e.Next = fmt.Sprintf("Run `bootwright context fetch`, and look at the timer with `systemctl status bootwright-copies@%s.timer`.", s.context.Name)
		}
		old = append(old, e)
	}
	return shown, old, err
}

// showCopies is the part of `status` about the copies.
func (s *session) showCopies(records map[string]store.Record, result map[string]any) (func(io.Writer), error) {
	shown, old, err := s.copies(records)
	s.notes = append(s.notes, old...)
	result["copies"] = shown
	return func(w io.Writer) { shown.write(w, "Copies of the repositories:") }, err
}

// lostCopies names what goes with a context that is deleted.
func (s *session) lostCopies(c *store.Context) (lost []string) {
	list, err := c.Copies(s.ctx)
	if err != nil {
		return []string{"its copies of the platform repositories"}
	}
	for _, one := range list {
		if one.Commit != "" {
			lost = append(lost, fmt.Sprintf("the copy of %s with its history, commit %.12s of %s", repositories+one.Name, one.Commit, one.Fetched.Format(time.RFC3339)))
		}
	}
	return lost
}

// keepTimer is the end of each command that changes a context, and of a fetch: the timer exists as long as the context
// has a platform repository (COPIES-6). The lock of the context is given back before, so nobody waits for systemd.
func (s *session) keepTimer(err error) {
	name, fetches := s.changed, s.command != nil && s.name == "context fetch"
	switch {
	case s.context != nil && (fetches || s.command != nil && s.needs == toWrite && !s.has("--check")):
		name = s.context.Name
	case fetches && fail.Code(err) == "cli.unknown": // the context was deleted, and its timer is still there
		name = s.get("--context")
	}
	if name == "" || err != nil && !s.began && !fetches {
		return
	}
	ctx := s.ctx
	if !fetches {
		ctx = context.WithoutCancel(ctx) // an interrupt ends the command, but not this
	}
	err = s.Host.KeepTimer(ctx, name, func() (bool, error) { return s.hasRepository(name) })
	// Who stops a fetch can have the lock that this needs. The next fetch does it.
	if err != nil && (!fetches || ctx.Err() == nil) {
		e := fail.All(err)[0]
		e.Next = cmp.Or(e.Next, "Remove the cause that the message names, then run `bootwright context fetch --context "+name+"`.")
		s.notes = append(s.notes, e)
	}
}

// hasRepository says whether a context exists and has the record of a GitRepository.
func (s *session) hasRepository(name string) (bool, error) {
	c, err := s.store().Open(name)
	if fail.Code(err) == "cli.unknown" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	records, err := c.Records()
	for unit := range records {
		if strings.HasPrefix(unit, repositories) {
			return true, nil
		}
	}
	return false, err
}
