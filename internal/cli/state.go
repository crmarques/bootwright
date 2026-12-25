package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

func stateList(s *session) error {
	states, err := s.context.States(s.ctx)
	if err != nil {
		return err
	}
	list := rows{columns: "number state commit time"}
	for _, state := range states {
		list.add(state.Number, state.Name, state.Commit, state.Time)
	}
	s.show(list, func(w io.Writer) {
		if len(states) == 0 {
			fmt.Fprintln(w, "No commit was used yet. `bootwright apply` marks the first one.")
		}
		list.write(w, "")
	})
	return nil
}

// stateShow also says for each unit that was not built from the commit what differs (CONTEXT-13).
func stateShow(s *session) error {
	states, err := s.context.States(s.ctx)
	if err != nil {
		return err
	}
	var numbers []string
	for _, state := range states {
		numbers = append(numbers, strconv.Itoa(state.Number))
	}
	at := slices.Index(numbers, s.get("--state"))
	if at < 0 {
		return unknown("state", s.get("--state"), numbers)
	}
	state, former := states[at], s.former()
	differs := rows{columns: "unit field built here"}
	for _, u := range state.Unbuilt {
		if u.State == "" || u.Built == "" {
			differs.add(short(u.Unit), "", "never", "")
			continue
		}
		before, now := inputOf(former, u.Built, u.Unit), inputOf(former, state.Commit, u.Unit)
		if before == nil || now == nil {
			differs.add(short(u.Unit), "", "this build of Bootwright cannot read one of the two inputs", "")
		}
		changes := input.Changes(before, now)
		for _, change := range changes {
			differs.add(short(u.Unit), change.Object+" "+change.Path, value(change.Old), value(change.New))
		}
		switch equal := before != nil && now != nil && len(changes) == 0; {
		case equal && u.State == store.Done: // only its hand-over can be missing (CONTEXT-11)
			differs.add(short(u.Unit), "", "not handed over to Git yet", "")
		case equal:
			differs.add(short(u.Unit), "", u.State, "")
		}
	}
	if err := s.onlyCaptured(states[at:], &differs); err != nil {
		return err
	}
	s.show(map[string]any{"number": state.Number, "state": state.Name, "commit": state.Commit, "time": state.Time, "differs": differs}, func(w io.Writer) {
		fmt.Fprintf(w, "State %d: %s\nCommit %s, %s\n", state.Number, state.Name, state.Commit, date(state.Time))
		if len(differs.list) == 0 {
			fmt.Fprintln(w, "Every declared unit was built from this commit, or from equal input.")
		}
		differs.write(w, "Not built from this commit:")
	})
	return nil
}

// onlyCaptured names each repository whose folder is not the one that it was built from (CAPTURE-7). The first state is
// the one that is shown, and older ones follow. What was built after it says nothing about it.
func (s *session) onlyCaptured(states []store.State, differs *rows) error {
	records, err := s.context.Records()
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(records)) {
		name, isRepository := strings.CutPrefix(id, "GitRepository/")
		built := records[id].Built.Commit
		if !isRepository || !slices.ContainsFunc(states, func(older store.State) bool { return older.Commit == built }) {
			continue
		}
		var folders [2]fs.FS
		for i, commit := range []string{built, states[0].Commit} {
			files, err := s.context.Files(s.ctx, commit)
			if err != nil {
				return err
			}
			if folders[i], err = fs.Sub(files, "gitops-repos/"+name); err != nil {
				return err
			}
		}
		changes, err := handover.Changes(folders[0], folders[1])
		if err != nil {
			return err
		}
		if len(changes) > 0 {
			differs.add(id, "gitops-repos/"+name+"/", "", fmt.Sprintf("%d files are not as it was built, for example %s", len(changes), changes[0].Path))
		}
	}
	return nil
}

// inputOf gives what a unit is built from in a commit, or nil.
func inputOf(former plan.Old, commit, id string) map[string]any {
	model, err := former(commit)
	if err != nil {
		return nil
	}
	if unit := plan.Find(model, id); unit != nil {
		return unit.Input
	}
	return nil
}

// value writes a value of the input in one line.
func value(v any) string {
	if v == nil {
		return "nothing"
	}
	text, _ := json.Marshal(v)
	return string(text)
}
