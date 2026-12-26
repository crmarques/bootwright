package cli

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// secrets is what the input files and the keyring say about the values of a context.
type secrets struct {
	ring  keyring.Ring
	specs map[string]keyring.Spec // by the name of the Secret
	users map[string][]string     // by the name of the value: what names the Secret
	gives map[string]build.Gift   // by the name of the value: the unit whose product gives it
}

func (s *session) secrets() (*secrets, error) {
	model, err := s.load(os.DirFS(s.context.Repository))
	if err != nil {
		return nil, err
	}
	ring, err := s.context.Keyring()
	if err != nil {
		return nil, err
	}
	specs, err := declared(model)
	if err != nil {
		return nil, err
	}
	gives, err := build.Gives(model)
	if err != nil {
		return nil, err
	}
	found := &secrets{ring, specs, map[string][]string{}, gives}
	use := func(unit string, input map[string]any) {
		for id := range input {
			if strings.HasPrefix(id, "Secret/") {
				found.users[id] = append(found.users[id], unit)
			}
		}
	}
	for _, o := range model.Objects() {
		if o.Built() {
			use(o.ID(), model.Input(o))
		}
	}
	for _, run := range model.Runs {
		use(run.ID(), run.Input())
	}
	return found, nil
}

// declared gives how each Secret of the input is declared, by its name.
func declared(model *input.Model) (map[string]keyring.Spec, error) {
	specs := map[string]keyring.Spec{}
	for _, o := range model.Objects("Secret") {
		spec, err := keyring.ParseSpec(o.Spec)
		if err != nil {
			return nil, err
		}
		specs[o.Name] = spec
	}
	return specs, nil
}

// spec finds how a value is declared: by a Secret of the input files, or by the unit that gave it (SECRETS-117).
func (found *secrets) spec(name string) (string, keyring.Spec, error) {
	short := strings.TrimPrefix(name, "Secret/")
	if spec, declared := found.specs[short]; declared {
		return keyring.Name(short), spec, nil
	}
	if value, given := found.ring[name]; given && !strings.HasPrefix(name, "Secret/") {
		return name, keyring.Spec{Type: value.Type, Parts: slices.Sorted(maps.Keys(value.Parts))}, nil
	}
	e := fail.New("input.unknown-reference", "no input file declares the Secret %s, and no unit gave a value with this name", name)
	e.Detail = nearest(short, slices.Collect(maps.Keys(found.specs)))
	e.Next = "Declare the Secret in the input files, or correct the name."
	return "", keyring.Spec{}, e
}

// gift finds the unit of the input that gives a value (RUNBOOK-45).
func (found *secrets) gift(name string) (build.Gift, error) {
	if one, ok := found.gives[name]; ok {
		return one, nil
	}
	e := fail.New("input.unknown-reference", "no unit of the input gives a value with the name %s", name)
	e.Detail = nearest(name, slices.Collect(maps.Keys(found.gives)))
	e.Next = "Check out the commit of the runbook in the input repository."
	return build.Gift{}, e
}

// early refuses a value that a unit gives as soon as it is built: `apply` would refuse this one (SECRETS-117). It refuses
// anyway when one of somebody else is there already. Then a new one does no harm, and a page can need it.
func (found *secrets) early(name string, records map[string]store.Record) error {
	one, value := found.gives[name], found.ring[name]
	if one.Unit == "" || one.Free || records[one.Unit].State == store.Done || value.Parts != nil && value.From != one.Unit {
		return nil
	}
	e := fail.New("secrets.value-invalid", "%s gives this value, but it is not built yet", one.Unit)
	e.Object, e.Next = name, "First build "+one.Unit+". After that you can replace the value."
	return e
}

const listSecrets = "Run `bootwright secret list`. It shows what is missing."

func secretSet(s *session) error {
	parts, files := s.flags["--part"], s.flags["--from-file"]
	if len(files) > 0 && len(files) != max(len(parts), 1) || len(files) == 0 && len(parts) > 1 {
		return usage("each `--part` needs its own `--from-file`")
	}
	found, err := s.secrets()
	if err != nil {
		return err
	}
	var gift build.Gift // that a page of a runbook stores
	name, spec, err := found.spec(s.get("--name"))
	if s.has("--from-runbook") {
		name = s.get("--name")
		gift, err = found.gift(name)
		spec = gift.Spec
	}
	if err != nil {
		return err
	}
	records, err := s.writer.Records()
	if err == nil && gift.Unit == "" {
		err = found.early(name, records)
	}
	if err != nil {
		return err
	}
	users := slices.DeleteFunc(slices.Clone(found.users[name]), func(unit string) bool { return records[unit].State != store.Done })
	fmt.Fprintf(s.err, "This stores the value of %s (%s) in the context %s.\n", name, spec.Type, s.writer.Name)
	if _, exists := found.ring[name]; exists && gift.Unit == "" {
		fmt.Fprintln(s.err, "It replaces the present value.")
	}
	if len(users) > 0 {
		fmt.Fprintf(s.err, "These finished units use it. They are not changed: %s\n", strings.Join(shortNames(users), ", "))
	}
	if err := s.agree(); err != nil {
		return err
	}
	given, err := s.readParts(name, spec, parts, files)
	defer func() {
		for _, part := range given {
			clear(part)
		}
	}()
	if err != nil {
		return err
	}
	err = s.writer.ChangeKeyring(func(ring keyring.Ring) error {
		if gift.Unit != "" {
			return ring.SetFor(gift.Unit, name, spec, given)
		}
		return ring.Set(name, spec, given)
	})
	if err != nil {
		return err
	}
	s.done(map[string]any{"name": name, "users": shortNames(users)}, "The value of "+name+" is stored. Bootwright uses it at its next contact.", listSecrets)
	return nil
}

// readParts reads each part from its file, from standard input, or from the terminal (SECRETS-46). An empty name means
// the only part.
func (s *session) readParts(name string, spec keyring.Spec, parts, files []string) (map[string][]byte, error) {
	given := map[string][]byte{}
	if len(parts) == 0 {
		parts = []string{""}
		if all := (keyring.Ring{}).Missing(name, spec); len(all) > 1 && len(files) == 0 && s.hasTerminal() {
			parts = all
		}
	}
	for i, part := range parts {
		var text []byte
		var err error
		switch {
		case given[part] != nil:
			err = usage("the part %s is given twice", part)
		case len(files) > 0:
			text, err = readFile(files[i])
		case s.hasTerminal():
			text, err = s.ask(strings.TrimSpace("Value "+part)+": ", true)
		default:
			text, err = s.standardInput()
		}
		if err != nil {
			return given, err
		}
		given[part] = text
	}
	return given, nil
}

const mostBytes = 1 << 20 // of a secret value

func readFile(name string) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0) // a pipe would wait for its other end
	if err != nil {
		return nil, operatorsPath(err, name)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, usage("%s is no regular file", name)
	}
	return readAll(f, name)
}

func (s *session) standardInput() ([]byte, error) {
	return s.wait(func() ([]byte, error) { return readAll(s.In, "standard input") })
}

func readAll(f *os.File, name string) ([]byte, error) {
	text, err := io.ReadAll(io.LimitReader(f, mostBytes+1))
	switch {
	case err != nil:
		return nil, usage("%s cannot be read: %v", name, err)
	case len(text) > mostBytes:
		return nil, usage("%s has more than 1 MiB", name)
	case len(bytes.TrimSpace(text)) == 0:
		return nil, usage("%s is empty", name)
	}
	return text, nil
}

func secretGenerate(s *session) error {
	found, err := s.secrets()
	if err != nil {
		return err
	}
	only := strings.TrimPrefix(s.get("--name"), "Secret/")
	if spec, declared := found.specs[only]; only != "" && !declared {
		return unknown("Secret", only, slices.Collect(maps.Keys(found.specs)))
	} else if only != "" && spec.Generate == nil {
		return usage("Secret/%s has no `generate`: give its value with `bootwright secret set`", only)
	}
	var missing []string
	for _, name := range slices.Sorted(maps.Keys(found.specs)) {
		if spec := found.specs[name]; (only == "" || only == name) && spec.Generate != nil && len(found.ring.Missing(keyring.Name(name), spec)) > 0 {
			missing = append(missing, name)
		}
	}
	made := []string{}
	if len(missing) == 0 {
		s.done(map[string]any{"generated": made}, "Every value that has `generate` is there.", listSecrets)
		return nil
	}
	fmt.Fprintf(s.err, "This generates in the context %s: %s\n", s.writer.Name, strings.Join(missing, ", "))
	if err := s.agree(); err != nil {
		return err
	}
	err = s.writer.ChangeKeyring(func(ring keyring.Ring) (err error) {
		made, err = ring.Generate(found.specs, missing...)
		return err
	})
	if err != nil {
		return err
	}
	s.done(map[string]any{"generated": made}, "Generated: "+strings.Join(made, ", ")+".", listSecrets)
	return nil
}

func secretList(s *session) error {
	found, err := s.secrets()
	if err != nil {
		return err
	}
	list := rows{columns: "value type state from ends note"}
	for _, name := range slices.Sorted(maps.Keys(found.specs)) {
		id, spec := keyring.Name(name), found.specs[name]
		state, note := found.state(name)
		list.add(id, spec.Type, state, found.ring[id].From, found.ring[id].Expires, note)
	}
	for _, id := range slices.Sorted(maps.Keys(found.ring)) {
		name, ofSecret := strings.CutPrefix(id, "Secret/")
		if _, declared := found.specs[name]; ofSecret && declared {
			continue
		}
		state, note := "there", ""
		if ofSecret {
			state, note = "unused", "no input file declares it any more"
		}
		value := found.ring[id]
		list.add(id, value.Type, state, value.From, value.Expires, note)
	}
	s.show(list, func(w io.Writer) { list.write(w, "") })
	return nil
}

// state says how it is with the value of one declared Secret (SECRETS-119).
func (found *secrets) state(name string) (state, note string) {
	id, spec := keyring.Name(name), found.specs[name]
	missing := found.ring.Missing(id, spec)
	signs := func(other keyring.Spec) bool {
		return other.Generate != nil && (other.Generate.IssuerRef == name || slices.Contains(other.Generate.AuthorityRefs, name))
	}
	switch {
	case len(found.users[id]) == 0 && !slices.ContainsFunc(slices.Collect(maps.Values(found.specs)), signs):
		return "unused", "nothing names it"
	case len(missing) == 0:
		return "there", ""
	case found.gives[id].Unit != "":
		return "later", "given by " + found.gives[id].Unit
	case spec.Generate != nil:
		return "later", "generated by `apply`"
	}
	return "missing", "without " + strings.Join(missing, ", ")
}

func secretReveal(s *session) error {
	ring, err := s.context.Keyring()
	if err != nil {
		return err
	}
	name := s.get("--name")
	if _, there := ring[name]; !there {
		name = keyring.Name(name)
	}
	value, there := ring[name]
	if !there {
		return unknown("value", s.get("--name"), slices.Collect(maps.Keys(ring)))
	}
	parts := slices.Sorted(maps.Keys(value.Parts))
	part := s.get("--part")
	if part == "" && len(parts) > 1 {
		return usage("%s has several parts: choose one with `--part`: %s", name, strings.Join(parts, ", "))
	} else if part == "" {
		part = parts[0]
	} else if !slices.Contains(parts, part) {
		return unknown("part", part, parts)
	}
	s.out.raw(value.Parts[part])
	return nil
}
