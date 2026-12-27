package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

func contextInit(s *session) error {
	name := s.get("--name")
	repository, err := filepath.Abs(s.get("--repository"))
	if err != nil {
		return err
	}
	fmt.Fprintf(s.err, "This makes the context %s for the input repository %s.\n", name, repository)
	if err := s.agree(); err != nil {
		return err
	}
	c, err := s.store().Init(s.ctx, name, repository)
	if err != nil {
		return err
	}
	s.done(map[string]any{"context": c.Name, "repository": c.Repository},
		fmt.Sprintf("The context %s is made.", c.Name), "Run `bootwright context use --name "+c.Name+"`.")
	return nil
}

func contextList(s *session) error {
	entries, err := s.store().List()
	if err != nil {
		return err
	}
	list := rows{columns: "context chosen id repository problem"}
	for _, entry := range entries {
		chosen, problem := "", ""
		if entry.Current {
			chosen = "yes"
		}
		if entry.Err != nil {
			problem = findings(entry.Err)[0].Message
		}
		list.add(entry.Context.Name, chosen, entry.Context.ID, entry.Context.Repository, problem)
	}
	s.show(list, func(w io.Writer) {
		if len(entries) == 0 {
			fmt.Fprintln(w, "There is no context. For a new platform, `bootwright context init` makes one. For a platform of another controller, use `bootwright import`.")
		}
		list.write(w, "")
	})
	return nil
}

func contextUse(s *session) error {
	c, err := s.store().Open(s.get("--name"))
	if err != nil {
		return err
	}
	fmt.Fprintf(s.err, "This makes %s the context of your next commands.\n", c.Name)
	if err := s.agree(); err != nil {
		return err
	}
	if err := s.store().Use(c.Name); err != nil {
		return err
	}
	s.done(map[string]any{"context": c.Name}, "Your next commands use the context "+c.Name+".", "Run `bootwright status`.")
	return nil
}

func contextDelete(s *session) error {
	name, abandon := s.get("--name"), s.has("--abandon")
	id := ""
	var units []string
	c, err := s.store().Open(name)
	if err == nil {
		var records map[string]store.Record
		records, err = c.Records()
		id, units = c.ID, slices.Sorted(maps.Keys(records))
	}
	if err != nil && (!abandon || fail.Code(err) != "context.damaged") {
		return err
	}
	if len(units) > 0 && !abandon {
		e := fail.New("context.in-use", "things that the context %s made still stand", name)
		e.Detail = shortNames(units)
		e.Next = fmt.Sprintf("When the platform goes on, run `bootwright export --context %[1]s --to <file>`, then this command with `--abandon`: it removes nothing from the platform. "+
			"Run `bootwright destroy --all --context %[1]s` only when nobody needs the platform.", name)
		return e
	}
	lost := []string{"the context " + name + " with its records, logs and secret values"}
	if err != nil {
		lost = append(lost, "whatever its damaged records name")
	}
	for _, unit := range shortNames(units) {
		lost = append(lost, "the ownership of "+unit+", which stays as it is")
	}
	if c != nil {
		lost = append(lost, s.lostCopies(c)...)
	}
	if err := s.allowLoss(name, lost); err != nil {
		return err
	}
	s.changed = name
	if err := s.store().Delete(s.ctx, name, id, units, abandon); err != nil {
		return err
	}
	_ = os.RemoveAll(s.Host.Private(name)) // no later command of this context does it
	s.done(map[string]any{"context": name}, "The context "+name+" is deleted.", nothingLeft)
	return nil
}

func export(s *session) error {
	passphrase, err := s.passphrase(true)
	if err != nil {
		return err
	}
	defer clear(passphrase)
	name := s.writer.Name
	file, err := filepath.Abs(s.get("--to"))
	if err != nil {
		return err
	}
	if err := s.writer.Export(s.ctx, file, passphrase); err != nil {
		if _, missing := os.Lstat(file); missing == nil && fail.Code(err) == "internal" && !errors.Is(err, fs.ErrExist) {
			s.began = true
			return fmt.Errorf("%s is there, but the context could not remember this export: %w", file, err)
		}
		return operatorsPath(err, file)
	}
	s.done(map[string]any{"context": name, "file": file}, fmt.Sprintf("The context %s is in %s, and the file was read back.", name, file),
		"Store the file away from the platform, and the passphrase in another place.")
	return nil
}

func importContext(s *session) error {
	from, repository, rebuild := s.get("--from"), s.get("--repository"), s.has("--rebuild")
	number, err := s.number("--state")
	if err == nil && number > 0 && !rebuild {
		err = usage("`--state` needs `--rebuild`: without it, the import takes every state")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(s.err, "This makes a context from %s for the input repository %s.\n", from, repository)
	if rebuild {
		fmt.Fprintln(s.err, "It is a new context without records. The next `apply` builds everything on free machines.")
	} else {
		fmt.Fprintln(s.err, "It is the same context. The controller that had it before must not work on this platform any more.")
	}
	if err := s.agree(); err != nil {
		return err
	}
	passphrase, err := s.passphrase(false)
	if err != nil {
		return err
	}
	defer clear(passphrase)
	if repository, err = filepath.Abs(repository); err != nil {
		return err
	}
	var again *store.Rebuild
	left := []string{}
	if rebuild {
		again = &store.Rebuild{State: number, Declared: s.declaredValues}
	}
	_, missing := os.Lstat(repository)
	c, state, err := s.store().Import(s.ctx, from, repository, passphrase, again)
	if err != nil {
		_, still := os.Lstat(repository)
		if s.began = c != nil || missing != nil && still == nil; s.began { // it made the repository
			return err
		}
		return operatorsPath(err, repository)
	}
	s.changed = c.Name
	said := "The context " + c.Name + " is here, without any state."
	if state.Number > 0 {
		said = fmt.Sprintf("The context %s is here, with the input of state %d, commit %.12s.", c.Name, state.Number, state.Commit)
	}
	if rebuild && state.Name == store.Captured { // CONTEXT-17
		said += "\nThis state was only captured: nothing was ever built from it."
	}
	if rebuild && len(again.Left) > 0 {
		left = again.Left
		said += "\nThis input does not declare these values, so they are left out: " + strings.Join(left, ", ") + "."
	}
	s.done(map[string]any{"context": c.Name, "number": state.Number, "state": state.Name, "commit": state.Commit, "repository": c.Repository, "leftOut": left}, said,
		"Run `bootwright context use --name "+c.Name+"`, then `bootwright status`.")
	return nil
}

// declaredValues names the values that an input declares.
func (s *session) declaredValues(files fs.FS) ([]string, error) {
	model, err := s.load(files)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, o := range model.Objects("Secret") {
		names = append(names, keyring.Name(o.Name))
	}
	return names, nil
}

// passphrase reads it from the terminal, for a new one twice, or from standard input.
func (s *session) passphrase(isNew bool) ([]byte, error) {
	if !s.hasTerminal() {
		text, err := s.standardInput()
		return bytes.TrimSuffix(bytes.TrimSuffix(text, []byte("\n")), []byte("\r")), err
	}
	first, err := s.ask("Passphrase of the export: ", true)
	if err != nil || !isNew {
		return first, err
	}
	again, err := s.ask("The same passphrase again: ", true)
	if err == nil && !bytes.Equal(first, again) {
		err = usage("the two passphrases differ")
	}
	clear(again)
	return first, err
}

// operatorsPath makes a refusal of a fault with the file or folder that the operator named. Another fault is no mistake
// of the operator.
func operatorsPath(err error, named string) error {
	var path *fs.PathError
	if fail.Code(err) == "internal" && errors.As(err, &path) && (path.Path == named || filepath.Dir(path.Path) == filepath.Dir(named)) {
		return usage("%s cannot be used: %v", named, path.Err)
	}
	return err
}
