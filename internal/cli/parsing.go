package cli

import (
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	maxArguments          = 1024
	maxArgumentBytes      = 16384
	maxTotalArgumentBytes = 1048576
)

func rawBounds(args []string) string {
	if len(args) > maxArguments {
		return "argument count exceeds the supported limit"
	}
	total := 0
	for _, arg := range args {
		if len(arg) > maxArgumentBytes {
			return "argument length exceeds the supported limit"
		}
		total += len(arg)
		if total > maxTotalArgumentBytes {
			return "total argument length exceeds the supported limit"
		}
	}
	return ""
}

type invocation struct {
	command    *cobra.Command
	arguments  []string
	helpTarget *cobra.Command
}

type resolutionError string

const (
	separatorNotAccepted    resolutionError = "separator is not accepted"
	unknownFlag             resolutionError = "unknown flag"
	flagNotAccepted         resolutionError = "flag is not accepted at this position"
	flagNotAcceptedHere     resolutionError = "flag is not accepted by this command"
	flagValueMissing        resolutionError = "flag value is missing"
	flagBeforeCommand       resolutionError = "global flags follow the command path"
	unknownCommand          resolutionError = "unknown command"
	localFlagNotInherited   resolutionError = "flag does not apply to the selected subcommand"
	commandResolutionFailed resolutionError = "command resolution failed"
	unknownHelpCommand      resolutionError = "unknown help command"
)

func (e resolutionError) Error() string { return string(e) }

type namedResolutionError struct {
	reason resolutionError
	name   string
}

func (e namedResolutionError) Error() string {
	return e.reason.Error() + ": " + strconv.Quote(e.name)
}

type canonicalRefusal struct{ spelling string }

func (e canonicalRefusal) Error() string {
	return flagBeforeCommand.Error() + ": " + e.spelling
}

func trustedResolutionMessage(err error) string {
	if correction, ok := err.(canonicalRefusal); ok {
		return correction.Error()
	}
	if named, ok := err.(namedResolutionError); ok {
		switch named.reason {
		case unknownFlag, unknownCommand, unknownHelpCommand:
			return named.Error()
		}
	}
	resolution, ok := err.(resolutionError)
	if ok {
		switch resolution {
		case separatorNotAccepted, unknownFlag, flagNotAccepted, flagNotAcceptedHere, flagValueMissing, unknownCommand,
			flagBeforeCommand, localFlagNotInherited, commandResolutionFailed, unknownHelpCommand:
			return resolution.Error()
		}
	}
	return "invalid command or flag syntax"
}

type localFlagOccurrence struct {
	owner      *cobra.Command
	start, end int
}

func resolveInvocation(root *cobra.Command, args []string) (invocation, error) {
	return resolveCommand(root, args, true)
}

func resolveCommand(root *cobra.Command, args []string, suggestCorrection bool) (invocation, error) {
	current := root
	var path, forwarded, helpPath []string
	var flagSpellings []string
	var localFlags []localFlagOccurrence
	operands := false
	pathComplete := false
	helpCommand := false
	flagsBeforePath := false
	var givenInherited []string
	failure := func(remaining []string, reason error) (invocation, error) {
		if flagsBeforePath {
			reason = flagBeforeCommand
		}
		arguments := argumentsForCommand(current, forwarded, localFlags)
		return invocation{command: current, arguments: append(arguments, remaining...)}, reason
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			if !hasPayload(current) || helpCommand {
				return failure(args[i:], separatorNotAccepted)
			}
			forwarded = append(forwarded, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" && !operands {
			flag, attached, err := commandFlag(root, current, arg)
			if err != nil {
				return failure(args[i:], err)
			}
			if root.PersistentFlags().Lookup(flag.Name) != nil {
				givenInherited = append(givenInherited, flag.Name)
			}
			start := len(forwarded)
			forwarded = append(forwarded, arg)
			flagSpellings = appendFlagSpelling(flagSpellings, flag, attached)
			if flag.NoOptDefVal == "" && !attached {
				if i+1 == len(args) {
					return failure(nil, flagValueMissing)
				}
				i++
				forwarded = append(forwarded, args[i])
			}
			if root.PersistentFlags().Lookup(flag.Name) == nil {
				localFlags = append(localFlags, localFlagOccurrence{owner: current, start: start, end: len(forwarded)})
			}
			continue
		}
		if helpCommand {
			flagsBeforePath = flagsBeforePath || len(flagSpellings) != 0
			helpPath = append(helpPath, arg)
			continue
		}
		if !pathComplete {
			if child := exactChild(current, arg); child != nil && !child.Hidden {
				flagsBeforePath = flagsBeforePath || len(flagSpellings) != 0
				current = child
				path = append(path, arg)
				helpCommand = isHelpCommand(child)
				continue
			}
			if !current.Runnable() {
				return failure(args[i:], namedResolutionError{unknownCommand, arg})
			}
		}
		forwarded = append(forwarded, arg)
		pathComplete = true
		if hasPayload(current) {
			operands = true
		}
	}
	for _, occurrence := range localFlags {
		if occurrence.owner != current {
			return failure(nil, localFlagNotInherited)
		}
	}
	if slices.ContainsFunc(givenInherited, func(name string) bool { return !acceptsFlag(current.Annotations, name) }) {
		return failure(nil, flagNotAcceptedHere)
	}
	command, remaining, err := root.Find(path)
	if err != nil || len(remaining) != 0 || command != current {
		return failure(nil, commandResolutionFailed)
	}
	result := invocation{command: command, arguments: forwarded}
	if helpCommand {
		if result.helpTarget, err = helpTarget(root, helpPath); err != nil {
			return failure(nil, err)
		}
	}
	if flagsBeforePath {
		if suggestCorrection {
			return result, canonicalCommandRefusal(root, result, path, helpPath, forwarded, flagSpellings)
		}
		return result, flagBeforeCommand
	}
	return result, nil
}

func argumentsForCommand(current *cobra.Command, forwarded []string, localFlags []localFlagOccurrence) []string {
	arguments := append([]string(nil), forwarded...)
	for i := len(localFlags) - 1; i >= 0; i-- {
		occurrence := localFlags[i]
		if occurrence.owner != current {
			arguments = append(arguments[:occurrence.start], arguments[occurrence.end:]...)
		}
	}
	return arguments
}

func commandFlag(root, current *cobra.Command, argument string) (*pflag.Flag, bool, error) {
	flag, attached := tokenFlag(root, current, argument)
	switch {
	case flag != nil:
		return flag, attached, nil
	case knownFlag(current, argument):
		return nil, false, flagNotAccepted
	case knownFlag(root, argument):
		return nil, false, flagNotAcceptedHere
	}
	name, _, _ := strings.Cut(argument, "=")
	if !strings.HasPrefix(argument, "--") {
		name = argument[:2]
	}
	return nil, false, namedResolutionError{unknownFlag, name}
}

func appendFlagSpelling(spellings []string, flag *pflag.Flag, attached bool) []string {
	shown := "--" + flag.Name
	if flag.NoOptDefVal == "" {
		return append(spellings, shown, "<value>")
	}
	if attached {
		shown += "=<value>"
	}
	return append(spellings, shown)
}

func canonicalCommandRefusal(root *cobra.Command, original invocation, path, helpPath, forwarded, flagSpellings []string) error {
	moved := slices.Concat(path, helpPath, forwarded)
	corrected, err := resolveCommand(root, moved, false)
	if err != nil || corrected.command != original.command || corrected.helpTarget != original.helpTarget {
		return flagBeforeCommand
	}
	shown := slices.Concat([]string{"bootwright"}, path, helpPath, flagSpellings)
	return canonicalRefusal{spelling: strings.Join(shown, " ")}
}

func helpTarget(root *cobra.Command, path []string) (*cobra.Command, error) {
	target := root
	for _, token := range path {
		target = exactChild(target, token)
		if target == nil || target.Hidden {
			return nil, namedResolutionError{unknownHelpCommand, token}
		}
	}
	return target, nil
}

func syntaxJSON(command *cobra.Command, args []string) bool {
	return structuredFormat(syntaxFormat(command, args))
}

func syntaxFormat(command *cobra.Command, args []string) string {
	output := "text"
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if !strings.HasPrefix(args[i], "-") {
			if hasPayload(command) {
				break
			}
			continue
		}
		flag, attached := tokenFlag(command.Root(), command, args[i])
		if flag == nil {
			continue
		}
		value := ""
		if attached {
			_, value, _ = strings.Cut(args[i], "=")
			if !strings.Contains(args[i], "=") && strings.HasPrefix(args[i], "-o") {
				value = args[i][2:]
			}
		}
		if flag.NoOptDefVal == "" && !attached {
			if i+1 < len(args) {
				i++
				value = args[i]
			}
		}
		if flag.Name == "output" {
			output = value
		}
	}
	return output
}

func tokenFlag(root, current *cobra.Command, token string) (*pflag.Flag, bool) {
	if strings.HasPrefix(token, "--") {
		name, _, attached := strings.Cut(token[2:], "=")
		if flag := root.PersistentFlags().Lookup(name); flag != nil && acceptsFlag(current.Annotations, name) {
			return flag, attached
		}
		return current.LocalNonPersistentFlags().Lookup(name), attached
	}
	if len(token) < 2 {
		return nil, false
	}
	short := token[1:2]
	flag := root.PersistentFlags().ShorthandLookup(short)
	if flag == nil {
		flag = current.LocalNonPersistentFlags().ShorthandLookup(short)
	}
	if flag == nil {
		return nil, false
	}
	if len(token) == 2 {
		return flag, false
	}
	if token[2] == '=' || short == "f" || short == "o" {
		return flag, true
	}
	return nil, false
}

func hasPayload(command *cobra.Command) bool {
	return command.Annotations["bootwright.payload"] == "true"
}

func knownFlag(command *cobra.Command, token string) bool {
	if flag, _ := tokenFlag(command.Root(), command, token); flag != nil {
		return true
	}
	for _, child := range command.Commands() {
		if !child.Hidden && knownFlag(child, token) {
			return true
		}
	}
	return false
}
