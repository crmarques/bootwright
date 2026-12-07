package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func canonicalTestTree(t *testing.T) *cobra.Command {
	t.Helper()
	root, err := newCommandTree(New(Config{}))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func runnablePaths(root *cobra.Command) [][]string {
	var paths [][]string
	var visit func(*cobra.Command, []string)
	visit = func(current *cobra.Command, path []string) {
		if current.Runnable() && len(path) != 0 {
			paths = append(paths, path)
		}
		for _, child := range current.Commands() {
			if !child.Hidden {
				visit(child, slices.Concat(path, []string{child.Name()}))
			}
		}
	}
	visit(root, nil)
	return paths
}

func outputAfterPath(t *testing.T, args []string, format string) []string {
	t.Helper()
	current := canonicalTestTree(t)
	end := 0
	for _, word := range args {
		child := exactChild(current, word)
		if child == nil || child.Hidden {
			break
		}
		current = child
		end++
		if isHelpCommand(current) {
			end = len(args)
			break
		}
	}
	return slices.Concat(args[:end], []string{"--output", format}, args[end:])
}

func TestEveryNonCanonicalSpellingIsAUsageRefusal(t *testing.T) {
	const private = "private-context"
	for _, path := range runnablePaths(canonicalTestTree(t)) {
		t.Run(strings.Join(path, "/"), func(t *testing.T) {
			forms := [][]string{
				slices.Concat([]string{"--context", private, "-o", "json"}, path),
				slices.Concat([]string{"-o", "json"}, path),
				slices.Concat([]string{"-ojson"}, path),
				slices.Concat([]string{"--output=json"}, path),
			}
			for group := 1; group < len(path); group++ {
				forms = append(forms, slices.Concat(path[:group], []string{"--output", "json"}, path[group:]))
			}
			for _, args := range forms {
				code, out, errOut, record := runRecorded(args)
				var got commandEnvelope
				err := json.Unmarshal([]byte(out), &got)
				if code != 2 || errOut != "" || record.calls != 0 || err != nil ||
					len(got.Diagnostics) != 1 || got.Diagnostics[0].Code != "cli.usage" ||
					!strings.HasPrefix(got.Diagnostics[0].Message, flagBeforeCommand.Error()) ||
					strings.Contains(out, private) {
					t.Fatalf("%v reached dispatch or lost its usage refusal: %d %q %q calls=%d", args, code, out, errOut, record.calls)
				}
				if class := ClassifyInvocation(args); class.RequiresRoot || class.AmbientRoute || class.EnrollmentInput {
					t.Fatalf("%v crossed the invocation gate: %+v", args, class)
				}
			}
		})
	}
}

func TestCanonicalSpellingsStillParse(t *testing.T) {
	root := canonicalTestTree(t)
	for _, path := range runnablePaths(root) {
		t.Run(strings.Join(path, "/"), func(t *testing.T) {
			bare, err := resolveInvocation(root, path)
			if err != nil {
				t.Fatal(err)
			}
			args := slices.Concat(path, []string{"-o", "json"})
			if acceptsFlag(bare.command.Annotations, "context") {
				args = append(args, "--context", "sample")
			}
			got, err := resolveInvocation(root, args)
			if err != nil || got.command != bare.command {
				t.Fatalf("%v resolved as %v, %v", args, got.command, err)
			}
		})
	}
	for _, args := range [][]string{{"-h"}, {"--help"}, {"help", "machine", "exec", "-o", "json"}, {"-o", "json"}} {
		if _, err := resolveInvocation(root, args); err != nil {
			t.Fatalf("standalone help or presentation %v refused: %v", args, err)
		}
	}
}

func TestTheCorrectedCommandParses(t *testing.T) {
	const private = "private-context"
	root := canonicalTestTree(t)
	for _, path := range runnablePaths(root) {
		want, err := resolveInvocation(root, path)
		if err != nil {
			t.Fatal(err)
		}
		leading := []string{"-ojson"}
		values := []string{"json"}
		if acceptsFlag(want.command.Annotations, "context") {
			leading = append(leading, "--context="+private)
			values = append(values, private)
		}
		args := slices.Concat(leading, path)
		_, err = resolveInvocation(root, args)
		refused, ok := err.(canonicalRefusal)
		if !ok || strings.Contains(refused.spelling, private) || strings.Contains(refused.spelling, "json") {
			t.Fatalf("correction for %v leaked a value or is missing: %v", path, err)
		}
		shown := strings.Fields(refused.spelling)
		if len(shown) < 2 || shown[0] != "bootwright" {
			t.Fatalf("correction is missing its binary or path: %q", refused.spelling)
		}
		args = shown[1:]
		for i := range args {
			if args[i] == "<value>" {
				if len(values) == 0 {
					t.Fatalf("correction has an extra value placeholder: %q", refused.spelling)
				}
				args[i], values = values[0], values[1:]
			}
		}
		got, err := resolveInvocation(root, args)
		if err != nil || got.command != want.command || len(values) != 0 {
			t.Fatalf("corrected spelling resolves to %v, %v, with %d values left", got.command, err, len(values))
		}
	}
	// A local option belongs to its group and cannot be moved to its child.
	group, child := &cobra.Command{Use: "group"}, &cobra.Command{Use: "child", Run: func(*cobra.Command, []string) {}}
	group.Flags().Bool("local", false, "Group option")
	group.AddCommand(child)
	root.AddCommand(group)
	if _, err := resolveInvocation(root, []string{"group", "--local", "child"}); err != flagBeforeCommand {
		t.Fatalf("a non-inherited flag got a correction: %v", err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"help", "-o", "json", "machine", "exec"}, "bootwright help machine exec --output <value>"},
		{[]string{"help", "machine", "-o", "json", "exec"}, "bootwright help machine exec --output <value>"},
		{[]string{"-o", "json", "destroy", "--yes=false"}, "bootwright destroy --output <value> --yes=<value>"},
		{[]string{"-ojson", "--ssh-id-file=private\nvalue", "machine", "exec", "--name", "sample", "--", "remote-payload"},
			"bootwright machine exec --output <value> --ssh-id-file <value> --name <value>"},
	} {
		_, err := resolveInvocation(root, tc.args)
		refusal, ok := err.(canonicalRefusal)
		if !ok || refusal.spelling != tc.want {
			t.Fatalf("correction for %v = %v, want %q", tc.args, err, tc.want)
		}
	}
	code, out, errOut, record := runRecorded([]string{"help", "-o", "json", "private-help-target"})
	var refusal commandEnvelope
	if err := json.Unmarshal([]byte(out), &refusal); code != 2 || errOut != "" || err != nil || record.calls != 0 ||
		len(refusal.Diagnostics) != 1 || refusal.Diagnostics[0].Message != flagBeforeCommand.Error() ||
		strings.Contains(out, "private-help-target") {
		t.Fatalf("late help data escaped the placement refusal: %d, %q, %q", code, out, errOut)
	}
}

func TestCompletionOffersNoCommandAfterAFlag(t *testing.T) {
	root := canonicalTestTree(t)
	for _, args := range [][]string{{"--context", "sample", ""}, {"machine", "--context", "sample", ""}, {"-ojson", "machine", ""}} {
		if got := completionCandidates(root, args, false); len(got) != 0 {
			t.Fatalf("%v offers %v after a flag", args, got)
		}
	}
	for _, args := range [][]string{{"-"}, {"machine", "-"}} {
		if got := completionCandidates(root, args, false); !slices.Equal(got, []string{"--help", "-h"}) {
			t.Fatalf("%v offers %v before the command path is complete", args, got)
		}
	}
}
