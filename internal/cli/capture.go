package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/crmarques/bootwright/internal/capture"
)

// captureCommand brings the input files up to date with the platform.
func captureCommand(s *session) error {
	place, in, err := s.today()
	if err != nil {
		return err
	}
	units, err := s.units("--name", in.Model)
	if err != nil {
		return err
	}
	writer := s.writer
	s.writer = nil // the look changes nothing, so it gets none
	k, err := s.worker(place, in.Model)
	if err != nil {
		return err
	}
	fmt.Fprintln(s.err, "Looking at the platform ...")
	found, err := capture.Look(s.ctx, k.Builder, in, units)
	if found != nil { // also beside `capture.invalid`
		s.notes = append(s.notes, found.NoAnswer...)
		s.show(map[string]any{"found": found}, func(w io.Writer) { writeFound(w, found) })
	}
	if err != nil {
		return err
	}
	switch {
	case len(found.NoAnswer) > 0:
		s.code = exitFailed
	case s.has("--check") && found.Differs():
		s.code = exitDifferent
	}
	if s.has("--check") || !found.Writes() {
		return nil
	}
	s.tell()
	fmt.Fprintf(s.err, "\nThis makes one commit with these changes in %s. It changes nothing on the platform.\n", s.context.Repository)
	if err := s.agree(); err != nil {
		return err
	}
	state, err := found.Write(s.ctx, writer)
	s.began = state.Commit != "" // without a commit, nothing was changed
	if err != nil {
		return err
	}
	s.done(map[string]any{"found": found, "commit": state.Commit, "state": state.Number},
		"The input files have these changes. This is commit "+state.Commit+".",
		fmt.Sprintf("Run `bootwright state show --state %d`. It names what was never built like this.", state.Number))
	return nil
}

func writeFound(w io.Writer, f *capture.Found) {
	copies := rows{columns: "repository commit fetched age"}
	for _, c := range f.Copies {
		copies.add(short(c.Repository), fmt.Sprintf("%.12s", c.Commit), c.Fetched, since(c.Fetched))
	}
	values, edited, left := rows{columns: "object field input platform file"}, rows{columns: "unit field input proved"}, rows{columns: "what field why about"}
	for _, v := range f.Values {
		values.add(short(v.Object), v.Path, value(v.Old), value(v.New), fmt.Sprintf("%s:%d", v.File, v.Line))
	}
	for _, e := range f.Edited {
		proved := "no"
		if e.Proved {
			proved = "yes"
		}
		edited.add(short(e.Unit), e.Object+" "+e.Path, value(e.New), proved)
	}
	apart := map[string][]string{} // by reason, the units that are not compared
	for _, l := range f.Left {
		if l.Why == capture.NotBuilt || l.Why == capture.Removing {
			apart[l.Why] = append(apart[l.Why], short(l.Object))
			continue
		}
		left.add(short(l.Object), l.Path, l.Why, l.About)
	}
	values.write(w, "These values go into the files:")
	for _, b := range f.Branches {
		fmt.Fprintf(w, "\nThe content of %s goes into its folder in gitops-repos/, from commit %.12s:\n", b.Repository, b.Commit)
		for _, file := range b.Files {
			fmt.Fprintf(w, "  %s\n", line(file))
		}
	}
	copies.write(w, "This content is that of the copy on the controller. It is as old as the last fetch, and what people changed after that is not in it:")
	edited.write(w, "Somebody changed these fields in the input files. They count as true from now on, also where the platform does not prove it:")
	left.write(w, "These stay as they are, and you decide:")
	if n := len(f.NotChecked); n > 0 {
		fmt.Fprintf(w, "\nNot checked, because nothing can read them: %d fields. `-o json` names them.\n", n)
	}
	if never := apart[capture.NotBuilt]; len(never) > 0 {
		fmt.Fprintf(w, "\nNever built to the end, so not compared with the platform: %s\n", strings.Join(never, ", "))
	}
	if begun := apart[capture.Removing]; len(begun) > 0 {
		fmt.Fprintf(w, "\n`destroy` has begun with these, so they are not compared with the platform: %s\nRun `bootwright destroy --name %s` to go on with the removal, or `bootwright apply` to build them again.\n",
			strings.Join(begun, ", "), strings.Join(begun, ","))
	}
	if !f.Differs() && len(f.NoAnswer) == 0 {
		fmt.Fprintln(w, "\nWhat was built is as the input files say.")
	}
}
