package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	completionRequest               = "__bootwright_complete"
	completionRequestNoDescriptions = "__bootwright_complete_no_desc"
)

type completionCatalog struct {
	paths PathCandidates
}

// PathCandidates lists completion candidates for a path-valued flag, where kind
// is exactly "directory" or "file". The CLI performs no filesystem access of
// its own, so the shell scripts never expand a word and the binary stays the
// single authority on what a candidate is.
type PathCandidates func(kind, prefix string) []string

func configureCompletion(root *cobra.Command, catalog completionCatalog) error {
	for _, name := range []string{completionRequest, completionRequestNoDescriptions} {
		root.AddCommand(&cobra.Command{
			Use: name, Hidden: true, DisableFlagParsing: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				candidates, flag := completionResolve(root, args, cmd.Name() == completionRequest, catalog)
				for _, candidate := range candidates {
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), candidate); err != nil {
						return err
					}
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), ":%d\n", completionDirective(flag, candidates))
				return err
			},
		})
	}
	return nil
}

func completionCandidatesWithCatalog(root *cobra.Command, words []string, descriptions bool, catalog completionCatalog) []string {
	candidates, _ := completionResolve(root, words, descriptions, catalog)
	return candidates
}

// completionDirective tells the shell what it may add to the fixed candidates.
// Only a path-valued flag opens filesystem completion, and it opens exactly the
// kind of entry that flag accepts. A directory candidate keeps its separator,
// so any directory in the set asks for no appended space; "any" keeps a Zsh
// menu of mixed entries correct, and files alone keep the shell's space.
func completionDirective(flag *pflag.Flag, candidates []string) cobra.ShellCompDirective {
	directive := cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	if flag != nil && flagPathKind(flag) != "" && slices.ContainsFunc(candidates, func(candidate string) bool {
		value, _, _ := strings.Cut(candidate, "\t")
		return strings.HasSuffix(value, "/")
	}) {
		directive |= cobra.ShellCompDirectiveNoSpace
	}
	return directive
}

func flagPathKind(flag *pflag.Flag) string {
	if values := flag.Annotations["bootwright.path"]; len(values) == 1 {
		return values[0]
	}
	return ""
}

// completionResolve returns the candidates for the word being completed and,
// when that word is a flag's value, the flag it belongs to. The flag decides
// whether the shell may offer filesystem paths.
func completionResolve(root *cobra.Command, words []string, descriptions bool, catalog completionCatalog) ([]string, *pflag.Flag) {
	if len(words) == 0 {
		return nil, nil
	}
	completeWords, incompleteWord := words[:len(words)-1], words[len(words)-1]
	cmd := root
	helpMode := false
	flagUsed := false
	active := map[string]bool{}
	var awaiting *pflag.Flag
	for _, token := range completeWords {
		if awaiting != nil {
			awaiting = nil
			continue
		}
		if token == "--" {
			return nil, nil
		}
		if strings.HasPrefix(token, "-") {
			flagCommand := cmd
			if helpMode {
				flagCommand = root
			}
			flag, value, attached := completionFlag(flagCommand, token)
			if flag == nil {
				return nil, nil
			}
			flagUsed = true
			active[flag.Name] = true
			if attached && flag.NoOptDefVal == "true" {
				active[flag.Name], _ = strconv.ParseBool(value)
			}
			if flag.NoOptDefVal == "" && !attached {
				awaiting = flag
			}
			continue
		}
		if flagUsed {
			return nil, nil
		}
		if cmd == root && isHelpCommand(exactChild(root, token)) && !helpMode {
			helpMode = true
			continue
		}
		var next *cobra.Command
		for _, child := range cmd.Commands() {
			if !child.Hidden && child.Name() == token {
				next = child
				break
			}
		}
		if next == nil {
			return nil, nil
		}
		cmd = next
	}

	if awaiting != nil {
		return completionValues(awaiting, incompleteWord, "", catalog), awaiting
	}
	if strings.HasPrefix(incompleteWord, "-") {
		flagCommand := cmd
		if helpMode {
			flagCommand = root
		}
		if flag, value, attached := completionFlag(flagCommand, incompleteWord); flag != nil && attached {
			if completionConflict(flagCommand, active, flag.Name) {
				return nil, nil
			}
			return completionValues(flag, value, strings.TrimSuffix(incompleteWord, value), catalog), flag
		}
		var candidates []string
		for _, flag := range completionFlags(flagCommand) {
			if completionConflict(flagCommand, active, flag.Name) {
				continue
			}
			if !helpMode && !flagCommand.Runnable() && flagCommand.HasSubCommands() && flag.Shorthand != "h" {
				continue
			}
			for _, name := range []string{"--" + flag.Name, "-" + flag.Shorthand} {
				if name != "-" && strings.HasPrefix(name, incompleteWord) {
					candidates = append(candidates, completionDescription(name, flagHelp(flagCommand, flag), descriptions))
				}
			}
		}
		slices.Sort(candidates)
		return candidates, nil
	}
	if flagUsed {
		return nil, nil
	}
	var candidates []string
	for _, child := range cmd.Commands() {
		if !child.Hidden && strings.HasPrefix(child.Name(), incompleteWord) {
			candidates = append(candidates, completionDescription(child.Name(), child.Short, descriptions))
		}
	}
	slices.Sort(candidates)
	return candidates, nil
}

func completionConflict(command *cobra.Command, active map[string]bool, name string) bool {
	for _, relation := range specFor(command.Annotations["bootwright.command"]).relations {
		if !relation.requires && (name == relation.flag && active[relation.other] || name == relation.other && active[relation.flag]) {
			return true
		}
	}
	return false
}

func completionFlags(cmd *cobra.Command) []*pflag.Flag {
	flags := make(map[string]*pflag.Flag)
	collect := func(flag *pflag.Flag) {
		if !flag.Hidden && flag.Deprecated == "" && acceptsFlag(cmd.Annotations, flag.Name) {
			flags[flag.Name] = flag
		}
	}
	cmd.LocalNonPersistentFlags().VisitAll(collect)
	for parent := cmd; parent != nil; parent = parent.Parent() {
		parent.PersistentFlags().VisitAll(collect)
	}
	result := make([]*pflag.Flag, 0, len(flags))
	for _, flag := range flags {
		result = append(result, flag)
	}
	return result
}

func completionFlag(cmd *cobra.Command, token string) (*pflag.Flag, string, bool) {
	for _, flag := range completionFlags(cmd) {
		long := "--" + flag.Name
		if token == long || (flag.Shorthand != "" && token == "-"+flag.Shorthand) {
			return flag, "", false
		}
		if value, ok := strings.CutPrefix(token, long+"="); ok {
			return flag, value, true
		}
		if flag.Shorthand != "" {
			if value, ok := strings.CutPrefix(token, "-"+flag.Shorthand+"="); ok {
				return flag, value, true
			}
			if value, ok := strings.CutPrefix(token, "-"+flag.Shorthand); ok && value != "" && flag.NoOptDefVal == "" {
				return flag, value, true
			}
		}
	}
	return nil, "", false
}

func completionValues(flag *pflag.Flag, prefix, attached string, catalog completionCatalog) []string {
	if kind := flagPathKind(flag); kind != "" {
		if catalog.paths == nil {
			return nil
		}
		var candidates []string
		for _, value := range catalog.paths(kind, prefix) {
			candidates = append(candidates, attached+value)
		}
		slices.Sort(candidates)
		return slices.Compact(candidates)
	}
	values := flag.Annotations["bootwright.enum"]
	if flag.Value.Type() == "bool" {
		values = []string{"0", "1", "F", "FALSE", "False", "T", "TRUE", "True", "f", "false", "t", "true"}
	}
	var candidates []string
	for _, value := range values {
		if strings.HasPrefix(value, prefix) {
			candidates = append(candidates, attached+value)
		}
	}
	slices.Sort(candidates)
	return slices.Compact(candidates)
}

func completionDescription(candidate, description string, enabled bool) string {
	if !enabled || description == "" {
		return candidate
	}
	return candidate + "\t" + strings.Join(strings.Fields(description), " ")
}
