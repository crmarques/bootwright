package definition

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Schema is one JSON Schema of a definition with every `$ref` resolved. A nil *Schema fits every value.
type Schema struct {
	Never bool // the schema `false`: the field does not belong there

	Type        string // empty: any type
	Description string
	Default     any // nil: none
	Enum        []any
	Pattern     *regexp.Regexp

	Names             []string // the names of Properties in the order of the file
	Properties        map[string]*Schema
	Additional        *Schema // of every other field; nil: anything
	Required          []string
	DependentRequired map[string][]string
	Items             *Schema
	UniqueItems       bool

	MinItems, MaxItems, MinProperties, MaxProperties, Minimum, Maximum *int64

	AllOf, AnyOf, OneOf []*Schema
	If, Then, Else      *Schema

	Ref          string   // `x-ref`: a kind, or `.kind`
	RefEntry     []string // `x-ref-entry`
	SecretTypes  []string // `x-secret`
	Key          []string // `x-key`
	CapabilityOn string   // `x-capability-on`
	AddressRange []string // `x-address-range`: the fields with the Network, and whether targets share the range
	Message      string   // `x-message`
	Config       bool     // `x-config`
	Explicit     bool     // `x-explicit`
	Exclusive    bool     // `x-exclusive`
	NoOrder      bool     // `x-order: false`
	Optional     bool     // `x-optional`

	form string // the description beside `pattern`, also when a field gives its own one beside `$ref`
	says bool   // `additionalProperties` stands there
	at   place
}

// place is where a part of a definition stands.
type place struct {
	file, path string
	line       int
}

func (p place) wrong(format string, args ...any) *fail.Error {
	e := fail.New("internal", format, args...)
	e.File, e.Line, e.Path = p.file, p.line, p.path
	return e
}

var valueTypes = []string{"object", "array", "string", "integer", "boolean"}

// SecretTypes are the types of a Secret.
var SecretTypes = []string{"token", "usernamePassword", "caBundle", "tlsCertificate", "sshKeyPair", "dockerConfigJson", "opaque"}

// compiler turns the YAML of schemas into Schema values. It collects every problem.
type compiler struct {
	shapes   map[string]*shape // by file and name, for example `common.yaml#/$defs/IPAddress`
	problems fail.List
}

type shape struct {
	file   string
	node   *yamltext.Node
	schema *Schema
	open   bool // it is being compiled: a second visit is a circle
}

func (c *compiler) wrong(at place, format string, args ...any) {
	c.problems = append(c.problems, at.wrong(format, args...))
}

// share makes the entries of `$defs` known to every schema that is compiled later.
func (c *compiler) share(file, name string, defs *yamltext.Node) {
	for _, f := range defs.Fields {
		c.shapes[name+"#/$defs/"+f.Name] = &shape{file: file, node: f.Value}
	}
}

func (c *compiler) shape(at place, ref string) *Schema {
	name := ref
	if strings.HasPrefix(ref, "#") {
		name = at.file[strings.LastIndexByte(at.file, '/')+1:] + ref
	}
	s := c.shapes[name]
	switch {
	case s == nil:
		c.wrong(at, "`$ref: %s` leads nowhere", ref)
		return nil
	case s.open:
		c.wrong(at, "`$ref: %s` leads back to itself", ref)
		return nil
	case s.schema == nil:
		s.open = true
		s.schema = c.compile(s.file, strings.TrimPrefix(name[strings.IndexByte(name, '#'):], "#/"), s.node)
		s.open = false
	}
	return s.schema
}

// compile reads one schema that stands at path of file.
func (c *compiler) compile(file, path string, n *yamltext.Node) *Schema {
	at := place{file, path, n.Line}
	if n.Kind == yamltext.Scalar {
		switch n.Scalar {
		case true:
			return nil
		case false:
			return &Schema{Never: true, at: at}
		}
	}
	if n.Kind != yamltext.Map {
		c.wrong(at, "a schema is a map, `true` or `false`")
		return nil
	}
	s := &Schema{at: at}
	if ref := n.Field("$ref"); ref != nil {
		if target := c.shape(at, c.text(at, "$ref", ref)); target != nil {
			*s = *target
			s.at = at
		}
	}
	for _, f := range n.Fields {
		if f.Name != "$ref" {
			c.keyword(s, place{file, yamltext.Key(path, f.Name), f.Key.Line}, f)
		}
	}
	if n.Field("pattern") != nil {
		s.form = s.Description
	}
	return s
}

func (c *compiler) keyword(s *Schema, at place, f yamltext.Field) {
	v := f.Value
	schemas := func() []*Schema {
		var list []*Schema
		for i, item := range v.Items {
			list = append(list, c.compile(at.file, yamltext.Item(at.path, i), item))
		}
		if len(list) == 0 {
			c.wrong(at, "`%s` needs a list of schemas", f.Name)
		}
		return list
	}
	switch f.Name {
	case "type":
		if s.Type = c.text(at, f.Name, v); !slices.Contains(valueTypes, s.Type) {
			c.wrong(at, "`type` is one of %s", names(valueTypes))
		}
	case "description":
		s.Description = c.text(at, f.Name, v)
	case "default":
		if s.Default = v.Value(); s.Default == nil {
			c.wrong(at, "`default` has no value")
		}
	case "enum":
		if s.Enum, _ = v.Value().([]any); len(s.Enum) == 0 {
			c.wrong(at, "`enum` needs a list of values")
		}
	case "const":
		s.Enum = []any{v.Value()}
	case "pattern":
		var err error
		if s.Pattern, err = regexp.Compile(c.text(at, f.Name, v)); err != nil {
			c.wrong(at, "`pattern` is no regular expression: %v", err)
		}
	case "properties":
		s.Names, s.Properties = nil, map[string]*Schema{}
		if v.Kind != yamltext.Map {
			c.wrong(at, "`properties` is a map of schemas")
		}
		for _, field := range v.Fields {
			s.Names = append(s.Names, field.Name)
			s.Properties[field.Name] = c.compile(at.file, yamltext.Key(at.path, field.Name), field.Value)
		}
	case "additionalProperties":
		s.Additional, s.says = c.compile(at.file, at.path, v), true
	case "required":
		s.Required = c.texts(at, f.Name, v)
	case "dependentRequired":
		s.DependentRequired = map[string][]string{}
		for _, field := range v.Fields {
			s.DependentRequired[field.Name] = c.texts(at, f.Name, field.Value)
		}
	case "items":
		s.Items = c.compile(at.file, at.path, v)
	case "uniqueItems":
		s.UniqueItems = c.flag(at, f.Name, v, true)
	case "minItems":
		s.MinItems = c.number(at, f.Name, v)
	case "maxItems":
		s.MaxItems = c.number(at, f.Name, v)
	case "minProperties":
		s.MinProperties = c.number(at, f.Name, v)
	case "maxProperties":
		s.MaxProperties = c.number(at, f.Name, v)
	case "minimum":
		s.Minimum = c.number(at, f.Name, v)
	case "maximum":
		s.Maximum = c.number(at, f.Name, v)
	case "allOf":
		s.AllOf = schemas()
	case "anyOf":
		s.AnyOf = schemas()
	case "oneOf":
		s.OneOf = schemas()
	case "if":
		s.If = c.compile(at.file, at.path, v)
	case "then":
		s.Then = c.compile(at.file, at.path, v)
	case "else":
		s.Else = c.compile(at.file, at.path, v)
	case "x-ref":
		s.Ref = c.text(at, f.Name, v)
	case "x-ref-entry":
		s.RefEntry = c.textOrTexts(at, f.Name, v)
	case "x-secret":
		s.SecretTypes = c.texts(at, f.Name, v)
		for _, t := range s.SecretTypes {
			if !slices.Contains(SecretTypes, t) {
				c.wrong(at, "`%s` is no type of a Secret. The types are %s", t, names(SecretTypes))
			}
		}
	case "x-key":
		s.Key = c.textOrTexts(at, f.Name, v)
	case "x-capability-on":
		s.CapabilityOn = c.text(at, f.Name, v)
	case "x-address-range":
		s.AddressRange = c.textOrTexts(at, f.Name, v)
	case "x-message":
		s.Message = strings.TrimSpace(c.text(at, f.Name, v))
	case "x-config":
		s.Config = c.flag(at, f.Name, v, true)
	case "x-explicit":
		s.Explicit = c.flag(at, f.Name, v, true)
	case "x-exclusive":
		s.Exclusive = c.flag(at, f.Name, v, true)
	case "x-optional":
		s.Optional = c.flag(at, f.Name, v, true)
	case "x-order":
		s.NoOrder = c.flag(at, f.Name, v, false)
	default:
		c.wrong(at, "`%s` is no keyword of a schema here", f.Name)
	}
}

func (c *compiler) text(at place, keyword string, n *yamltext.Node) string {
	text, _ := n.Scalar.(string)
	if text == "" {
		c.wrong(at, "`%s` needs a text", keyword)
	}
	return text
}

func (c *compiler) texts(at place, keyword string, n *yamltext.Node) []string {
	if len(n.Items) == 0 {
		c.wrong(at, "`%s` needs a list of texts", keyword)
	}
	var texts []string
	for _, item := range n.Items {
		texts = append(texts, c.text(at, keyword, item))
	}
	return texts
}

func (c *compiler) textOrTexts(at place, keyword string, n *yamltext.Node) []string {
	if n.Kind == yamltext.List {
		return c.texts(at, keyword, n)
	}
	return []string{c.text(at, keyword, n)}
}

func (c *compiler) number(at place, keyword string, n *yamltext.Node) *int64 {
	number, ok := n.Scalar.(int64)
	if !ok {
		c.wrong(at, "`%s` needs a whole number", keyword)
	}
	return &number
}

// flag reads a keyword that has only one useful value.
func (c *compiler) flag(at place, keyword string, n *yamltext.Node, want bool) bool {
	if n.Scalar != want {
		c.wrong(at, "`%s` can only be `%v`", keyword, want)
	}
	return true
}

// bind gives the schema with that of an implementation in place of each `x-config`. config gives it for a place such
// as `MachineProvider.spec.networkAttachments[].config`, or nil. Parts without such a place are shared, not copied.
func (s *Schema) bind(at string, config func(at string) *Schema) *Schema {
	if s == nil || s.Never {
		return s
	}
	if s.Config {
		bound := config(at)
		if bound == nil {
			bound = &Schema{Type: "object", Additional: &Schema{Never: true}, Message: "the extension has no settings of its own here"}
		}
		b := *bound
		b.Config, b.Explicit = true, s.Explicit
		if b.Description == "" {
			b.Description = s.Description
		}
		return &b
	}
	out := *s
	changed := false
	one := func(target **Schema, at string) {
		if bound := (*target).bind(at, config); bound != *target {
			*target, changed = bound, true
		}
	}
	if len(s.Properties) > 0 {
		out.Properties = maps.Clone(s.Properties)
		for _, name := range s.Names {
			field := out.Properties[name]
			one(&field, at+"."+name)
			out.Properties[name] = field
		}
	}
	one(&out.Additional, at+"[]")
	one(&out.Items, at+"[]")
	for _, list := range []*[]*Schema{&out.AllOf, &out.AnyOf, &out.OneOf} {
		*list = slices.Clone(*list)
		for i := range *list {
			one(&(*list)[i], at)
		}
	}
	one(&out.Then, at)
	one(&out.Else, at)
	if !changed {
		return s
	}
	return &out
}

func (s *Schema) isClosed() bool { return s.Additional != nil && s.Additional.Never }

// join gives the schema of an object for which two closed ones hold that have no field in common. Their fields stand
// side by side, and the conditions of each see the fields of both.
func (s *Schema) join(own *Schema) *Schema {
	joined := &Schema{Type: "object", Description: own.Description, Additional: own.Additional, says: true, at: own.at,
		Names: slices.Concat(s.Names, own.Names), Properties: maps.Clone(s.Properties), Required: slices.Concat(s.Required, own.Required)}
	if joined.Properties == nil {
		joined.Properties = map[string]*Schema{}
	}
	maps.Copy(joined.Properties, own.Properties)
	for _, part := range []*Schema{s, own} {
		rest := *part
		rest.Type, rest.Additional, rest.Names, rest.Properties, rest.Required = "", nil, nil, nil, nil
		joined.AllOf = append(joined.AllOf, &rest)
	}
	return joined
}

// field gives the schema of a field of an object, whether it is declared by name or not.
func (s *Schema) field(name string) *Schema {
	if s == nil {
		return nil
	}
	if field, ok := s.Properties[name]; ok {
		return field
	}
	return s.Additional
}

// names writes words for a message: `a`, `b` and `c`.
func names[T any](words []T) string { return join(words, "and") }

func choices[T any](words []T) string { return join(words, "or") }

func join[T any](words []T, last string) string {
	var b strings.Builder
	for i, w := range words {
		switch {
		case i > 0 && i == len(words)-1:
			b.WriteString(" " + last + " ")
		case i > 0:
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "`%v`", w)
	}
	return b.String()
}
