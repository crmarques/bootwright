package yamltext

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Step is one part of a path: a key of a map, or an entry of a list by its index or by the fields that identify it.
type Step struct {
	Key   string
	Index int
	Match []Match // when set, Index has no meaning
	List  bool    // an entry of a list
}

// Match is one identifying field of a list entry with its value as text.
type Match struct{ Field, Value string }

var word = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// Key gives the path of a key below path. An empty path is the document itself.
func Key(path, name string) string {
	switch {
	case !word.MatchString(name):
		return path + "[" + strconv.Quote(name) + "]"
	case path == "":
		return name
	}
	return path + "." + name
}

// Item gives the path of a list entry by its position.
func Item(path string, index int) string { return path + "[" + strconv.Itoa(index) + "]" }

// Entry gives the path of a list entry by the fields that identify it.
func Entry(path string, match ...Match) string {
	parts := make([]string, len(match))
	for i, m := range match {
		value := m.Value
		if value == "" || strings.ContainsAny(value, `",]`) {
			value = strconv.Quote(value)
		}
		parts[i] = m.Field + "=" + value
	}
	return path + "[" + strings.Join(parts, ",") + "]"
}

// Join gives the path of the steps below path.
func Join(path string, steps ...Step) string {
	for _, s := range steps {
		switch {
		case s.Match != nil:
			path = Entry(path, s.Match...)
		case s.List:
			path = Item(path, s.Index)
		default:
			path = Key(path, s.Key)
		}
	}
	return path
}

// Split gives the steps of a path.
func Split(path string) ([]Step, error) {
	var steps []Step
	wrong := func() ([]Step, error) { return nil, fmt.Errorf("%q is no path of a field", path) }
	for rest := path; rest != ""; {
		if rest[0] == '[' {
			step, after, ok := bracket(rest[1:])
			if !ok {
				return wrong()
			}
			steps, rest = append(steps, step), after
			continue
		}
		if len(steps) > 0 {
			if rest[0] != '.' {
				return wrong()
			}
			rest = rest[1:]
		}
		end := strings.IndexAny(rest, ".[")
		if end < 0 {
			end = len(rest)
		}
		if !word.MatchString(rest[:end]) {
			return wrong()
		}
		steps, rest = append(steps, Step{Key: rest[:end]}), rest[end:]
	}
	return steps, nil
}

// bracket reads the part of a path after `[`, up to and with `]`.
func bracket(rest string) (Step, string, bool) {
	if strings.HasPrefix(rest, `"`) {
		name, after, ok := quoted(rest)
		return Step{Key: name}, strings.TrimPrefix(after, "]"), ok && strings.HasPrefix(after, "]")
	}
	if digits, after, ok := strings.Cut(rest, "]"); ok {
		if index, err := strconv.Atoi(digits); err == nil && index >= 0 {
			return Step{List: true, Index: index}, after, true
		}
	}
	step := Step{List: true}
	for {
		field, after, ok := strings.Cut(rest, "=")
		if !ok || !word.MatchString(field) {
			return Step{}, "", false
		}
		m := Match{Field: field}
		if strings.HasPrefix(after, `"`) {
			if m.Value, after, ok = quoted(after); !ok {
				return Step{}, "", false
			}
		} else {
			end := strings.IndexAny(after, ",]")
			if end < 0 {
				return Step{}, "", false
			}
			m.Value, after = after[:end], after[end:]
		}
		step.Match = append(step.Match, m)
		if after, ok = strings.CutPrefix(after, ","); ok {
			rest = after
			continue
		}
		after, ok = strings.CutPrefix(after, "]")
		return step, after, ok
	}
}

func quoted(text string) (string, string, bool) {
	prefix, err := strconv.QuotedPrefix(text)
	if err != nil {
		return "", "", false
	}
	value, err := strconv.Unquote(prefix)
	return value, text[len(prefix):], err == nil
}

// Lookup gives the value at a path below plain values, and whether something stands there.
func Lookup(value any, path string) (any, bool) {
	steps, err := Split(path)
	if err != nil {
		return nil, false
	}
	for _, s := range steps {
		if !s.List {
			fields, ok := value.(map[string]any)
			if !ok {
				return nil, false
			}
			if value, ok = fields[s.Key]; !ok {
				return nil, false
			}
			continue
		}
		items, _ := value.([]any)
		if s.Match != nil {
			s.Index = -1
			for i, item := range items {
				if s.matches(func(field string) (any, bool) { return Lookup(item, field) }) {
					s.Index = i
					break
				}
			}
		}
		if s.Index < 0 || s.Index >= len(items) {
			return nil, false
		}
		value = items[s.Index]
	}
	return value, true
}

func (s Step) matches(field func(string) (any, bool)) bool {
	for _, m := range s.Match {
		value, ok := field(m.Field)
		if !ok || Text(value) != m.Value {
			return false
		}
	}
	return true
}

// Text gives a scalar as it stands in a path or a message.
func Text(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprint(value)
}
