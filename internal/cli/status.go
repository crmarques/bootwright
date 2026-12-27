package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// soon is how long before its end a login or a certificate is shown (CONTEXT-19).
const soon = 60 * 24 * time.Hour

// status reads only the records, the keyring and the commit. A part that cannot be read does not hide the others.
func status(s *session) error {
	c := s.context
	running, _ := c.Running()
	records, recordsErr := c.Records()
	commit, headErr := c.Head(s.ctx)
	states, statesErr := c.States(s.ctx)
	ring, ringErr := c.Keyring()

	done, state := 0, "draft"
	open, connect, handedOver := rows{columns: "unit state reason"}, rows{columns: "unit reason"}, []string{}
	begun, first := []string{}, map[bool]string{} // what `destroy` has begun with, and what comes before it, or before `apply`, after a failure
	for _, name := range slices.Sorted(maps.Keys(records)) {
		r := records[name]
		if !r.HandedOver.IsZero() {
			handedOver = append(handedOver, short(name))
		}
		shown := r.State
		if r.Destroying { // DESTROY-89
			shown, begun = "removing", append(begun, name)
		}
		switch {
		case r.State == store.Done:
			done++
		case r.State == store.Failed && r.Error != nil:
			first[r.Destroying] = cmp.Or(first[r.Destroying], "`bootwright logs --name "+short(name)+"`, remove the cause, then run ")
			open.add(short(name), shown, fmt.Sprintf("%s (%s)", r.Error.Message, r.Error.Code))
		case running != "":
			open.add(short(name), shown, "`bootwright "+running+"` works now")
		case r.Destroying:
			open.add(short(name), shown, "`destroy` ended before the result")
		default:
			open.add(short(name), shown, "the command ended before the result; the next `apply` starts it again")
		}
	}
	var inputErr error
	of := func(commit string) int {
		return slices.IndexFunc(states, func(used store.State) bool { return used.Commit == commit })
	}
	at := of(commit)
	if at < 0 && len(states) > 0 && commit != "" { // later commits can have changed other files only
		var changed string
		changed, inputErr = c.LastChange(s.ctx, commit)
		at = of(changed)
	}
	var declared []string
	if at >= 0 {
		state = states[at].Name
		declared, inputErr = s.declaredUnits(states[at].Commit)
		for _, unit := range declared {
			if _, known := records[unit]; !known && recordsErr == nil {
				open.add(short(unit), "new", "it is not built")
			}
		}
	}
	again := plan.Connects(build.Known(records))
	for _, unit := range slices.Sorted(maps.Keys(again)) {
		if at >= 0 && inputErr == nil && !slices.Contains(declared, unit) {
			continue // `apply` leaves alone what is not in the input any more
		}
		reason := "it gets connected to " + strings.Join(shortNames(again[unit]), ", ") + " again"
		if e := records[unit].Error; e != nil {
			first[false] = cmp.Or(first[false], "`bootwright logs --name "+short(unit)+"`, remove the cause, then run ")
			reason += fmt.Sprintf(". The last try: %s (%s)", e.Message, e.Code)
		}
		connect.add(short(unit), reason)
	}
	note := c.ExportNote()
	if note != nil && ringErr == nil && recordsErr == nil {
		s.notes = append(s.notes, note)
	}
	next := nothingLeft
	switch {
	case running != "":
		next = "Run `bootwright logs`. It shows what works now."
	case len(begun) > 0:
		next = "Run " + first[true] + "`bootwright destroy --name " + strings.Join(shortNames(plan.Unfinished(build.Known(records), begun, s.former())), ",") + "` to go on with the removal, or `bootwright apply` to build what the input files declare."
	case first[false] != "":
		next = "Run " + first[false] + "`bootwright apply`."
	case len(open.list) > 0 || len(connect.list) > 0 || state == "draft" || state == store.Incomplete:
		next = "Run `bootwright plan`, then `bootwright apply`."
	case note != nil:
		next = "Run `bootwright export --to <file>`."
	}
	ends := endings(ring, time.Now().Add(soon))
	result := map[string]any{"context": c.Name, "repository": c.Repository, "commit": commit, "state": state, "running": running,
		"done": done, "open": open, "connects": connect, "handedOver": handedOver, "ends": ends, "next": next}
	showCopies, copiesErr := s.showCopies(records, result)
	s.show(result, func(w io.Writer) {
		fmt.Fprintf(w, "Context %s\nInput repository %s, commit %.12s (%s)\nUnits: %d done, %d not done.\n",
			c.Name, c.Repository, cmp.Or(commit, "none"), state, done, len(open.list))
		open.write(w, "Not done:")
		connect.write(w, "Done, but something that they use is not the same any more:")
		if len(handedOver) > 0 {
			fmt.Fprintf(w, "\nGit owns: %s\n", strings.Join(handedOver, ", "))
		}
		showCopies(w)
		ends.write(w, "These logins and certificates end soon:")
		fmt.Fprintf(w, "\nNext: %s\n", next)
	})
	return errors.Join(recordsErr, headErr, statesErr, ringErr, inputErr, copiesErr)
}

// declaredUnits names the units of a commit that was used. Its state does not say what `destroy` removed since then.
func (s *session) declaredUnits(commit string) ([]string, error) {
	model, err := s.former()(commit)
	if err != nil {
		return nil, err
	}
	return unitNames(model)
}

// endings lists the values that end before a time, or all that end.
func endings(ring keyring.Ring, before time.Time) rows {
	ends := rows{columns: "value ends"}
	names := slices.SortedFunc(maps.Keys(ring), func(a, b string) int {
		return cmp.Or(ring[a].Expires.Compare(ring[b].Expires), cmp.Compare(a, b))
	})
	for _, name := range names {
		if at := ring[name].Expires; !at.IsZero() && (before.IsZero() || at.Before(before)) {
			ends.add(name, at)
		}
	}
	return ends
}
