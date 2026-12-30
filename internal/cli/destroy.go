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
	"github.com/crmarques/bootwright/internal/store"
)

// destroy removes what this context made. It works from the input that each thing was built from, not from that of today.
func destroy(s *session) error {
	records, err := s.writer.Records()
	if err != nil {
		return err
	}
	units := slices.Sorted(maps.Keys(records))
	if s.has("--name") {
		if units, err = s.recorded(units); err != nil {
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
	fmt.Fprintln(s.err, "Looking at what goes ...") // a Git server can take minutes to give no answer (GIT-97)
	gone, err := k.LookAway(s.ctx, units)
	if err != nil {
		return err
	}
	calls, lost := s.goes(records, gone), []string{}
	for _, g := range gone {
		lost = append(lost, g.Loses...)
	}
	s.tell()
	if slices.ContainsFunc(lost, func(one string) bool { return strings.Contains(one, " disk ") }) { // DESTROY-80
		fmt.Fprintln(s.err, "\n`destroy` clears only the labels of the disks below. You cannot get their data back, but others can still read it with the right tools. Overwrite a disk before you give it away.")
	}
	if err := s.allowLoss(s.writer.Name, lost); err != nil {
		return err
	}
	outcomes, err := k.run(calls, func() ([]build.Outcome, error) { return k.Destroy(s.ctx, gone) })
	if outcomes == nil && err != nil { // the second look for the root of a group (GROUPS-10)
		return err
	}
	s.began = true
	ends, failures, _ := s.ended(outcomes)
	next := "As long as an object is declared, `bootwright apply` builds it again."
	left, readErr := s.writer.Records()
	isGone := func(unit string) bool { _, stands := left[unit]; return !stands && readErr == nil }
	rest := slices.DeleteFunc(units, isGone)
	if len(rest) == 0 { // what went together with a named unit can still have its record
		for _, g := range gone {
			rest = append(rest, g.ID)
		}
		rest = slices.DeleteFunc(rest, isGone)
	}
	switch {
	case len(rest) > 0 && len(failures) > 0:
		next = "Remove the causes below, then run " + s.again(rest) + ". It goes on with what is left."
	case len(rest) > 0 && err != nil:
		next = "Run " + s.again(rest) + ". It goes on with what is left."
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
// be the machine next to the one that was meant. An earlier try can have taken some of them away. Nobody can tell that from
// a typing error, so the operator gets the command without them.
func (s *session) recorded(known []string) ([]string, error) {
	units, err := pick(s.get("--name"), known)
	for _, e := range fail.All(err) {
		if e.Code == "cli.unknown" {
			e.Message = strings.Replace(e.Message, "there is no unit", "this context has no record of", 1)
			e.Detail, e.Next = nil, "Run `bootwright status`. It shows what this context has built."
			if len(units) > 0 {
				e.Next += " When an earlier try took it away, go on with " + s.again(units) + "."
			}
		}
	}
	return units, err
}

// again gives this command with the units that it still has to take, or for everything.
func (s *session) again(units []string) string {
	if s.has("--name") {
		return "`bootwright " + s.command.name + " --name " + strings.Join(shortNames(units), ",") + "`"
	}
	return "`bootwright " + s.command.name + " --all`"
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

// goes shows why each unit goes, and which ones need it and stay (DESTROY-81). calls says how many need work of their own.
func (s *session) goes(records map[string]store.Record, gone []*plan.Removal) (calls int) {
	list, stays, goes := rows{columns: "unit why"}, rows{columns: "unit needs"}, []string{}
	for _, g := range gone {
		goes = append(goes, g.ID)
		why := "you named it"
		switch {
		case len(g.With) > 0:
			why = "it goes together with " + strings.Join(shortNames(g.With), ", ")
		case g.In != nil:
			why = "it stands in " + strings.Join(shortNames(g.In), ", ")
		case g.Uses != "":
			why = "it needs " + short(g.Uses)
		}
		if g.With == nil {
			calls++
		}
		list.add(short(g.ID), why)
	}
	for _, unit := range slices.Sorted(maps.Keys(records)) {
		needs := slices.DeleteFunc(slices.Clone(records[unit].Needs), func(need string) bool { return !slices.Contains(goes, need) })
		if len(needs) > 0 && !slices.Contains(goes, unit) {
			stays.add(short(unit), shortNames(needs))
		}
	}
	list.write(s.err, "")
	stays.write(s.err, "These units need one of them, and stay. Perhaps they do not work without it:")
	return calls
}

// forget drops records with the values that came from their units, and contacts nothing (DESTROY-86).
func forget(s *session) error {
	records, err := s.writer.Records()
	if err != nil {
		return err
	}
	units := slices.Sorted(maps.Keys(records))
	if s.has("--name") {
		if units, err = s.recorded(units); err != nil {
			return err
		}
	}
	if len(units) == 0 {
		s.done(map[string]any{"forgotten": units}, "This context has no records.", nothingLeft)
		return nil
	}
	known := build.Known(records)
	gone, unknown := plan.Forget(known, units, s.former())
	s.goes(records, gone)
	if unknown != nil {
		fmt.Fprintf(s.err, "\nBootwright cannot read the input from which these units were built, so it does not know whether they stand in one of them: %s."+
			" Name them too when they are gone.\n", strings.Join(shortNames(unknown), ", "))
	}
	goes := func(id string) bool {
		return slices.ContainsFunc(gone, func(g *plan.Removal) bool { return g.ID == id })
	}
	for _, unit := range slices.Sorted(maps.Keys(records)) { // GROUPS-10
		r := records[unit]
		switch {
		case r.Places != "" && goes(unit): // GROUPS-14
			fmt.Fprintf(s.err, "\nWhat %s has made still places %s, and nobody here would know it any more. While its cluster answers, run `bootwright destroy --name %s` instead.\n",
				short(unit), r.Places, short(unit))
		case !strings.Contains(unit, " on ClusterGroup/") || r.HandedOver.IsZero():
		case goes(unit):
			fmt.Fprintf(s.err, "\nWhen %s still runs on any member of its group, the next `apply` can build a second one beside it.\n", short(unit))
			_, group, _ := strings.Cut(unit, " on ")
			if placing := plan.Placing(nil, known, group); placing != "" {
				fmt.Fprintf(s.err, "And what %s has made can still start %s on any member, with its data.\n", short(placing), short(unit))
			}
		case slices.ContainsFunc(r.Needs, goes):
			fmt.Fprintf(s.err, "\nGit owns %s, so another member can still have it with its data. When it is lost too, name it as well.\n", short(unit))
			if slices.ContainsFunc(r.Needs, func(id string) bool { return strings.HasPrefix(id, "KubernetesCluster/") && goes(id) }) {
				fmt.Fprintf(s.err, "Switch off a cluster that can still run before you forget it: the next `apply` can start %s on another member.\n", short(unit))
			}
		}
	}
	var lost, names []string
	for _, g := range gone {
		names = append(names, short(g.ID))
		lost = append(lost, "the record of "+short(g.ID)+". The thing stays as it is, and Bootwright does not know any more that it made it")
		for _, name := range records[g.ID].Secrets {
			lost = append(lost, "the secret value "+name)
		}
	}
	if err := s.allowLoss(s.writer.Name, lost); err != nil {
		return err
	}
	s.began = true
	for _, g := range gone { // what stands in a unit goes before it, so after a cut the operator can still name that unit
		if err := s.writer.Drop(g.ID); err != nil {
			return err
		}
	}
	s.done(map[string]any{"forgotten": names}, "Forgotten: "+strings.Join(names, ", ")+".",
		"For what is gone, run `bootwright capture`, then `bootwright apply`: it builds again what the input files declare, and connects what uses that. "+
			"When one of these things still stands and somebody needs it, first take its object out of the input files.")
	return nil
}
