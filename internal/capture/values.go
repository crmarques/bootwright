package capture

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// fromGit compares what Git has for the values of a run with what its binding gives (CAPTURE-10). It goes before `read`,
// which looks for the version that Git has. What comes out counts only when the run answers, or was never finished.
func (l *look) fromGit(u *unit) (wrong fail.List) {
	run := l.resolved(l.files, u.Unit)
	next := *u.Run
	next.Inputs = maps.Clone(u.Run.Inputs)
	u.held = run.Held()
	for _, h := range u.held {
		if h.Err != nil {
			u.leave(Unreadable, "", "The values of the step `%s` were not compared: %s", h.Step.Name, fail.All(h.Err)[0].Error())
		}
	}
	for _, declared := range run.Addon.Inputs.Values {
		name, s, in := declared.Name, declared.Schema, run.Inputs[declared.Name]
		path, given := yamltext.Key("spec.inputs", name), in != nil && in.Path != ""
		var found []any // the values of the steps that differ from each other
		var said []string
		for _, h := range u.held {
			if value, there := h.Values[name]; there {
				value = s.Complete(value)
				if !slices.ContainsFunc(found, func(other any) bool { return reflect.DeepEqual(s.Canonical(other), s.Canonical(value)) }) {
					found = append(found, value)
				}
				said = append(said, fmt.Sprintf("%s has %s", h.File, text(value)))
			} else if given && h.Err == nil && slices.Contains(h.Step.K8s.Values, name) {
				u.leave(Gone, path, "%s has no value for it any more, and the binding gives one.", h.File)
			}
		}
		if len(found) == 0 {
			continue
		}
		if given {
			u.compared = append(u.compared, in.Path)
		}
		value, old := found[0], s.Canonical(s.Complete(run.Values[name]))
		differences := definition.Differences(path, old, s.Canonical(value))
		if len(found) == 1 && len(differences) == 0 {
			u.fits = append(u.fits, path)
			continue
		}
		wrong = append(wrong, l.hidden(Field{u.ID, path}, "", []byte(text(found)))...)
		problems := s.Check(path, value)
		_, unknown := l.known(s, value)
		switch {
		case len(found) > 1:
			u.leave(Disputed, path, "The steps do not have the same value: %s.", strings.Join(said, ", "))
		case in != nil && in.From != nil && old == nil: // the other run has no record, so nobody knows its output
		case in != nil && in.From != nil:
			u.leave(NotGiven, path, "%s, and %s gives %s.", said[0], in.From.ID(), text(old))
		case len(problems) > 0:
			u.leave(Unreadable, problems[0].Path, "%s, which is no value for this input: %s.", said[0], problems[0].Message)
		case len(unknown) > 0:
			u.leave(Undeclared, path, "Git has %s here, and no file declares it.", strings.Join(unknown, ", "))
		default:
			var before any
			changed := input.Input{Group: "values"}
			if in != nil {
				before, changed = run.Binding.Get(in.Path), *in
			}
			changed.Value = value
			next.Inputs[name] = &changed
			for _, d := range differences {
				u.values = append(u.values, Value{Object: u.ID, Difference: d, plain: words(s, before, value), run: u.Run, input: name, whole: s.Canonical(value)})
			}
		}
	}
	u.asked = *u.Unit
	u.asked.Run = &next
	return wrong
}

func (u *unit) leave(why, path, format string, args ...any) {
	u.left = append(u.left, Left{why, u.ID, path, fmt.Sprintf(format, args...)})
}

// counts takes what fromGit found, and compares the facts of the target, which are known since the run was read.
func (l *look) counts(u *unit) (wrong fail.List) {
	l.Values, l.Left = append(l.Values, u.values...), append(l.Left, u.left...)
	if !u.answered() {
		return nil
	}
	if u.real.Answer == "present" {
		l.fits[u.ID] = append(l.fits[u.ID], u.fits...)
	}
	l.compared[u.Object.ID()] = append(l.compared[u.Object.ID()], u.compared...)
	run := l.resolved(l.files, u.Unit)
	for _, h := range u.held {
		for _, name := range slices.Sorted(maps.Keys(h.Facts)) {
			has, real := yamltext.Text(h.Facts[name]), run.Facts[name]
			if real == nil || yamltext.Text(real) == has {
				continue
			}
			wrong = append(wrong, l.hidden(Field{u.ID, "target." + name}, h.File, []byte(has))...)
			l.leave(NotGiven, u.ID, "target."+name, "%s has %s, and %s gives %s.", h.File, has, u.Target.ID(), yamltext.Text(real))
		}
	}
	return wrong
}

// words says a new value with the words of the old one. What means the same as before stays as it was written, and a field
// does not come in when it only repeats a default: Git has every value with its defaults.
func words(s *definition.Schema, old, value any) any {
	if old != nil && reflect.DeepEqual(s.Complete(old), value) {
		return old
	}
	switch value := value.(type) {
	case map[string]any:
		was, _ := old.(map[string]any)
		said := maps.Clone(value)
		for _, name := range slices.Sorted(maps.Keys(value)) {
			before, there := was[name]
			said[name] = words(s.Inside(value, yamltext.Step{Key: name}), before, value[name])
			if one := said[name]; !there {
				if delete(said, name); !reflect.DeepEqual(s.Complete(said), value) {
					said[name] = one
				}
			}
		}
		return said
	case []any:
		was, _ := old.([]any)
		said := slices.Clone(value)
		for i, item := range value {
			inside := s.Inside(value, yamltext.Step{List: true, Index: i})
			n := slices.IndexFunc(was, func(one any) bool { return reflect.DeepEqual(inside.Complete(one), item) })
			var before any
			if n >= 0 {
				before = was[n]
			} else if i < len(was) && len(was) <= len(value) {
				before = was[i]
			}
			said[i] = words(inside, before, item)
		}
		return said
	}
	return value
}
