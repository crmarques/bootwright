package capture

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
)

// Write puts what Look found into the files as one commit, marks this commit, and lets the records take the new input as
// `known` (CAPTURE-6, CAPTURE-7). The caller has the OK of the operator, and holds the lock since before Look. When the
// state has no commit, nothing was changed. After an end at any place, the next Look and Write do what is missing.
func (f *Found) Write(ctx context.Context, w *store.Writer) (store.State, error) {
	commit, _, err := w.Input(ctx) // it also refuses what somebody edited while the question waited
	if err != nil {
		return store.State{}, err
	}
	if commit != f.Commit {
		e := fail.New("safety.no-consent", "The input has another commit now than the one that was shown.")
		e.Next = "Run `bootwright capture` again."
		return store.State{}, e
	}
	records, err := w.Records()
	if err != nil {
		return store.State{}, err
	}
	if len(f.changes) > 0 {
		// Git takes them one by one. A folder can stand now where a file was.
		changes := slices.Clone(f.changes)
		slices.SortStableFunc(changes, func(a, b git.Change) int { return last(!a.Remove) - last(!b.Remove) })
		if commit, err = w.Commit(ctx, commit, f.message(w.Name), changes); err != nil {
			return store.State{}, err
		}
	}
	state, err := w.MarkCapture(ctx, commit, f.digests)
	if err != nil {
		return store.State{Commit: commit}, err
	}
	// The next Look sees when one of these is missing. So they go last, and nothing stays behind unseen.
	units := slices.Clone(f.units)
	seen := func(u *unit) bool { return u.branch != nil || u.record.Known.Digest != f.digests[u.ID] }
	slices.SortStableFunc(units, func(a, b *unit) int { return last(seen(a)) - last(seen(b)) })
	for _, u := range units {
		r := records[u.ID]
		if u.branch != nil {
			// COPIES-9. When the copies are damaged, Look has said so, and nothing else needs them while there is a record.
			if err := w.InputHas(ctx, u.Object.Name, u.branch.Commit); err != nil && u.branch.isNew {
				return state, err
			}
		}
		if u.branch != nil && !u.branch.isNew { // GIT-91
			outputs := map[string]any{}
			maps.Copy(outputs, r.Outputs)
			if all, _ := outputs["commits"].([]any); !slices.Contains(build.Pushed(r), u.branch.Commit) {
				outputs["commits"] = append(slices.Clone(all), u.branch.Commit)
			}
			if outputs["commit"] != nil { // the server can have come back older than the last push, and is right (COPIES-7)
				outputs["commit"] = u.branch.Commit
			}
			r.Outputs = outputs
		}
		if u.answered() && !u.moved {
			r.Known, r.Needs, r.Uses = store.Source{Commit: commit, Digest: f.digests[u.ID]}, u.Needs, uses(r, u.Unit, records)
			if u.Run != nil && len(r.Facts)+len(u.gives) > 0 { // those of any other unit came from its calls, and stay
				r.Facts = u.gives
			}
		}
		if !reflect.DeepEqual(r, records[u.ID]) {
			if err := w.Put(r); err != nil {
				return state, err
			}
		}
	}
	return state, nil
}

// uses gives what a unit uses with other needs. It stands with a need that is new to it, so it uses the one of now, or none
// when nobody has built that yet. For every other one it still says which one that was (BUILD-21). A group stays as it was too:
// only `apply` connects the unit with the one of now, and gives a new member the Secrets of a workload (GROUPS-6).
func uses(r store.Record, u *plan.Unit, records map[string]store.Record) map[string]string {
	if len(u.Needs) == 0 {
		return nil // as it was read, so that nothing is written for it
	}
	all := map[string]string{}
	for name, was := range r.Uses {
		if strings.HasPrefix(name, "ClusterGroup/") {
			all[name] = was
		}
	}
	for _, need := range u.Needs {
		made, known := r.Uses[need]
		if !known && u.Run != nil && slices.ContainsFunc(u.Run.Target.StandsFor(), func(member *input.Object) bool { return member.ID() == need }) {
			continue
		}
		if all[need] = made; !known {
			all[need] = records[need].Made
		}
	}
	return all
}

func last(is bool) int {
	if is {
		return 1
	}
	return 0
}

// message names what changed, so that the history of the input can be read without the tags.
func (f *Found) message(context string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Capture the platform of %s\n\nThese values were read back. Nothing was built from them.\n\n", context)
	for _, v := range f.Values {
		fmt.Fprintf(&b, "%s %s\n", v.Object, v.Path)
	}
	for _, one := range f.Branches {
		fmt.Fprintf(&b, "%s, commit %s\n", one.Repository, one.Commit)
	}
	return b.String()
}
