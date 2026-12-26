package capture

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"testing/fstest" // its map of files needs no test, and nothing else of the library is a changeable fs.FS

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// place puts each value where the present one comes from. Then it proves the result: it is a valid input, it has every
// real value, and it changes no finished unit that did not say so itself.
func (l *look) place(ctx context.Context) error {
	placed := []Value{}
	for _, v := range l.Values {
		if l.aim(&v) {
			placed = append(placed, v)
		}
	}
	l.Values = placed
	edits := map[string][]yamltext.Change{}
	seen, added := map[string]bool{}, map[string]int{} // a file has one object, but for Secrets (OBJECTS-4)
	for _, v := range l.Values {
		if seen[v.File+" "+v.At] {
			continue // a default that several objects have
		}
		seen[v.File+" "+v.At] = true
		c := yamltext.Change{Document: v.document, Path: v.At, Value: v.plain, Remove: v.New == nil && !v.null}
		if steps, _ := yamltext.Split(v.At); v.Old == nil && steps[len(steps)-1].Match != nil { // a new entry
			list := yamltext.Join("", steps[:len(steps)-1]...)
			c.Path = yamltext.Item(list, v.entries+added[v.File+" "+list])
			added[v.File+" "+list]++
		}
		edits[v.File] = append(edits[v.File], c)
	}
	if len(l.changes)+len(edits) == 0 {
		return nil
	}
	var refused fail.List
	for _, file := range slices.Sorted(maps.Keys(edits)) {
		data, err := fs.ReadFile(l.in.Files, file)
		if err == nil {
			data, err = yamltext.Edit(file, data, edits[file])
		}
		about, err2 := fs.Stat(l.in.Files, file)
		if err := errors.Join(err, err2); err != nil {
			refused = append(refused, fail.All(err)...)
			continue
		}
		l.changes = append(l.changes, git.Change{Path: file, Data: data, Executable: about.Mode()&0o100 != 0})
	}
	if err := refused.Err(); err != nil {
		return invalid(err)
	}
	files, err := with(l.in.Files, l.changes)
	if err != nil {
		return err
	}
	model, err := l.in.Load(files)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return invalid(err)
	}
	after, err := plan.Make(model, nil, nil)
	if err != nil {
		return invalid(err)
	}
	before := l.digests
	l.digests = after.Digests
	for _, u := range after.Units { // a member that came is a new need, and one that went is none any more (CAPTURE-7)
		if i := slices.IndexFunc(l.units, func(one *unit) bool { return one.ID == u.ID }); i >= 0 {
			l.units[i].Needs = u.Needs
		}
	}
	return l.prove(model, before)
}

// aim finds the place of a value (CAPTURE-3). It gives false when there is none, and says so.
func (l *look) aim(v *Value) bool {
	o := plan.Object(l.model, v.Object)
	at, own := o.Origin(v.Path), o.Origin("metadata.name")
	steps, _ := yamltext.Split(v.Path)
	switch inList := slices.ContainsFunc(steps, func(s yamltext.Step) bool { return s.List }); {
	case at.Source == definition.FromDefinition && v.New == nil:
		l.leave(Gone, v.Object, v.Path, "The platform has no value for it, and without one the input means %s.", text(v.Old))
		return false
	case at.Source == definition.FromDefinition:
		at.File, at.Document, at.Line = own.File, own.Document, own.Line
	case at.Source == definition.FromDefaults && !l.agreed(o, v, at) && inList:
		l.leave(Disputed, v.Object, v.Path, "It is %s. The list comes from `%s` of the Environment, and others use it too.", text(v.New), at.Path)
		return false
	case at.Source == definition.FromDefaults && !l.agreed(o, v, at):
		at = input.Origin{File: own.File, Document: own.Document, Path: v.Path, Line: own.Line}
		v.null = v.New == nil // it says that the default does not count here (ENVIRONMENT-23)
	}
	v.File, v.Line, v.At, v.document = at.File, at.Line, at.Path, at.Document
	if v.Old == nil {
		entries, _ := o.Get(yamltext.Join("", steps[:len(steps)-1]...)).([]any)
		v.entries = len(entries)
	}
	return true
}

// agreed says whether every object that has a value from one place of the defaults has the same real value now.
func (l *look) agreed(o *input.Object, v *Value, at input.Origin) bool {
	for _, other := range l.model.Objects(o.Kind.Name) {
		from := other.Origin(v.Path)
		if from.Source == definition.FromDefaults && from.Path == at.Path && !slices.ContainsFunc(l.Values, func(have Value) bool {
			return have.Object == other.ID() && have.Path == v.Path && reflect.DeepEqual(have.New, v.New)
		}) {
			return false
		}
	}
	return true
}

// prove looks at the new input as `apply` will do.
func (l *look) prove(model *input.Model, before map[string]string) error {
	var wrong fail.List
	refuse := func(id, path, format string, args ...any) {
		e := fail.New("capture.invalid", format, args...)
		e.Object, e.Path = id, path
		wrong = append(wrong, e)
	}
	for _, v := range l.Values {
		o := plan.Object(model, v.Object)
		if v.New == nil && o.Get(v.Path) != nil || v.New != nil && len(o.Differences(v.Path, v.plain)) > 0 {
			refuse(v.Object, v.Path, "the files cannot say that it is %s", text(v.New))
		}
	}
	answered := map[string]bool{}
	for _, u := range l.units {
		answered[u.ID] = u.answered()
	}
	all := maps.Clone(before)
	maps.Copy(all, l.digests)
	for id := range all {
		if before[id] != l.digests[id] && !answered[id] && (l.records[id].State == store.Done || before[id] == "" || l.digests[id] == "") {
			refuse(id, "", "its input would change too, and nothing says that this is true")
		}
	}
	if len(wrong) > 0 {
		return invalid(wrong.Err())
	}
	return nil
}

// with gives the files with some changes.
func with(files fs.FS, changes []git.Change) (fs.FS, error) {
	if len(changes) == 0 {
		return files, nil
	}
	all := fstest.MapFS{}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		about, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(files, name)
		all[name] = &fstest.MapFile{Data: data, Mode: about.Mode()}
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		mode := fs.FileMode(0o644)
		if c.Executable {
			mode = 0o755
		}
		if all[c.Path] = (&fstest.MapFile{Data: c.Data, Mode: mode}); c.Remove {
			delete(all, c.Path)
		}
	}
	return all, nil
}
