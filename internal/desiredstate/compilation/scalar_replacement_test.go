package compilation_test

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/desiredstate/yamlstream"
)

func TestPlainScalarProofAccountsForAllSourceBytes(t *testing.T) {
	t.Parallel()
	c := compilation.NewCompiler(yamlstream.Parser{}, nil)
	const prefix = "kind: Network\r\nspec:\r\n  description: "
	const suffix = " # preserve café\r\n"
	before := desiredstate.NewSourceFile("network.yaml", []byte(prefix+"café ancien"+suffix))
	for _, test := range []struct {
		name, text, value string
		document          int
		proved            bool
	}{
		{"inline", prefix + "nouveau café" + suffix, "nouveau café", 1, true},
		{"comment", prefix + "nouveau café # changed\r\n", "nouveau café", 1, false},
		{"space", prefix + " nouveau café" + suffix, "nouveau café", 1, false},
		{"quoted", prefix + "'nouveau café'" + suffix, "nouveau café", 1, false},
		{"tagged", prefix + "!!str nouveau café" + suffix, "nouveau café", 1, false},
		{"anchored", prefix + "&description nouveau café" + suffix, "nouveau café", 1, false},
		{"folded", prefix + "nouveau\r\n    café" + suffix, "nouveau café", 1, false},
		{"other document", prefix + "nouveau café" + suffix, "nouveau café", 2, false},
		{"bad YAML", "spec: [", "nouveau café", 1, false},
		{"duplicate", prefix + "nouveau café" + suffix + "  description: duplicate\r\n", "nouveau café", 1, false},
		{"wrong value", prefix + "nouveau café" + suffix, "invented", 1, false},
		{"different line endings", strings.ReplaceAll(prefix+"nouveau café"+suffix, "\r\n", "\n"), "nouveau café", 1, false},
		{"same value", prefix + "café ancien" + suffix, "café ancien", 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			after := desiredstate.NewSourceFile("network.yaml", []byte(test.text))
			got := c.ProvePlainScalarReplacement(t.Context(), before, after, desiredstate.ScalarReplacement{
				Document: test.document, Path: []string{"spec", "description"}, Before: "café ancien", After: test.value,
			})
			if got != test.proved {
				t.Errorf("source proof = %v, want %v", got, test.proved)
			}
		})
	}
}

func TestPlainScalarProofSelectsAUniqueNamedMember(t *testing.T) {
	t.Parallel()
	c := compilation.NewCompiler(yamlstream.Parser{}, nil)
	const first = "  - name: west\n    description: Old private text\n"
	const second = "  - name: east\n    description: Old private text\n"
	const prefix = "spec:\n  sites:\n"
	const baseline = prefix + first + second
	const updated = "  - name: west\n    description: New private text\n"
	before := desiredstate.NewSourceFile("environment.yaml", []byte(baseline))
	for _, test := range []struct {
		name, candidate string
		proved          bool
	}{
		{"named member", prefix + updated + second, true},
		{"other member with the same old value", prefix + first + strings.ReplaceAll(second, "Old", "New"), false},
		{"reordered", prefix + second + updated, false},
		{"renamed", prefix + strings.ReplaceAll(updated, "west", "south") + second, false},
		{"added member", prefix + updated + second + "  - name: north\n", false},
		{"removed member", prefix + updated, false},
		{"duplicate member", prefix + updated + first + second, false},
		{"flow mapping", prefix + "  - {name: west, description: New private text}\n" + second, false},
		{"missing member key", prefix + updated + "  - description: Old private text\n", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			after := desiredstate.NewSourceFile("environment.yaml", []byte(test.candidate))
			got := c.ProvePlainScalarReplacement(t.Context(), before, after, desiredstate.ScalarReplacement{
				Document: 1, Path: []string{"spec", "sites", desiredstate.NamedMemberSegment, "description"},
				Member: desiredstate.NamedListMember{PathIndex: 2, Key: "name", Name: "west"},
				Before: "Old private text", After: "New private text",
			})
			if got != test.proved {
				t.Errorf("source proof = %v, want %v", got, test.proved)
			}
		})
	}
}
