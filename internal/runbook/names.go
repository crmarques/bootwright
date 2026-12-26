package runbook

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// variable is a name of the shell that stands for a value. A page has only the name (RUNBOOK-37).
type variable struct {
	name   string
	of     string // the object or the unit to which it belongs
	about  string // for the start page
	value  any    // nil: it is made on a page, or it is a part of a Secret
	file   bool   // a part of a Secret: the value is in the file $<name>_FILE, and never in the shell
	hidden bool   // nobody may see this part
}

// names gives each value its variable, always the same one for the same input.
type names struct {
	all      map[string]*variable
	prefixes map[string]string // by the ID of an object or a unit
}

// given are the names that `context` of functions.sh sets, and reserved those that it, the shell or jq uses itself. A
// block can use these too, but no others: `begin` could not say that they are empty (RUNBOOK-29).
var (
	given    = []string{"COMMIT", "CONTEXT", "OWNER", "WORK"}
	reserved = strings.Fields("ARGS BASHPID BASH_REMATCH BASH_SUBSHELL EPOCHSECONDS EUID FILES HOME HOSTNAME IFS LINENO OPTARG " +
		"OPTIND PATH PIPESTATUS PRIVATE PWD RANDOM REPLY RUNBOOK SECONDS SHELL TERM TMPDIR UID USER")
)

func newNames() *names {
	n := &names{map[string]*variable{}, map[string]string{}}
	for _, name := range slices.Concat(given, reserved) {
		n.all[name] = &variable{name: name}
	}
	return n
}

// upper gives a text as a part of a name: `releaseVersion` is RELEASE_VERSION.
func upper(text string) string {
	var b strings.Builder
	last := '_'
	for _, r := range text {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			r = '_'
		} else if unicode.IsUpper(r) && !unicode.IsUpper(last) && last != '_' {
			b.WriteByte('_')
		}
		if r != '_' || last != '_' {
			b.WriteRune(unicode.ToUpper(r))
		}
		last = r
	}
	return strings.TrimSuffix(b.String(), "_")
}

// short is the name of an object, or that of a unit with its target.
func short(id string) string {
	_, name, _ := strings.Cut(input.Short(id), "/")
	return name
}

// prefix gives the beginning of all names of an object or a unit. No other prefix is the beginning of it, so two units
// never make the same name.
func (n *names) prefix(id string) string {
	if known, ok := n.prefixes[id]; ok {
		return known
	}
	kind, _, _ := strings.Cut(id, "/")
	name := upper(short(id))
	taken := func(prefix string) bool {
		if prefix == "" || unicode.IsDigit(rune(prefix[0])) {
			return true
		}
		for _, other := range n.prefixes {
			if strings.HasPrefix(prefix+"_", other+"_") || strings.HasPrefix(other+"_", prefix+"_") {
				return true
			}
		}
		return false
	}
	prefix := name
	for i := 1; taken(prefix); i++ {
		if prefix = upper(kind) + "_" + name; i > 1 {
			prefix = upper(kind) + strconv.Itoa(i) + "_" + name
		}
	}
	n.prefixes[id] = prefix
	return prefix
}

// add gives a new variable a name that is free.
func (n *names) add(v variable) string {
	wanted := v.name
	for i := 2; ; i++ {
		there := n.all[v.name]
		if there == nil {
			n.all[v.name] = &v
			return v.name
		}
		if there.of == v.of && v.value != nil && there.value == v.value {
			return v.name // a fact that is also a field
		}
		v.name = wanted + "_" + strconv.Itoa(i)
	}
}

// object gives the `spec` of an object with variables in the place of its values.
func (n *names) object(o *input.Object) map[string]any {
	var serving []*definition.Implementation
	for _, service := range o.Kind.ServedBy {
		serving = append(serving, o.Implementation(service.Interface))
	}
	return n.mask(o.ID(), o.Kind.SchemaFor(serving...), "spec", n.prefix(o.ID()), o.Spec).(map[string]any)
}

// mask gives a value with variables. What the schema says decides which text is none: the name of an object or of an
// entry of a list, and a word of an enumeration. A text that no schema describes is a value.
func (n *names) mask(of string, schema *definition.Schema, at, name string, value any) any {
	plain, keys := map[string]bool{}, map[string][]string{}
	schema.Walk(at, value, func(s definition.Spot) {
		if s.Schema == nil {
			return
		}
		plain[s.Path] = plain[s.Path] || s.Schema.Enum != nil || s.Schema.Ref != "" || s.Schema.RefEntry != nil
		if s.Schema.Key != nil && !slices.Contains(s.Schema.Key, "serialNumber") { // this key of a disk is a value
			keys[s.Path] = s.Schema.Key
		}
	})
	var mask func(at, name string, value any) any
	mask = func(at, name string, value any) any {
		switch v := value.(type) {
		case nil, bool:
			return v
		case string:
			if v == "" {
				return v
			}
		case map[string]any:
			shown := map[string]any{}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				inner := name + "_" + upper(key)
				if key == "config" {
					inner = name
				}
				shown[key] = mask(yamltext.Key(at, key), inner, v[key])
			}
			return shown
		case []any:
			shown := []any{}
			for i, one := range v {
				path, entry := yamltext.Item(at, i), ""
				fields, _ := one.(map[string]any)
				for _, key := range keys[at] {
					if plain[yamltext.Key(path, key)] = true; fields[key] != nil {
						entry += "_" + yamltext.Text(fields[key])
					}
				}
				if entry == "" {
					entry = strconv.Itoa(i + 1)
				}
				shown = append(shown, mask(path, name+"_"+upper(strings.Trim(entry, "_")), one))
			}
			return shown
		}
		if plain[at] {
			return value
		}
		return quoted(n.add(variable{name: name, of: of, value: value, about: strings.TrimPrefix(at, "spec.")}))
	}
	return mask(at, name, value)
}

// facts gives those of an object with variables. Its name and that of its cluster are names of objects.
func (n *names) facts(o *input.Object, facts in) in {
	shown := in{}
	for _, name := range slices.Sorted(maps.Keys(facts)) {
		if shown[name] = facts[name]; name != "name" && name != "cluster" {
			shown[name] = n.mask(o.ID(), nil, name, n.prefix(o.ID())+"_"+upper(name), facts[name])
		}
	}
	return shown
}

var (
	inText  = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)\}`)
	inShell = regexp.MustCompile(`\$\{?[#!]?([A-Z][A-Z0-9_]*)`)
	alone   = regexp.MustCompile(`"\$\{([A-Z][A-Z0-9_]*)\}"`)
)

// replaced gives a value in which every text, number and file went through a function.
func replaced(value any, leaf func(any) any) any {
	switch v := value.(type) {
	case map[string]any:
		other := in{}
		for name, one := range v {
			other[name] = replaced(one, leaf)
		}
		return other
	case []any:
		other := []any{}
		for _, one := range v {
			other = append(other, replaced(one, leaf))
		}
		return other
	}
	return leaf(value)
}

// real gives a shown value with the values that the input has. The others stay variables.
func (n *names) real(shown any) any {
	return replaced(shown, func(one any) any {
		text, ok := one.(string)
		if !ok {
			return one
		}
		if found := inText.FindStringSubmatch(text); found != nil && found[0] == text && n.value(found[1]) != nil {
			return n.value(found[1])
		}
		return inText.ReplaceAllStringFunc(text, func(name string) string {
			if value := n.value(bare(name)); value != nil {
				return yamltext.Text(value)
			}
			return name
		})
	})
}

func (n *names) value(name string) any {
	if v := n.all[name]; v != nil {
		return v.value
	}
	return nil
}

// unquoted takes the quotes from the numbers in a file of JSON or YAML.
func (n *names) unquoted(text string) string {
	return alone.ReplaceAllStringFunc(text, func(one string) string {
		switch n.value(one[3 : len(one)-2]).(type) {
		case int, int64, float64:
			return one[1 : len(one)-1]
		}
		return one
	})
}

// paths gives a value of a request with the path of its file in the place of each secret, which holds its variable.
func paths(value any) any {
	return replaced(value, func(one any) any {
		switch v := one.(type) {
		case call.Private:
			return pathOf(string(v.Value))
		case map[string]call.Private:
			files := in{}
			for part, one := range v {
				files[part] = pathOf(string(one.Value))
			}
			return files
		}
		return one
	})
}

// pathOf gives the variable with the path of the file, for the variable of a part of a Secret.
func pathOf(variable string) string {
	if variable == "" {
		return ""
	}
	return quoted(bare(variable) + "_FILE")
}

func quoted(name string) string { return "${" + name + "}" }

// bare gives the name of the variable that a text consists of.
func bare(text string) string { return strings.Trim(text, "${}") }
