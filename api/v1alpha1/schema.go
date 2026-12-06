package v1alpha1

import (
	"slices"
	"sync"
)

type Field struct {
	Name     string
	Shape    *Shape
	Required bool
	Default  Value
	Class    FieldClass
	Rule     FieldRule
}

type Shape struct {
	Type          ValueType
	Fields        []Field
	Element       *Shape
	Alternatives  []*Shape
	Open          bool
	KindDefaults  bool
	MembersSelect bool
	Atomic        bool
	Rule          LexicalRule
	Enums         []string
	Minimum       string
	Maximum       string
	MinLength     int
	Unique        bool
	NameKey       string
	Reference     []Kind
	Category      Category
	Nested        ReferenceClass
	Scope         *Scope
	SecretTypes   []string
	Arms          []string
	AllowEmpty    bool
	Suppress      []Suppression
	Permits       []Permission

	ComparisonKeys []string
}

type Permission struct {
	Field string
	Value string
	Arms  []string
}

type ReferenceClass string

const (
	NestedReference        ReferenceClass = "nested"
	EndpointReference      ReferenceClass = "endpoint"
	NativeServiceReference ReferenceClass = "nativeService"
	ExternalReference      ReferenceClass = "external"
)

type Suppression struct {
	Match         func(value, fallback Value) bool
	Field         string
	Value         Value
	FallbackValue Value
	Fields        []string
}

func (s *Shape) Field(name string) (Field, bool) {
	for _, f := range s.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

func tlsVerification() *Shape { return enumeration("full", "certificate", "none") }

func text() *Shape                        { return &Shape{Type: String} }
func nonempty() *Shape                    { return &Shape{Type: String, MinLength: 1} }
func boolean() *Shape                     { return &Shape{Type: Boolean} }
func integer(min, max string) *Shape      { return &Shape{Type: Integer, Minimum: min, Maximum: max} }
func number(min, max string) *Shape       { return &Shape{Type: Number, Minimum: min, Maximum: max} }
func enumeration(values ...string) *Shape { return &Shape{Type: String, Enums: values} }
func record(fields ...Field) *Shape       { return &Shape{Type: Mapping, Fields: fields} }
func array(element *Shape) *Shape         { return &Shape{Type: Sequence, Element: element, Atomic: true} }
func set(element *Shape) *Shape {
	return &Shape{Type: Sequence, Element: element, Unique: true, Atomic: true}
}
func named(element *Shape) *Shape {
	return &Shape{Type: Sequence, Element: element, NameKey: "name", Atomic: true}
}
func native() *Shape                    { return &Shape{Type: Mapping, Open: true, Atomic: true} }
func stringsMap() *Shape                { return &Shape{Type: Mapping, Open: true, Element: text(), Atomic: true} }
func field(name string, s *Shape) Field { return Field{Name: name, Shape: s} }
func classed(class FieldClass, f Field) Field {
	f.Class = class
	return f
}
func inert(f Field, id string, revision int) Field {
	f.Class, f.Rule = FieldInert, FieldRule{ID: id, Revision: revision}
	return f
}
func classify(class FieldClass, fields []Field) []Field {
	for i := range fields {
		if fields[i].Class == "" {
			fields[i].Class = class
		}
	}
	return fields
}
func required(name string, s *Shape) Field { return Field{Name: name, Shape: s, Required: true} }
func defaulted(name string, s *Shape, value Value) Field {
	return Field{Name: name, Shape: s, Default: value}
}
func ref(kind ...Kind) *Shape { return &Shape{Type: String, MinLength: 1, Reference: kind} }
func externalRef() *Shape     { return &Shape{Type: String, MinLength: 1, Nested: ExternalReference} }
func external(s *Shape) *Shape {
	s.Nested = ExternalReference
	return s
}
func secret(types ...string) *Shape {
	return &Shape{Type: String, MinLength: 1, Reference: []Kind{Secret}, SecretTypes: types}
}
func choice(arms ...Field) *Shape {
	s := record(arms...)
	for _, f := range arms {
		s.Arms = append(s.Arms, f.Name)
	}
	return s
}
func atomic(s *Shape) *Shape          { s.Atomic = true; return s }
func nonemptyArray(s *Shape) *Shape   { s.MinLength = 1; return s }
func lexical(rule LexicalRule) *Shape { return &Shape{Type: String, Rule: rule, MinLength: 1} }
func dns() *Shape                     { return lexical(LexicalDNS) }
func name() *Shape                    { return lexical(LexicalName) }
func ip() *Shape                      { return lexical(LexicalIP) }
func cidr() *Shape                    { return lexical(LexicalCIDR) }
func url() *Shape                     { return lexical(LexicalHTTPURL) }
func duration() *Shape                { return lexical(LexicalDuration) }
func port() *Shape                    { return integer("1", "65535") }
func image() *Shape                   { return lexical(LexicalImage) }

var schemas = map[Kind]func() *Shape{
	Environment: environmentSchema,
	Secret:      secretSchema,
	Entitlement: entitlementSchema,
}

func Schema(kind Kind) *Shape {
	if factory, ok := schemas[kind]; ok {
		return factory()
	}
	return nil
}

func register(kind Kind, factory func() *Shape) {
	if _, exists := schemas[kind]; exists {
		panic("duplicate API schema registration")
	}
	schemas[kind] = factory
}

func Children(parent Kind) []Kind { return slices.Clone(children()[parent]) }

var children = sync.OnceValue(func() map[Kind][]Kind {
	found := map[Kind][]Kind{}
	for _, kind := range kindOrder {
		shape := Schema(kind)
		if shape == nil {
			continue
		}
		if field, ok := shape.Field("clusterRef"); ok && field.Required {
			for _, parent := range field.Shape.Reference {
				found[parent] = append(found[parent], kind)
			}
		}
	}
	return found
})
