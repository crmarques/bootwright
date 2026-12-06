package v1alpha1

import (
	"slices"
	"strings"
)

type FieldClass string

const (
	FieldIdentity  FieldClass = "identity"
	FieldAttribute FieldClass = "attribute"
	FieldInert     FieldClass = "inert"
)

type FieldRule struct {
	ID       string
	Revision int
}

const ElementSegment = "[]"

type ClassifiedField struct {
	Kind      Kind
	Path      []string
	MemberKey string
	Class     FieldClass
	Rule      FieldRule
}

func ClassifiedFields() []ClassifiedField {
	var out []ClassifiedField
	for _, kind := range slices.Sorted(func(yield func(Kind) bool) {
		for kind := range schemas {
			if !yield(kind) {
				return
			}
		}
	}) {
		walkFields(Schema(kind), []string{"spec"}, "", "", func(f Field, path []string, memberKey string, _ FieldClass) {
			if f.Class != "" {
				out = append(out, ClassifiedField{Kind: kind, Path: path, MemberKey: memberKey, Class: f.Class, Rule: f.Rule})
			}
		})
	}
	return out
}

func (c ClassifiedField) String() string {
	return string(c.Kind) + " " + strings.Join(c.Path, ".")
}

func walkFields(s *Shape, path []string, memberKey string, inherited FieldClass, visit func(Field, []string, string, FieldClass)) {
	if s == nil {
		return
	}
	for _, f := range s.Fields {
		at := append(slices.Clone(path), f.Name)
		class := inherited
		if f.Class != "" {
			class = f.Class
		}
		visit(f, at, memberKey, class)
		walkShape(f.Shape, at, memberKey, class, visit)
	}
}

func walkShape(s *Shape, path []string, memberKey string, inherited FieldClass, visit func(Field, []string, string, FieldClass)) {
	if s == nil {
		return
	}
	walkFields(s, path, memberKey, inherited, visit)
	if s.Element != nil && s.Type == Sequence {
		key := memberKey
		if s.NameKey != "" {
			key = s.NameKey
		}
		walkShape(s.Element, append(slices.Clone(path), ElementSegment), key, inherited, visit)
	}
	for _, alternative := range s.Alternatives {
		walkShape(alternative, path, memberKey, inherited, visit)
	}
}
