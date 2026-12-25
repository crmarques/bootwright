package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/fail"
)

// machine loads the input files as they are on the disk, and finds the Machine of `--name`. It needs no commit, because
// an operator also looks at a machine to write its input.
func (s *session) machine() (*worker, string, error) {
	place, err := s.place()
	if err != nil {
		return nil, "", err
	}
	model, err := s.load(os.DirFS(s.context.Repository), build.Validate(s.ctx, place))
	if err != nil {
		return nil, "", err
	}
	known := map[string]bool{}
	for _, m := range model.Objects("Machine") {
		known[m.Name] = true
	}
	name := strings.TrimPrefix(s.get("--name"), "Machine/")
	if !known[name] {
		return nil, "", unknown("Machine", name, slices.Collect(maps.Keys(known)))
	}
	k, err := s.worker(place, model)
	return k, name, err
}

func machineInspect(s *session) error {
	k, name, err := s.machine()
	if err != nil {
		return err
	}
	facts, err := k.Inspect(s.ctx, k.model, name)
	if err != nil {
		return err
	}
	list := rows{columns: "fact declared reported note"}
	for _, f := range facts {
		note := ""
		switch {
		case f.Reported == "":
			note = "not reported"
		case f.Differs:
			note = "DIFFERS"
		}
		list.add(f.Name, f.Declared, f.Reported, note)
	}
	s.show(list, func(w io.Writer) { list.write(w, "") })
	return nil
}

func machinePower(s *session) error {
	k, name, err := s.machine()
	if err != nil {
		return err
	}
	on, state := s.has("--on"), "off"
	if on {
		state = "on"
	}
	fmt.Fprintf(s.err, "This turns %s the machine %s.\n", state, name)
	if !on { // MACHINES-111
		fmt.Fprintln(s.err, "It asks the operating system to stop. When the machine is still on after 5 minutes, it cuts the power.")
	}
	return k.change(name, "The machine "+name+" is "+state+".", func() error { return k.Power(s.ctx, k.model, name, on) })
}

func machineEject(s *session) error {
	k, name, err := s.machine()
	if err != nil {
		return err
	}
	fmt.Fprintf(s.err, "This takes the medium of the context %s out of the machine %s.\n", s.context.Name, name)
	return k.change(name, "No medium of this context is in the machine "+name+".", func() error { return k.Eject(s.ctx, k.model, name) })
}

// change asks, and shows the progress while something works on a machine.
func (k *worker) change(name, said string, work func() error) error {
	if err := k.s.agree(); err != nil {
		return err
	}
	_, err := k.run(1, func() ([]build.Outcome, error) {
		k.display.started("Machine/" + name)
		err := work()
		k.display.ended("Machine/"+name, err)
		return nil, err
	})
	if err != nil {
		k.s.began = fail.Code(err) != "machines.refused" // that one always comes before an effect
		for _, e := range fail.All(err) {
			if e.Code == "build.failed" && e.Next == "" { // the remedy in the specs is that of `apply`
				e.Next = "Read `bootwright logs --name Machine/" + name + "`, remove the cause, then run the same command again."
			}
		}
		return err
	}
	k.s.done(map[string]any{"machine": name}, said, "Run `bootwright machine inspect --name "+name+"`.")
	return nil
}
