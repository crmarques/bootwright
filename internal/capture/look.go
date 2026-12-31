package capture

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Input is the input that is compared, as store.Context.Input and input.Load gave it.
type Input struct {
	Commit string
	Files  fs.FS
	Model  *input.Model
	// Load reads and checks files with every stage that `validate` has (INPUT-14).
	Load func(fs.FS) (*input.Model, error)
}

// Found is what Look found. Its lists have a fixed order.
type Found struct {
	Commit     string    `json:"commit"`     // of the input that was compared
	Values     []Value   `json:"values"`     // Write puts these into the files
	Branches   []Branch  `json:"branches"`   // Write copies these
	Edited     []Edited  `json:"edited"`     // the records take these with Write
	Left       []Left    `json:"left"`       // the operator decides about these
	Copies     []Copy    `json:"copies"`     // the repositories whose content is that of the copy on the controller
	NoAnswer   fail.List `json:"noAnswer"`   // a note for each unit that did not answer, and for each group that stops
	NotChecked []Field   `json:"notChecked"` // nothing reads these

	units   []*unit
	records map[string]store.Record
	digests map[string]string // of every unit in the new input
	changes []git.Change
}

// Field is a field of an object.
type Field struct {
	Object string `json:"object"`
	Path   string `json:"path"`
}

// Value is a field that has another value on the platform. New is nil when an entry is gone there.
type Value struct {
	Object string `json:"object"`
	definition.Difference
	File string `json:"file"` // where Write puts it
	Line int    `json:"line"` // of the present value, or of what gets a new one
	At   string `json:"at"`   // the path in that file; it is another one for a default of the Environment

	plain    any  // New as a file has it
	document int  // in the file
	entries  int  // of the list that gets New as an entry
	null     bool // the file gets `null`, because a default would give a value

	// Of a value of a run (CAPTURE-10). Several differences can be in one input, and the file gets it as a whole.
	run      *input.Run
	input    string
	whole    any    // the input in the form that is compared
	override string // the path of the entry that gets it
	names    []any  // the targets of this entry, when it is a new one
}

// Branch is a repository whose branch goes to its folder in the input. Without files, only the context does not know yet
// that the input has it.
type Branch struct {
	Repository string   `json:"repository"`
	Commit     string   `json:"commit"`
	Files      []string `json:"files"` // with `+`, `~` or `-` in front

	isNew bool // nothing was pushed to it yet, and the first push looks at the copy
}

// Copy is where the content of a repository came from when no server gave it (COPIES-7).
type Copy struct {
	Repository string    `json:"repository"`
	Commit     string    `json:"commit"`
	Fetched    time.Time `json:"fetched"`
}

// Edited is a field that was changed in the input after the record of a unit took it. Proved says that the platform has
// this value. Else only the operator knows whether it is true.
type Edited struct {
	Unit string `json:"unit"`
	input.Change
	Proved bool `json:"proved"`
}

// Left is something that Write does not touch.
type Left struct {
	Why    string `json:"why"`
	Object string `json:"object"` // or a unit
	Path   string `json:"path,omitempty"`
	About  string `json:"about"`
}

// The reasons of Left.
const (
	Undeclared = "undeclared" // it is there, and no file declares it
	Gone       = "gone"       // it is declared, and not there
	Incomplete = "incomplete" // it is there, but not as it was built
	Disputed   = "disputed"   // several units have one value in the input, and did not all give the same real one
	NotBuilt   = "notBuilt"   // it was never finished, so there is nothing to read
	Removing   = "removing"   // `destroy` has begun with it, so nothing on the platform is compared (DESTROY-89)
	NotGiven   = "notGiven"   // Git has another value than the target or another add-on gives, and no binding can say it
	Unreadable = "unreadable" // Git has something that is no value of an add-on
)

// Differs says whether the platform and the input are not the same, for `--check`.
func (f *Found) Differs() bool {
	return f.Writes() || slices.ContainsFunc(f.Left, func(l Left) bool { return l.Why != NotBuilt && l.Why != Removing })
}

// Writes says whether Write has anything to do.
func (f *Found) Writes() bool { return len(f.Values)+len(f.Branches)+len(f.Edited) > 0 }

func (f *Found) leave(why, object, path, format string, args ...any) {
	f.Left = append(f.Left, Left{why, object, path, fmt.Sprintf(format, args...)})
}

// unit is one that is looked at.
type unit struct {
	*plan.Unit
	record store.Record
	branch *Branch // when Write takes it
	gone   bool    // the branch, although it was pushed
	copied *Copy
	real   *build.Real
	err    error
	moved  bool // Git does not own it yet, and its group has another primary now, so its record stays (CAPTURE-7)

	// Of a run, what fromGit found (CAPTURE-10).
	held     []addon.Held
	asked    plan.Unit // the unit with the values that Git has
	values   []Value
	left     []Left
	fits     []string       // the inputs that are the same, as paths of the unit
	compared []string       // the places in the binding
	gives    map[string]any // its outputs with the new input
}

func (u *unit) done() bool { return u.record.State == store.Done }

// answered says whether the real values are known. Only then the record can take the new input.
func (u *unit) answered() bool {
	return u.real != nil && (u.real.Answer == "present" || u.real.Answer == "partial")
}

// look is the work of Look.
type look struct {
	*Found
	in    Input
	model *input.Model
	built *build.Builder
	ring  keyring.Ring
	// former gives the input of an earlier commit.
	former func(ctx context.Context, commit string) (*input.Model, error)
	// resolved gives a run with its values and its folders in some files. The unit is one of the model.
	resolved func(files fs.FS, model *input.Model, unit *plan.Unit) *addon.Run
	files    fs.FS                                // the input with the content that Write takes from the branches
	users    map[string][]string                  // by object, the finished units that are built from it
	given    map[string]map[string]map[string]any // by object, path and unit, the real values
	fits     map[string][]string                  // by object, the paths whose real values are those of the input
	compared map[string][]string                  // by binding, the paths of the values that Git has too

	overrides map[*input.Object][]*input.Run // by binding, the runs whose target gets a new entry
}

// run gives a run with its values and its folders. Its unit and the model are of the same input, also after place.
func (l *look) run(u *unit) *addon.Run { return l.resolved(l.files, l.model, u.Unit) }

// Look reads the units that are done, or only some of them, and compares them with the input. It changes nothing. An
// error with the code `capture.invalid` can come with what was found, so that both are shown (CAPTURE-4, CAPTURE-5).
func Look(ctx context.Context, b *build.Builder, in Input, only []string) (*Found, error) {
	records, err := b.Context.Records()
	ring, err2 := b.Context.Keyring()
	if err := errors.Join(err, err2); err != nil {
		return nil, err
	}
	found := &Found{Commit: in.Commit, records: records, // and lists that are `[]` in JSON
		Values: []Value{}, Branches: []Branch{}, Edited: []Edited{}, Left: []Left{}, Copies: []Copy{}, NoAnswer: fail.List{}, NotChecked: []Field{}}
	l := &look{Found: found, in: in, model: in.Model, built: b, ring: ring, former: b.Former, resolved: b.Resolved}
	if err := l.choose(only); err != nil {
		return nil, err
	}
	if err := l.read(ctx); err != nil {
		return nil, err
	}
	return l.judge(ctx)
}

// choose finds the units to look at, and says which ones cannot be (CAPTURE-9).
func (l *look) choose(only []string) error {
	all, err := plan.Make(l.model, nil, nil)
	if err != nil {
		return err
	}
	l.digests, l.users = all.Digests, map[string][]string{}
	wanted := func(id string) bool { return len(only) == 0 || slices.Contains(only, id) }
	for _, u := range all.Units {
		r, known := l.records[u.ID]
		if r.State == store.Done {
			for id := range u.Input {
				l.users[id] = append(l.users[id], u.ID)
			}
		} else if wanted(u.ID) && r.Destroying {
			l.leave(Removing, u.ID, "", "`destroy` has begun with it.")
		} else if wanted(u.ID) {
			l.leave(NotBuilt, u.ID, "", "It was never finished, so there is nothing to read.")
		}
		// After a loss there is no record, and Git can have the values of a run, and a copy the content of a repository.
		if (known || u.Run != nil || u.Object.Kind.Name == "GitRepository") && wanted(u.ID) {
			l.units = append(l.units, &unit{Unit: u, record: r})
		}
	}
	for id := range l.records {
		// A cluster that others run has a record too, and is no unit.
		if all.Digests[id] == "" && plan.Object(l.model, id) == nil && wanted(id) {
			if l.records[id].Destroying {
				l.leave(Removing, id, "", "`destroy` has begun with it.")
				continue
			}
			l.leave(Undeclared, id, "", "Bootwright built it, and no file declares it any more.")
		}
	}
	return nil
}

// read asks the platform. The branches come first: what Git owns is read with the content and the values that Git has now.
func (l *look) read(ctx context.Context) error {
	branches, refused := make([][]git.Change, len(l.units)), make([]fail.List, len(l.units))
	err := parallel.Each(ctx, len(l.units), func(ctx context.Context, i int) error {
		branches[i], refused[i] = l.branch(ctx, l.units[i])
		return nil
	})
	if err != nil {
		return context.Cause(ctx)
	}
	if wrong := slices.Concat(refused...); len(wrong) > 0 {
		return invalid(wrong)
	}
	l.changes = slices.Concat(branches...)
	if l.files, err = with(l.in.Files, l.changes); err != nil {
		return err
	}
	var all []*plan.Unit
	for _, u := range l.units {
		all = append(all, u.Unit)
	}
	stopped, err := l.built.Stopped(ctx, l.in.Commit, l.files, l.model, all)
	if err != nil {
		return err
	}
	l.NoAnswer = append(l.NoAnswer, stopped...)
	l.units = slices.DeleteFunc(l.units, func(u *unit) bool { // GROUPS-11
		groups := u.Groups(l.model)
		return slices.ContainsFunc(stopped, func(e *fail.Error) bool { return groups[e.Object] != "" })
	})
	var wrong fail.List
	for _, u := range l.units {
		if u.asked = *u.Unit; u.Run != nil {
			wrong = append(wrong, l.fromGit(u)...)
		}
	}
	if len(wrong) > 0 {
		return invalid(wrong)
	}
	err = parallel.Each(ctx, len(l.units), func(ctx context.Context, i int) error {
		if u := l.units[i]; u.done() && u.err == nil {
			u.real, u.err = l.built.Read(ctx, l.in.Commit, l.files, l.model, &u.asked)
		}
		return nil
	})
	if err != nil {
		return context.Cause(ctx)
	}
	return nil
}

// branch compares the branch of a repository with its folder in the input. It refuses only content that can never go
// into the input, such as a link.
func (l *look) branch(ctx context.Context, u *unit) ([]git.Change, fail.List) {
	if u.Object.Kind.Name != "GitRepository" {
		return nil, nil
	}
	folder := "gitops-repos/" + u.Object.Name
	found, err := l.built.Branch(ctx, l.model, u.Unit)
	if fail.Code(err) == "input.invalid" {
		wrong := fail.All(err)
		for _, e := range wrong {
			e.File = folder + "/" + e.File
		}
		return nil, wrong
	}
	u.err, u.gone = cmp.Or(err, found.Silent), found.Gone
	if err != nil || found.Commit == "" {
		return nil, nil
	}
	if found.Copied != nil {
		u.copied = &Copy{u.ID, found.Commit, found.Copied.Fetched}
	}
	base, err := fs.Sub(l.in.Files, folder)
	if err != nil {
		return nil, fail.All(err)
	}
	changes, err := handover.Changes(base, found.Files)
	if err != nil {
		return nil, fail.All(err)
	}
	if len(changes) == 0 && !found.News && (found.New || slices.Contains(build.Pushed(u.record), found.Commit)) {
		return nil, nil
	}
	var wrong fail.List
	u.branch = &Branch{u.ID, found.Commit, []string{}, found.New}
	for i, c := range changes {
		sign := "~ "
		if about, err := fs.Stat(base, c.Path); err != nil || about.IsDir() {
			sign = "+ "
		} else if c.Remove {
			sign = "- "
		}
		u.branch.Files = append(u.branch.Files, sign+c.Path)
		changes[i].Path = folder + "/" + c.Path
		wrong = append(wrong, l.hidden(Field{}, changes[i].Path, c.Data)...)
	}
	return changes, wrong
}

// hidden refuses a value of the keyring where a file or the operator would get it (CAPTURE-8). It names the Secret only.
func (l *look) hidden(at Field, file string, data []byte) fail.List {
	name := l.ring.FoundIn(data)
	if name == "" {
		return nil
	}
	e := fail.New("secrets.in-git", "it holds the value of %s", name)
	e.Object, e.Path, e.File = at.Object, at.Path, file
	return fail.List{e}
}

// judge works out what the answers mean for the input.
func (l *look) judge(ctx context.Context) (*Found, error) {
	l.given, l.fits, l.compared = map[string]map[string]map[string]any{}, map[string][]string{}, map[string][]string{}
	for _, u := range l.units {
		l.answer(u)
	}
	wrong := l.compare()
	for _, u := range l.units {
		if len(u.held) > 0 && (u.answered() || !u.done()) {
			wrong = append(wrong, l.counts(u)...)
		}
	}
	if len(wrong) > 0 {
		return nil, invalid(wrong)
	}
	for _, u := range l.units {
		if err := l.edited(ctx, u); err != nil {
			return nil, err
		}
	}
	l.notChecked()
	err := l.place(ctx)
	for _, u := range l.units {
		if u.Run != nil {
			u.gives = l.run(u).Kept(u.record.Outputs)
		}
	}
	slices.SortStableFunc(l.Left, func(a, b Left) int {
		return cmp.Or(strings.Compare(a.Object, b.Object), strings.Compare(a.Path, b.Path))
	})
	return l.Found, err
}

// invalid says that nothing can be written, and why (CAPTURE-4).
func invalid(why error) error {
	e := fail.New("capture.invalid", "The platform has something that cannot go into the input, so nothing is written.")
	for _, one := range fail.All(why) {
		one := *one
		one.Line = 0 // it counts in a text that nobody sees
		e.Detail = append(append(e.Detail, one.Error()), one.Detail...)
	}
	e.Next = "Correct the platform or the input as these lines say. Or leave the unit out with `--name`."
	return e
}
