package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"

	"github.com/crmarques/bootwright/internal/store"
)

// logs lists the logs of the last command, or shows those of the last one that worked on a unit.
func logs(s *session) error {
	unit := ""
	if s.has("--name") {
		all, err := s.context.FindLogs("")
		if err != nil {
			return err
		}
		records, _ := s.context.Records() // a damaged one hides no log
		known := slices.Collect(maps.Keys(records))
		for _, l := range all {
			known = append(known, l.Unit)
		}
		slices.Sort(known)
		units, err := pick(s.get("--name"), slices.Compact(known))
		if err != nil {
			return err
		}
		if len(units) > 1 {
			return usage("`logs` takes one unit")
		}
		unit = units[0]
	}
	all, err := s.context.FindLogs(unit)
	if err != nil {
		return err
	}
	last, text, err := s.lastOf(all, unit)
	if err != nil {
		return err
	}
	list := rows{columns: "started command unit operation"}
	for _, l := range last {
		list.add(l.Started, l.Command, short(l.Unit), l.Operation)
	}
	s.show(map[string]any{"logs": list, "text": text}, func(w io.Writer) {
		switch {
		case len(last) == 0:
			fmt.Fprintln(w, "There is no log yet.")
		case unit != "":
			fmt.Fprint(w, text)
		default:
			list.write(w, "")
			fmt.Fprintln(w, "\nNext: Run `bootwright logs --name <unit>`.")
		}
	})
	return nil
}

// lastOf gives the logs of the last command, and the text of those of one unit. A command that only read the platform
// can take its logs away before they are read: then the command before it counts (CONTEXT-20).
func (s *session) lastOf(all []store.Log, unit string) ([]store.Log, string, error) {
	for len(all) > 0 {
		first := len(all) - 1
		for first > 0 && path.Dir(all[first-1].Name) == path.Dir(all[first].Name) {
			first--
		}
		if unit == "" {
			return all[first:], "", nil
		}
		text, err := s.read(all[first:])
		if !errors.Is(err, fs.ErrNotExist) {
			return all[first:], text, err
		}
		all = all[:first]
	}
	return nil, "", nil
}

func (s *session) read(logs []store.Log) (string, error) {
	text := ""
	for _, l := range logs {
		one, err := os.ReadFile(s.context.LogPath(l.Name))
		if err != nil {
			return "", err
		}
		text += clean(string(one))
	}
	return text, nil
}
