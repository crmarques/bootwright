package cli

import (
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/definition"
)

func version(s *session) error {
	s.show(map[string]string{"commit": Commit, "go": runtime.Version()}, func(w io.Writer) {
		fmt.Fprintf(w, "bootwright %s (%s)\n", Commit, runtime.Version())
	})
	return nil
}

// meaning is one row of a table "Diagnostics" in the specs.
type meaning struct{ when, remedy string }

var (
	codeRow  = regexp.MustCompile("(?m)^\\| `([a-z][a-z-]*\\.[a-z0-9-]+)` \\| (.*) \\| (.*) \\|$")
	ruleText = regexp.MustCompile(`(?m)^- \*\*([A-Z][A-Z-]*-[0-9]+)\*\* .*(\n  .*)*`)
	ruleName = regexp.MustCompile(`[A-Z][A-Z-]*-[0-9]+`)
)

// specs reads the specs of the build. They hold each code once, with its cause and what helps, and the text of each rule.
var specs = sync.OnceValues(func() (codes map[string]meaning, rules map[string]string) {
	codes, rules = map[string]meaning{}, map[string]string{}
	err := fs.WalkDir(bootwright.Files, "specs", func(name string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(name, ".md") {
			return err
		}
		text, err := fs.ReadFile(bootwright.Files, name)
		for _, m := range codeRow.FindAllStringSubmatch(string(text), -1) {
			codes[m[1]] = meaning{m[2], m[3]}
		}
		for _, m := range ruleText.FindAllStringSubmatch(string(text), -1) {
			rules[m[1]] = m[0]
		}
		return err
	})
	if err != nil {
		panic(err) // the files are a part of the program
	}
	return codes, rules
})

// remedy says what the operator does about a code, for an error that does not say it itself.
func remedy(code string) string {
	if code == "internal" {
		return "When the message names no cause that you can remove, report it as a defect of Bootwright."
	}
	codes, _ := specs()
	return codes[code].remedy
}

func explain(s *session) error {
	var text strings.Builder
	if name := s.get("--kind"); name != "" {
		set, err := s.definitions(nil)
		if err != nil {
			return err
		}
		kind := set.Kinds[name]
		if kind == nil {
			return unknown("kind", name, slices.Collect(maps.Keys(set.Kinds)))
		}
		fmt.Fprintf(&text, "%s\n%s\n", name, kind.Description)
		writeFields(&text, "spec", kind.Schema)
	} else {
		code := s.get("--code")
		codes, rules := specs()
		m, known := codes[code]
		if !known {
			return unknown("code", code, slices.Collect(maps.Keys(codes)))
		}
		fmt.Fprintf(&text, "%s\n\nWhen:       %s\nWhat helps: %s\n\n", code, m.when, m.remedy)
		for _, name := range ruleName.FindAllString(m.when, -1) {
			fmt.Fprintln(&text, rules[name])
		}
	}
	s.show(text.String(), func(w io.Writer) { io.WriteString(w, text.String()) })
	return nil
}

// writeFields shows every field below a path, each one before what is inside it.
func writeFields(w io.Writer, path string, schema *definition.Schema) {
	if schema == nil {
		return
	}
	for _, name := range schema.Names {
		p := schema.Properties[name]
		if p.Never {
			continue
		}
		about := []string{p.Type}
		if slices.Contains(schema.Required, name) {
			about = append(about, "required")
		}
		if p.Ref != "" {
			about = append(about, "the name of a "+p.Ref)
		}
		if len(p.Enum) > 0 {
			about = append(about, "one of "+strings.Trim(fmt.Sprint(p.Enum), "[]"))
		}
		if p.Default != nil {
			about = append(about, fmt.Sprintf("default: %v", p.Default))
		}
		fmt.Fprintf(w, "\n%s.%s (%s)\n  %s\n", path, name, strings.TrimPrefix(strings.Join(about, ", "), ", "), p.Description)
		writeFields(w, path+"."+name, p)
	}
	writeFields(w, path+"[]", schema.Items)
	writeFields(w, path+".<name>", schema.Additional)
}

// product is an extension or an add-on.
type product struct {
	about, readme string
	config        map[string]*definition.Schema
}

func extensions(s *session) error {
	set, err := s.definitions(nil)
	if err != nil {
		return err
	}
	all := map[string]product{}
	for name, e := range set.Extensions {
		p := product{e.Description, "", map[string]*definition.Schema{}}
		readme, err := fs.ReadFile(s.Files, "extensions/"+name+"/README.md")
		if err != nil {
			return err
		}
		p.readme = string(readme)
		for _, implementation := range e.Implementations {
			maps.Copy(p.config, implementation.Config)
		}
		all[name] = p
	}
	return s.products("extension", all)
}

// addons also knows the add-ons of the operator when `--context` names a context.
func addons(s *session) error {
	var repository fs.FS
	if s.context != nil {
		repository = os.DirFS(s.context.Repository)
	}
	set, err := s.definitions(repository)
	if err != nil {
		return err
	}
	all := map[string]product{}
	for name, a := range set.Addons {
		s.notes = append(s.notes, a.Problems...)
		readme, _ := fs.ReadFile(a.Files, "README.md") // when it is missing, a note says so
		all[name] = product{a.Description, string(readme), nil}
	}
	return s.products("add-on", all)
}

// products lists them, or shows the one of `--name`.
func (s *session) products(what string, all map[string]product) error {
	names := slices.Sorted(maps.Keys(all))
	if !s.has("--name") {
		list := rows{columns: "name description"}
		for _, name := range names {
			list.add(name, all[name].about)
		}
		s.show(list, func(w io.Writer) { list.write(w, "") })
		return nil
	}
	p, there := all[s.get("--name")]
	if !there {
		return unknown(what, s.get("--name"), names)
	}
	var text strings.Builder
	text.WriteString(p.readme)
	for _, place := range slices.Sorted(maps.Keys(p.config)) {
		writeFields(&text, place, p.config[place])
	}
	s.show(text.String(), func(w io.Writer) { io.WriteString(w, text.String()) })
	return nil
}
