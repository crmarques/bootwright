package definition

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/yamltext"
)

// Problem is one value that does not fit. Its message never holds the value.
type Problem struct{ Path, Message string }

// Check gives what does not fit in value, which stands at path. An empty list means that it fits.
func (s *Schema) Check(path string, value any) []Problem {
	c := checker{seen: map[Problem]bool{}}
	c.check(s, path, value, "")
	return c.problems
}

func (s *Schema) fits(value any) bool { return len(s.Check("", value)) == 0 }

type checker struct {
	problems []Problem
	seen     map[Problem]bool
}

// say reports a problem. The `x-message` around the failed keyword replaces what the validator would say.
func (c *checker) say(message, path, format string, args ...any) {
	p := Problem{path, message}
	if message == "" {
		p.Message = fmt.Sprintf(format, args...)
	}
	if !c.seen[p] {
		c.seen[p] = true
		c.problems = append(c.problems, p)
	}
}

func (c *checker) check(s *Schema, path string, value any, message string) {
	if s == nil {
		return
	}
	message = cmp.Or(s.Message, message)
	if s.Never {
		c.say(message, path, "this field does not belong here")
		return
	}
	if s.Type != "" && !isType(s.Type, value) {
		c.say(message, path, "%s", expected(s.Type, value))
		return
	}
	if s.Enum != nil && !slices.ContainsFunc(s.Enum, func(want any) bool { return reflect.DeepEqual(want, value) }) {
		c.say(message, path, "%s", oneOf(s.Enum, value))
		return
	}
	complete := true
	switch v := value.(type) {
	case string:
		if s.Pattern != nil && !s.Pattern.MatchString(v) {
			c.say(message, path, "the text does not have the right form (`%s`). %s", s.Pattern, s.form)
		}
	case int64:
		if s.Minimum != nil && v < *s.Minimum {
			c.say(message, path, "the number must be at least %d", *s.Minimum)
		}
		if s.Maximum != nil && v > *s.Maximum {
			c.say(message, path, "the number must be at most %d", *s.Maximum)
		}
	case []any:
		c.list(s, path, v, message)
	case map[string]any:
		complete = c.object(s, path, v, message)
	}
	if !complete { // DEFINITIONS-37: a missing field is the cause of what the rest would say
		return
	}
	for _, part := range s.AllOf {
		c.check(part, path, value, message)
	}
	c.choice(s.AnyOf, false, path, value, message)
	c.choice(s.OneOf, true, path, value, message)
	if s.If != nil {
		if s.If.fits(value) {
			c.check(s.Then, path, value, message)
		} else {
			c.check(s.Else, path, value, message)
		}
	}
}

func (c *checker) list(s *Schema, path string, items []any, message string) {
	c.count(s.MinItems, s.MaxItems, len(items), "entry", "entries", path, message)
	first := map[string]int{}
	for i, item := range items {
		at := yamltext.Item(path, i)
		c.check(s.Items, at, item, message)
		if s.UniqueItems && slices.ContainsFunc(items[:i], func(other any) bool { return reflect.DeepEqual(other, item) }) {
			c.say(message, at, "the same entry stands there twice")
		}
		if key := EntryKey(s.Key, item); key != "" {
			if other, ok := first[key]; ok {
				c.say("", at, "the entries %d and %d of the list have the same %s", other+1, i+1, names(s.Key))
			} else {
				first[key] = i
			}
		}
	}
}

// object checks the fields of a map and reports whether every required one is there.
func (c *checker) object(s *Schema, path string, value map[string]any, message string) bool {
	c.count(s.MinProperties, s.MaxProperties, len(value), "field", "fields", path, message)
	for _, name := range slices.Sorted(maps.Keys(value)) {
		at := yamltext.Key(path, name)
		if field, ok := s.Properties[name]; ok {
			c.check(field, at, value[name], message)
		} else if s.Additional != nil && s.Additional.Never {
			c.say(message, at, "%s", unknown(name, s.Names))
		} else {
			c.check(s.Additional, at, value[name], message)
		}
	}
	missing := func(names []string) (any bool) {
		for _, name := range names {
			if _, ok := value[name]; !ok {
				any = true
				c.say(message, yamltext.Key(path, name), "this field is required")
			}
		}
		return any
	}
	if missing(s.Required) {
		return false
	}
	for _, name := range slices.Sorted(maps.Keys(s.DependentRequired)) {
		if _, ok := value[name]; ok {
			missing(s.DependentRequired[name])
		}
	}
	// DEFINITIONS-27: a field that `config` needs is also missing when there is no `config`.
	for _, name := range s.Names {
		field := s.Properties[name]
		if _, ok := value[name]; ok || field == nil || !field.Config || closed(applying([]*Schema{s}, value, false, nil), name) {
			continue
		}
		c.check(field, yamltext.Key(path, name), map[string]any{}, message)
	}
	return true
}

func (c *checker) count(low, high *int64, n int, one, several, path, message string) {
	word := func(limit int64) string {
		if limit == 1 {
			return one
		}
		return several
	}
	if low != nil && int64(n) < *low {
		c.say(message, path, "at least %d %s must stand here", *low, word(*low))
	}
	if high != nil && int64(n) > *high {
		c.say(message, path, "at most %d %s can stand here", *high, word(*high))
	}
}

// choice checks `anyOf`, or `oneOf` with one. It says what a person can choose, not how each branch failed.
func (c *checker) choice(branches []*Schema, one bool, path string, value any, message string) {
	if len(branches) == 0 {
		return
	}
	fitting := 0
	for _, b := range branches {
		if b.fits(value) {
			fitting++
		}
	}
	if fitting == 1 || fitting > 1 && !one {
		return
	}
	fields := onlyRequired(branches)
	if fitting > 1 {
		if fields != "" {
			c.say(message, path, "only one of these can stand here: %s", fields)
		} else {
			c.say(message, path, "this fits more than one of the allowed forms")
		}
		return
	}
	if fields != "" {
		c.say(message, path, "one of these is required: %s", fields)
		return
	}
	object, _ := value.(map[string]any)
	if name := discriminator(branches); name != "" && object != nil {
		var allowed []any
		for _, b := range branches {
			if slices.Contains(b.Properties[name].Enum, object[name]) {
				c.check(b, path, value, message)
				return
			}
			allowed = append(allowed, b.Properties[name].Enum...)
		}
		c.say(message, yamltext.Key(path, name), "%s", oneOf(allowed, object[name]))
		return
	}
	var same []*Schema
	var forms []string
	for i, b := range branches {
		if b == nil {
			continue
		}
		if b.Type == "" || isType(b.Type, value) {
			same = append(same, b)
		}
		forms = append(forms, cmp.Or(strings.TrimSuffix(b.Description, "."), typeWords[b.Type], fmt.Sprintf("form %d", i+1)))
	}
	if len(same) == 1 {
		c.check(same[0], path, value, message)
		return
	}
	c.say(message, path, "this fits none of the allowed forms: %s", strings.Join(forms, "; "))
}

// onlyRequired describes branches that say nothing but which fields stand there. Else it gives an empty text.
func onlyRequired(branches []*Schema) string {
	var fields []string
	between := ", "
	for _, b := range branches {
		if b == nil || len(b.Required) == 0 || b.Type != "" || b.Properties != nil {
			return ""
		}
		if len(b.Required) > 1 {
			between = "; "
		}
		fields = append(fields, names(b.Required))
	}
	return strings.Join(fields, between)
}

// discriminator finds the field whose fixed values tell the branches apart.
func discriminator(branches []*Schema) string {
	if branches[0] == nil {
		return ""
	}
	for _, name := range branches[0].Names {
		if !slices.ContainsFunc(branches, func(b *Schema) bool { return b == nil || b.Properties[name] == nil || b.Properties[name].Enum == nil }) {
			return name
		}
	}
	return ""
}

// EntryKey gives the key of a list entry (DEFINITIONS-34), or an empty text when it has none.
func EntryKey(fields []string, entry any) string {
	object, _ := entry.(map[string]any)
	var parts []string
	for _, name := range fields {
		if value, ok := object[name]; ok {
			parts = append(parts, yamltext.Text(value))
		}
	}
	return strings.Join(parts, ".")
}

func isType(name string, value any) bool {
	switch value.(type) {
	case map[string]any:
		return name == "object"
	case []any:
		return name == "array"
	case string:
		return name == "string"
	case int64:
		return name == "integer"
	case bool:
		return name == "boolean"
	}
	return false
}

var typeWords = map[string]string{
	"object": "a map", "array": "a list", "string": "a text", "integer": "a whole number", "boolean": "`true` or `false`",
}

func expected(want string, value any) string {
	text := "this must be " + typeWords[want]
	switch value.(type) {
	case nil:
		return text + ", and has no value"
	case int64, float64, bool:
		if want == "string" {
			text += ": put it in quotes"
		}
	}
	return text
}

func oneOf(allowed []any, value any) string {
	if len(allowed) == 1 {
		return "this must be " + choices(allowed)
	}
	text := "this must be one of " + choices(allowed)
	var words []string
	for _, a := range allowed {
		words = append(words, yamltext.Text(a))
	}
	if given, ok := value.(string); ok {
		if near := Similar(given, words); near != "" {
			text += ". Did you mean `" + near + "`?"
		}
	}
	return text
}

func unknown(name string, known []string) string {
	if near := Similar(name, known); near != "" {
		return "there is no such field. Did you mean `" + near + "`?"
	}
	switch {
	case len(known) == 0:
		return "no field can stand here"
	case len(known) > 12:
		return "there is no such field"
	}
	return "there is no such field. Possible are " + names(known)
}

// Similar gives the known word that a person most likely meant, or an empty text.
func Similar(word string, known []string) string {
	best, limit := "", 1+len(word)/4
	for _, k := range known {
		if strings.EqualFold(k, word) {
			return k
		}
		if d := distance(strings.ToLower(word), strings.ToLower(k)); d <= limit && d < len(k) {
			best, limit = k, d-1
		}
	}
	return best
}

// distance counts the letters to add, drop, replace or swap.
func distance(a, b string) int {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}
	for j := range rows[0] {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			rows[i][j] = min(rows[i-1][j]+1, rows[i][j-1]+1, rows[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				rows[i][j] = min(rows[i][j], rows[i-2][j-2]+1)
			}
		}
	}
	return rows[len(a)][len(b)]
}
