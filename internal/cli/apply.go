package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// planned is what `apply` does, with the worker for it.
type planned struct {
	*worker
	work      *build.Work
	units     rows
	connects  rows // units that use something new (BUILD-21)
	open      int  // units that are not done, or only get connected again
	again     int  // of these, the ones that are done
	lost      []string
	downloads []string // the programs of vendors that are not here yet
}

// look reads the commit that is checked out, checks it, and finds out what `apply` does. It changes nothing (BUILD-2).
func (s *session) look() (*planned, error) {
	place, in, err := s.today()
	if err != nil {
		return nil, err
	}
	s.notes = append(s.notes, in.Model.Notes...)
	only, err := s.units("--only", in.Model)
	if err != nil {
		return nil, err
	}
	p := &planned{units: rows{columns: "unit action needs"}, connects: rows{columns: "unit new"}, lost: []string{}}
	if p.worker, err = s.worker(place, in.Model); err != nil {
		return nil, err
	}
	fmt.Fprintln(s.err, "Looking at what is left to build ...")
	if p.work, err = p.Look(s.ctx, in.Commit, in.Files, in.Model, only); err != nil {
		return nil, err
	}
	s.notes = append(s.notes, p.work.Notes...)
	s.keepLogs = slices.ContainsFunc(p.work.Notes, func(e *fail.Error) bool { // the others come from a call that failed
		return !slices.Contains([]string{"build.failed", "build.undeclared", "calls.not-as-declared", "copies.replaced", "git.behind", "secrets.value-invalid", "services.no-answer"}, e.Code)
	})
	for _, u := range p.work.Units {
		needs := shortNames(u.Needs)
		if u.Action == plan.Skip {
			needs = []string{}
		} else {
			p.open++
		}
		if u.New != nil {
			p.connects.add(short(u.ID), shortNames(u.New))
		}
		if u.Action == plan.Connect {
			p.again++
		}
		p.units.add(short(u.ID), u.Action, needs)
		p.lost = append(p.lost, u.Loses...)
	}
	if err := p.tryGenerate(); err != nil {
		return nil, err
	}
	p.downloads, err = p.missing(p.work)
	return p, err
}

// tryGenerate makes the values that `apply` has to generate, and drops them. So one that cannot be generated is refused
// before the first effect.
func (p *planned) tryGenerate() error {
	if len(p.work.Generates) == 0 {
		return nil
	}
	specs, err := build.Specs(p.model)
	if err != nil {
		return err
	}
	ring, err := p.s.context.Keyring()
	if err != nil {
		return err
	}
	_, err = ring.Generate(specs, p.work.Generates...)
	return err
}

func (p *planned) write(w io.Writer) {
	p.units.write(w, "")
	if p.again > 0 && p.again == p.open {
		fmt.Fprintf(w, "\nEvery unit is done, and %d will be connected again.\n", p.again)
	} else {
		fmt.Fprintf(w, "\n%d of %d units are not done.\n", p.open-p.again, len(p.units.list))
	}
	for _, u := range p.work.Units {
		switch u.Action {
		case plan.Complete:
			does := "only gets its record"
			if u.Object.Kind.Name == "KubernetesCluster" {
				does = "its last step runs once more"
			} else if u.New != nil {
				does = "gets connected again, because " + isNew(u.New)
			}
			fmt.Fprintf(w, "%s is complete, and %s.\n", short(u.ID), does)
		case plan.Connect:
			fmt.Fprintf(w, "%s stands, and gets connected again, because %s.\n", short(u.ID), isNew(u.New))
		}
	}
	if len(p.work.Generates) > 0 {
		fmt.Fprintf(w, "Bootwright generates a value for: %s\n", strings.Join(p.work.Generates, ", "))
	}
	if len(p.downloads) > 0 {
		fmt.Fprintf(w, "Bootwright downloads: %s\n", strings.Join(p.downloads, ", "))
	}
}

// isNew says why a unit gets connected again. A group is not new then: it has another primary, another member or another workload.
func isNew(units []string) string {
	var news, said []string
	for _, name := range shortNames(units) {
		if strings.HasPrefix(name, "ClusterGroup/") {
			said = append(said, name+" has changed")
		} else {
			news = append(news, name)
		}
	}
	if len(news) > 0 {
		verb := " is new"
		if len(news) > 1 {
			verb = " are new"
		}
		said = slices.Insert(said, 0, strings.Join(news, ", ")+verb)
	}
	return strings.Join(said, ", and ")
}

func planCommand(s *session) error {
	p, err := s.look()
	if err != nil {
		return err
	}
	next := allDone
	if p.open > 0 {
		next = "Run `bootwright apply`."
	}
	result := map[string]any{"units": p.units, "connects": p.connects, "loses": p.lost, "generates": p.work.Generates, "downloads": p.downloads, "next": next}
	s.show(result, func(w io.Writer) {
		p.write(w)
		writeLoss(w, p.lost)
		fmt.Fprintf(w, "\nNext: %s\n", next)
	})
	return nil
}

func apply(s *session) error {
	ctx := s.ctx
	if limit, err := s.number("--parallel"); err != nil {
		return err
	} else if limit > 0 {
		ctx = parallel.WithLimit(ctx, limit)
	}
	p, err := s.look()
	if err != nil {
		return err
	}
	if p.open > 0 {
		p.write(s.err)
		s.tell()
		if len(p.lost) > 0 {
			err = s.allowLoss(s.writer.Name, p.lost)
		} else {
			err = s.agree()
		}
		if err != nil {
			return err
		}
	}
	before, alone := s.marks(), p.Alone(p.work)
	outcomes, err := p.run(p.open, func() ([]build.Outcome, error) { return p.Apply(ctx, p.work) })
	if outcomes == nil && err != nil { // nothing was built, but the commit can have its mark
		s.began = s.marks() != before
		return err
	}
	s.began = true
	return s.report(p, outcomes, alone, err)
}

// marks counts the states of the context.
func (s *session) marks() int {
	states, _ := s.context.States(context.WithoutCancel(s.ctx))
	return len(states)
}

// ended gives how each unit ended, and what the operator has to correct. A unit that only waits is no error of its own.
// Whole says whether everything is done.
func (s *session) ended(all []build.Outcome) (units rows, failures fail.List, whole bool) {
	units, whole = rows{columns: "unit result reason"}, true
	for _, o := range all {
		result, reason := "done", ""
		if !o.Done && o.Err != nil {
			whole = false
			switch result, reason = "failed", o.Err.Message; {
			case o.Err.Code == "build.waits":
				result = "waits"
			case interrupted(s.ctx, o.Err):
				result, reason = "interrupted", ""
			default:
				if o.Err.Next == "" && remedy(o.Err.Code) == "" {
					o.Err.Next = "Read `bootwright logs --name " + short(o.Unit) + "`, remove the cause, then run `bootwright " + s.name + "` again."
				}
				failures = append(failures, o.Err)
			}
		}
		units.add(short(o.Unit), result, reason)
	}
	return units, failures, whole
}

// report ends `apply` (BUILD-18). alone gives the finished cluster of each member that was built again. The error is an
// interrupt, or a fault of Bootwright itself.
func (s *session) report(p *planned, all []build.Outcome, alone map[string]string, err error) error {
	all = slices.DeleteFunc(all, func(o build.Outcome) bool { // what was done before is no news
		return slices.ContainsFunc(p.work.Units, func(u *plan.Unit) bool { return u.ID == o.Unit && u.Action == plan.Skip })
	})
	units, failures, whole := s.ended(all)
	members := rows{columns: "machine cluster"}
	for _, o := range all {
		if cluster := alone[o.Unit]; cluster != "" && o.Done {
			members.add(o.Unit, cluster)
		}
	}
	note := s.context.ExportNote()
	if note != nil {
		s.notes = append(s.notes, note)
	}
	next := allDone
	switch {
	case len(failures) > 0:
		next = "Remove the causes below, then run `bootwright apply` again. It goes on with the units that are left, and one that is complete by then is not built again."
	case !whole:
		next = "Run `bootwright apply` again. It goes on with the units that are left."
		if s.ctx.Err() != nil {
			next += " What a machine does already, such as its install, goes on there."
		}
	case note != nil:
		next = "Run `bootwright export --to <file>`, and keep the file outside of this controller."
	}
	if !whole && len(failures) == 0 && err == nil {
		failures = fail.List{fail.New("build.waits", "some units were not built")}
	}
	services, values, ends, readErr := s.staying()
	s.show(map[string]any{"units": units, "members": members, "services": services, "values": values, "ends": ends, "next": next}, func(w io.Writer) {
		if units.write(w, ""); len(all) == 0 {
			fmt.Fprintln(w, "Every unit is done already.")
		}
		members.write(w, "These machines were built again, and their clusters stand without them. Add each one with the tools of the cluster:")
		if whole && len(services) > 0 {
			fmt.Fprintf(w, "\nThese services run on this controller: %s\n", strings.Join(services, ", "))
		}
		if whole && len(values) > 0 {
			fmt.Fprintf(w, "\nOnly this controller has these secret values: %s\n", strings.Join(values, ", "))
		}
		if whole {
			ends.write(w, "Nobody renews these logins and certificates:")
		}
		fmt.Fprintf(w, "\nNext: %s\n", next)
	})
	return errors.Join(failures.Err(), err, readErr)
}

// staying gives what the platform still has from this controller (HANDOVER-13): services that run here, values that only
// the keyring has, and what ends.
func (s *session) staying() (services, values []string, ends rows, err error) {
	services, values = []string{}, []string{}
	records, err := s.context.Records()
	for unit := range records {
		if strings.HasPrefix(unit, "ArtifactServer/") {
			services = append(services, unit)
		}
	}
	ring, ringErr := s.context.Keyring()
	for name, value := range ring {
		if value.From != keyring.Operator {
			values = append(values, name)
		}
	}
	slices.Sort(services)
	slices.Sort(values)
	return services, values, endings(ring, time.Time{}), errors.Join(err, ringErr)
}
