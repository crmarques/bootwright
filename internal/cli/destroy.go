package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
)

// destroy removes what this context made. It works from the input that each thing was built from, not from that of today.
func destroy(s *session) error {
	records, err := s.writer.Records()
	if err != nil {
		return err
	}
	units := slices.Sorted(maps.Keys(records))
	if s.has("--name") {
		if units, err = recorded(s.get("--name"), units); err != nil {
			return err
		}
	}
	if len(units) == 0 {
		s.done(map[string]any{}, "This context has made nothing that still stands.", nothingLeft)
		return nil
	}
	model, err := s.lastUsed()
	if err != nil {
		return err
	}
	place, err := s.place()
	if err != nil {
		return err
	}
	k, err := s.worker(place, model)
	if err != nil {
		return err
	}
	gone, err := k.LookAway(s.ctx, units)
	if err != nil {
		return err
	}
	why, lost, calls := removals(gone)
	why.write(s.err, "")
	s.tell()
	if slices.ContainsFunc(lost, func(one string) bool { return strings.Contains(one, " disk ") }) { // DESTROY-80
		fmt.Fprintln(s.err, "\n`destroy` clears only the labels of the disks below. You cannot get their data back, but others can still read it with the right tools. Overwrite a disk before you give it away.")
	}
	if err := s.allowLoss(s.writer.Name, lost); err != nil {
		return err
	}
	s.began = true
	outcomes, err := k.run(calls, func() ([]build.Outcome, error) { return k.Destroy(s.ctx, gone) })
	ends, failures, _ := s.ended(outcomes)
	next := "As long as an object is declared, `bootwright apply` builds it again."
	switch left, readErr := s.writer.Records(); {
	case len(failures) > 0:
		next = "Remove the causes below, then run the same command again. It goes on with what is left."
	case err != nil:
		next = "Run the same command again. It goes on with what is left."
	case readErr == nil && len(left) == 0:
		next = "Run `bootwright apply` to build everything again. When nobody needs the context and its secret values, run `bootwright context delete --name " + s.writer.Name + "`."
	}
	s.show(map[string]any{"units": ends, "next": next}, func(w io.Writer) {
		ends.write(w, "")
		fmt.Fprintf(w, "\nNext: %s\n", next)
	})
	return errors.Join(failures.Err(), err)
}

// recorded finds the units that `destroy` or `forget` shall take away. For these, a similar name is no good advice: it can
// be the machine next to the one that was meant.
func recorded(names string, known []string) ([]string, error) {
	units, err := pick(names, known)
	for _, e := range fail.All(err) {
		if e.Code == "cli.unknown" {
			e.Message = strings.Replace(e.Message, "there is no unit", "this context has no record of", 1)
			e.Detail, e.Next = nil, "Run `bootwright status`. It shows what this context has built."
		}
	}
	return units, err
}

// lastUsed gives the input that the last command used. It says through which proxy this controller works.
func (s *session) lastUsed() (*input.Model, error) {
	states, err := s.context.States(s.ctx)
	if err != nil {
		return nil, err
	}
	if len(states) == 0 {
		return nil, errors.New("the context has records, and no state of the input")
	}
	return s.former()(states[0].Commit)
}

// removals gives why each unit goes, what is lost with it (DESTROY-80, DESTROY-81), and how many need work of their own.
func removals(gone []*plan.Removal) (list rows, lost []string, calls int) {
	list.columns = "unit why"
	for _, g := range gone {
		why := "you named it"
		if len(g.With) > 0 {
			why = "it goes together with " + strings.Join(shortNames(g.With), ", ")
		} else if calls++; g.Why != "" {
			why = "it needs " + short(g.Why)
		}
		list.add(short(g.ID), why)
		lost = append(lost, g.Loses...)
	}
	return list, lost, calls
}

// forget drops records with the values that came from their units, and contacts nothing (DESTROY-86).
func forget(s *session) error {
	records, err := s.writer.Records()
	if err != nil {
		return err
	}
	units, err := recorded(s.get("--name"), slices.Sorted(maps.Keys(records)))
	if err != nil {
		return err
	}
	needs := map[string][]string{}
	for unit, r := range records {
		needs[unit] = r.Needs
	}
	if err := plan.Forget(needs, units); err != nil {
		return err
	}
	var lost []string
	for _, unit := range units {
		lost = append(lost, "the record of "+short(unit)+". The thing stays as it is, and Bootwright does not know any more that it made it")
		for _, name := range records[unit].Secrets {
			lost = append(lost, "the secret value "+name)
		}
	}
	if err := s.allowLoss(s.writer.Name, lost); err != nil {
		return err
	}
	s.began = true
	for _, unit := range units {
		if err := s.writer.Drop(unit); err != nil {
			return err
		}
	}
	names := shortNames(units)
	s.done(map[string]any{"forgotten": names}, "Forgotten: "+strings.Join(names, ", ")+".",
		"What still stands goes on, and nobody owns it. When it is still needed, take its object out of the input files: else `bootwright apply` builds it again. Remove it by hand only when nobody needs it.")
	return nil
}
