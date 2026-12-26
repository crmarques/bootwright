package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/crmarques/bootwright/internal/build"
)

// contextTake records what a person built with a runbook, after Bootwright has looked at it (CONTEXT-21).
func contextTake(s *session) error {
	taken, err := readFile(s.get("--from"))
	if err != nil {
		return err
	}
	place, in, err := s.today()
	if err != nil {
		return err
	}
	commit, err := s.context.LastChange(s.ctx, in.Commit)
	if err != nil {
		return err
	}
	units, err := unitNames(in.Model)
	if err != nil {
		return err
	}
	records, err := s.writer.Records()
	if err != nil {
		return err
	}
	units = slices.DeleteFunc(units, func(unit string) bool { _, known := records[unit]; return known })
	k, err := s.worker(place, in.Model)
	if err != nil {
		return err
	}
	fmt.Fprintf(s.err, "This records what was built by hand with the runbook. Units without a record: %d.\n"+
		"Bootwright looks at each one, and changes nothing on the platform. It downloads the programs of vendors that it needs for that.\n", len(units))
	if err := s.agree(); err != nil {
		return err
	}
	all, err := k.run(len(units), func() ([]build.Outcome, error) { return k.Take(s.ctx, commit, in.Files, in.Model, taken) })
	if len(all) == 0 && err != nil {
		return err
	}
	s.began = true
	table, failures, whole := s.ended(all)
	next := "Run `bootwright status`."
	if !whole || err != nil {
		next = "Run the same command again when the cause is removed. It goes on with the units that have no record."
	}
	s.show(map[string]any{"units": table, "next": next}, func(w io.Writer) {
		if table.write(w, ""); len(all) == 0 {
			fmt.Fprintln(w, "Every unit has a record already.")
		}
		fmt.Fprintf(w, "\nNext: %s\n", next)
	})
	return errors.Join(failures.Err(), err)
}
