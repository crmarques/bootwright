package capture

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// answer sorts a unit into the lists of specs/lifecycle/capture.md, and collects its values.
func (l *look) answer(u *unit) {
	if u.branch != nil {
		l.Branches = append(l.Branches, *u.branch)
	}
	if u.copied != nil {
		l.Copies = append(l.Copies, *u.copied)
	}
	if u.gone {
		about := "The branch is not there any more."
		if u.copied != nil {
			about += " The copy takes its place, and the next push brings it back. When no run has to be built, run `bootwright forget --name " + u.ID + "`, then `bootwright apply`."
		}
		l.leave(Gone, u.ID, "spec.branch", "%s", about)
	}
	why, answer := u.err, "unknown"
	if u.real != nil {
		if answer = u.real.Answer; u.real.Reason != nil {
			why = u.real.Reason
		}
	}
	about := ""
	if all := fail.All(why); len(all) > 0 {
		about = all[0].Message
	}
	switch {
	case u.err == nil && u.real == nil: // it was not asked
	case fail.Code(u.err) == "git.behind": // nobody knows which one is right, the branch or the copy
		e := *fail.All(u.err)[0]
		e.Object = u.ID
		l.NoAnswer = append(l.NoAnswer, &e)
	case answer == "unknown":
		l.NoAnswer = append(l.NoAnswer, l.silent(u, why, about))
	case answer == "absent":
		l.leave(Gone, u.ID, "", "It is declared, and it is not there any more.")
	case answer == "foreign":
		l.leave(Gone, u.ID, "", "Something else stands in its place. %s", about)
	case answer == "partial":
		l.leave(Incomplete, u.ID, "", "%s", about)
	}
	if !u.answered() {
		return
	}
	for _, v := range u.real.Values {
		id, path := v.Object.ID(), normal(v.Path)
		if l.given[id] == nil {
			l.given[id] = map[string]map[string]any{}
		}
		if l.given[id][path] == nil {
			l.given[id][path] = map[string]any{}
		}
		l.given[id][path][u.ID] = v.Value
	}
}

// silent gives the note about a unit that did not answer. A login that was changed on the platform looks the same for
// some products, so the note names the values that the operator gave for it (CAPTURE-8).
func (l *look) silent(u *unit, why error, about string) *fail.Error {
	e := fail.New("capture.no-answer", "It did not answer, so its fields stay as they are. %s", about)
	e.Object, e.Next = u.ID, "Bring it back, and run `bootwright capture` again."
	for _, one := range fail.All(why) {
		e.Detail = append(e.Detail, one.Detail...)
	}
	var logins []string
	for _, v := range u.Secrets {
		if v.From == "" && v.Secret.Get("spec.generate") == nil {
			logins = append(logins, v.Secret.Name)
		}
	}
	if len(logins) > 0 {
		e.Next += " When a login was changed there, first run `bootwright secret set --name <name>`. It uses: " + strings.Join(logins, ", ") + "."
	}
	return e
}

// compare finds the fields whose real value goes into the input (CAPTURE-2). It refuses a value of the keyring.
func (l *look) compare() (wrong fail.List) {
	for _, id := range slices.Sorted(maps.Keys(l.given)) {
		o := plan.Object(l.model, id)
		for _, path := range slices.Sorted(maps.Keys(l.given[id])) {
			values := l.given[id][path]
			first := values[slices.Min(slices.Collect(maps.Keys(values)))]
			agree := !slices.ContainsFunc(l.users[id], func(unit string) bool { _, ok := values[unit]; return !ok })
			fits := true
			for _, value := range values {
				differences := o.Differences(path, value)
				fits = fits && len(differences) == 0 && value != nil // no value is not what `create` sets either (CALLS-4)
				agree = agree && reflect.DeepEqual(differences, o.Differences(path, first))
			}
			if fits {
				l.fits[id] = append(l.fits[id], path)
				continue
			}
			wrong = append(wrong, l.hidden(Field{id, path}, "", []byte(text(values)))...)
			switch {
			case !agree:
				l.leave(Disputed, id, path, "It changes only when all its users have the same new value: %s. They gave %s.", strings.Join(l.users[id], ", "), text(values))
			case first == nil:
				l.leave(Gone, id, path, "The platform has no value for it, and Bootwright would build one.")
			default:
				l.take(o, path, first)
			}
		}
	}
	return wrong
}

// take keeps the differences of one field. An entry that names something that no file declares is left to the operator.
func (l *look) take(o *input.Object, path string, real any) {
	real, unknown := l.known(schemaAt(o, path), real)
	for _, name := range unknown {
		l.leave(Undeclared, o.ID(), path, "The platform has %s here, and no file declares it.", name)
	}
	if real == nil {
		return
	}
	base, _ := yamltext.Split(path)
	for _, d := range o.Differences(path, real) {
		v := Value{Object: o.ID(), Difference: d}
		if d.New != nil {
			steps, _ := yamltext.Split(d.Path)
			v.plain, _ = yamltext.Lookup(real, yamltext.Join("", steps[len(base):]...))
		}
		l.Values = append(l.Values, v)
	}
}

func schemaAt(o *input.Object, path string) *definition.Schema {
	var implementations []*definition.Implementation
	for _, service := range o.Kind.ServedBy {
		implementations = append(implementations, o.Implementation(service.Interface))
	}
	schema := o.Kind.SchemaFor(implementations...)
	var value any = o.Spec
	steps, _ := yamltext.Split(path)
	for _, step := range steps[1:] {
		schema = schema.Inside(value, step)
		value, _ = yamltext.Lookup(value, yamltext.Join("", step))
	}
	return schema
}

// known takes the entries out of a real value that name an object that is not declared, and gives these names. When it
// is no list of members that can go one by one, nothing of the value stays.
func (l *look) known(schema *definition.Schema, real any) (any, []string) {
	keyed := false
	out := map[int]bool{} // the entries that go
	var unknown []string
	schema.Walk("", real, func(at definition.Spot) {
		keyed = keyed || at.Path == "" && at.Schema.Key != nil
		kind, name := at.Schema.Ref, fmt.Sprint(at.Value)
		if kind == ".kind" {
			kind, _ = at.Beside["kind"].(string)
		}
		if kind == "" || at.Value == nil || l.model.Object(kind, name) != nil {
			return
		}
		if inside, _ := yamltext.Split(at.Path); len(inside) > 0 && inside[0].List {
			out[inside[0].Index] = true
		}
		if id := kind + "/" + name; !slices.Contains(unknown, id) {
			unknown = append(unknown, id)
		}
	})
	if len(unknown) == 0 {
		return real, nil
	}
	if !keyed {
		return nil, unknown
	}
	items, _ := real.([]any)
	kept := []any{}
	for i, item := range items {
		if !out[i] {
			kept = append(kept, item)
		}
	}
	return kept, unknown
}

// edited says what the record of a unit does not know yet of the present input. This happens when the operator corrects
// the files by hand, and when a `capture` ended between its commit and its last record.
func (l *look) edited(ctx context.Context, u *unit) error {
	if !u.answered() || u.record.Known.Digest == u.Digest {
		return nil
	}
	recorded := map[string]any{} // all of it is shown when this build cannot read the former input
	if former, err := l.former(ctx, u.record.Known.Commit); ctx.Err() != nil {
		return context.Cause(ctx)
	} else if err == nil {
		if before := plan.Find(former, u.ID); before != nil {
			recorded = before.Input
		}
	}
	for _, c := range input.Changes(recorded, u.Input) {
		written := func(v Value) bool { return v.Object == c.Object && covers([]string{normal(v.Path)}, c.Path) != none }
		if !slices.ContainsFunc(l.Values, written) {
			l.Edited = append(l.Edited, Edited{u.ID, c, proved(l.fits[c.Object], c.Path, c.New)})
		}
	}
	return nil
}

// proved says whether the platform has a new value, also when it has several fields that were read one by one.
func proved(read []string, path string, value any) bool {
	fields, isMap := value.(map[string]any)
	if covered := covers(read, path); covered != part || !isMap {
		return covered == whole
	}
	for name, one := range fields {
		if !proved(read, below(path, name), one) {
			return false
		}
	}
	return true
}

// notChecked lists the declared fields of the units that answered and that nothing read (CAPTURE-2).
func (l *look) notChecked() {
	seen := map[string]bool{}
	for _, u := range l.units {
		if !u.answered() {
			continue
		}
		for _, id := range append(slices.Collect(maps.Keys(u.Input)), u.Object.ID()) {
			if o := plan.Object(l.model, id); o != nil && o.Kind.Name != "Secret" && !seen[id] {
				seen[id] = true
				l.unread(o, slices.Concat(slices.Collect(maps.Keys(l.given[id])), l.compared[id]), "spec", o.Canonical())
			}
		}
	}
	slices.SortStableFunc(l.NotChecked, func(a, b Field) int { return strings.Compare(a.Object, b.Object) })
}

func (l *look) unread(o *input.Object, read []string, path string, value any) {
	fields, isMap := value.(map[string]any)
	switch covered := covers(read, path); {
	case covered == whole || o.Origin(path).Source == definition.FromDefinition:
	case covered == none || !isMap:
		l.NotChecked = append(l.NotChecked, Field{o.ID(), path})
	default:
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			l.unread(o, read, below(path, name), fields[name])
		}
	}
}

// below gives the path of a field, or of an entry of a list with a key.
func below(path, name string) string {
	if strings.HasPrefix(name, "[") {
		return path + name
	}
	return yamltext.Key(path, name)
}

// How much of a value was read.
const (
	none = iota
	part
	whole
)

func covers(read []string, path string) int {
	path = normal(path)
	inside := func(path, above string) bool {
		rest, ok := strings.CutPrefix(path, above)
		return ok && (rest == "" || rest[0] == '.' || rest[0] == '[')
	}
	found := none
	for _, at := range read {
		if inside(path, at) {
			return whole
		}
		if inside(at, path) {
			found = part
		}
	}
	return found
}

// normal gives a path in one form, however its implementation wrote it.
func normal(path string) string {
	steps, err := yamltext.Split(path)
	if err != nil {
		return path
	}
	return yamltext.Join("", steps...)
}

func text(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}
