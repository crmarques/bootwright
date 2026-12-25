package definition

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/fail"
)

// Proves: DEFINITIONS-29, DEFINITIONS-1, EXTENSIONS-27, EXTENSIONS-30, ADDONS-21
func TestShippedDefinitions(t *testing.T) {
	set, err := Load(bootwright.Files, nil)
	for _, e := range fail.All(err) {
		t.Error(e)
	}
	if err != nil {
		return
	}
	if len(set.Kinds) == 0 || len(set.Interfaces) == 0 || len(set.Extensions) == 0 || len(set.Addons) == 0 || set.Calls["Result"] == nil {
		t.Fatal("definitions are missing")
	}
	// DEFINITIONS-3: what is called a reference is one. An output of an add-on has no list of its own to look into.
	for name, kind := range set.Kinds {
		if kind.Location != "input" {
			continue
		}
		var visit func(s *Schema)
		visit = func(s *Schema) {
			if s == nil {
				return
			}
			for _, name := range s.Names {
				field := s.Properties[name]
				if (strings.HasSuffix(name, "Ref") || strings.HasSuffix(name, "Refs")) && field != nil && field.Type != "" && name != "outputRef" {
					if field.Type == "array" {
						field = field.Items
					}
					if field.Ref == "" && field.RefEntry == nil {
						t.Errorf("%s: `%s` has no `x-ref`", kind.Name, name)
					}
				}
				visit(s.Properties[name])
			}
			visit(s.Items)
			visit(s.Additional)
		}
		visit(kind.Schema)
		_ = name
	}
}
