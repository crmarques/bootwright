package compilation_test

import (
	"context"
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
			got := c.ProvePlainScalarReplacement(context.Background(), before, after, test.document,
				[]string{"spec", "description"}, "café ancien", test.value)
			if got != test.proved {
				t.Errorf("source proof = %v, want %v", got, test.proved)
			}
		})
	}
}
