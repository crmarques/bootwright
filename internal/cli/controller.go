package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
)

func controllerInstall(s *session) error {
	set, err := s.definitions(nil)
	if err != nil {
		return err
	}
	work, err := s.Host.Prepare(s.ctx, set)
	if err != nil {
		return err
	}
	result := map[string]any{"packages": slices.Sorted(maps.Keys(work.Packages)), "folders": work.Folders}
	const next = "Run `bootwright controller check`. It also names the keys of vendors that you have to add."
	if work.Empty() {
		s.done(result, "Nothing to do.", next)
		return nil
	}
	if len(work.Packages) > 0 {
		fmt.Fprintln(s.err, "This installs packages with dnf from the repositories of this host:")
		for _, name := range slices.Sorted(maps.Keys(work.Packages)) {
			fmt.Fprintf(s.err, "  %s, for %s\n", name, strings.Join(work.Packages[name], ", "))
		}
	}
	for _, folder := range work.Folders {
		fmt.Fprintf(s.err, "This makes %s a folder that only root can open.\n", folder)
	}
	if err := s.agree(); err != nil {
		return err
	}
	s.began = true
	if err := s.Host.Install(s.ctx, work, s.Proxy); err != nil {
		return err
	}
	s.done(result, "This host has everything that Bootwright installs.", next)
	return nil
}

func controllerCheck(s *session) error {
	set, err := s.definitions(nil)
	if err != nil {
		return err
	}
	points := s.Host.Check(s.ctx, set)
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	s.show(points, func(w io.Writer) {
		for _, p := range points {
			word := "ready"
			if !p.Ready {
				word = "NOT READY"
			}
			fmt.Fprintf(w, "%-9s  %s: %s\n", word, p.Name, indent(p.Found, "           "))
			if p.Remedy != "" {
				fmt.Fprintf(w, "           what helps: %s\n", p.Remedy)
			}
		}
	})
	for _, p := range points {
		if !p.Ready {
			s.code = exitDifferent
		}
	}
	return nil
}

func controllerUninstall(s *session) error {
	folders, err := s.Host.Leftovers()
	if err != nil {
		return err
	}
	const next = "Remove the file `bootwright`, the packages and /etc/bootwright by hand, if nobody needs them. They stay."
	if len(folders) == 0 {
		s.done(map[string]any{"removed": folders}, "Nothing to do.", next)
		return nil
	}
	fmt.Fprintf(s.err, "This removes %s with everything in it.\n", strings.Join(folders, " and "))
	if err := s.agree(); err != nil {
		return err
	}
	err = s.Host.Uninstall(s.ctx)
	if s.began = fail.Code(err) == "internal"; err != nil {
		return err
	}
	s.done(map[string]any{"removed": folders}, "Removed: "+strings.Join(folders, ", ")+".", next)
	return nil
}
