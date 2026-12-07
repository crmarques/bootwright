package cli

import (
	"context"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func logsCommandSpec() commandSpec {
	return available(commandSpec{path: "logs", results: []jsonResult{logsResult{}, logsOutputResult{}}, render: renderLogs(), validate: validateLogsFlags, operandRemedy: logsOperandRemedy, example: "--context lab --follow", invoke: Services.invokeLogs, short: "Show a context's operation events and retained adapter output",
		flags: []flagSpec{
			stringFlag("operation", "Select an operation by its op- ID (default: the current operation)"),
			stringFlag("step", "Keep one step by plan number or ID, or select its output with --raw"),
			boolFlag("raw", "Print the step's newest retained adapter output instead of events"),
			stringFlag("attempt", "Print attempt N's output with --raw (default: the newest)"),
			stringFlag("resolution", "Print resolution M of --attempt N's output with --raw"),
			boolFlag("tools", "Follow operation logs, including supported installer progress"),
			boolFlag("follow", "Stream new events and running blocks' output until the operation, run or install ends"),
			stringFlag("run", "Print a bounded run's output, named run-NNNNNN"),
			optionalValueFlag("install", logview.NewestInstall, "Print the newest install's output, or one named as --install=install-NNNNNN"),
		},
		long: "Render the events of a context's current operation, or of --operation, as lines oldest first: the operation log merged with every attempt log." +
			" --step selects a step by plan number or ID; --raw prints that step's newest retained adapter output instead, or attempt N's with --attempt. --resolution M selects that attempt's resolution output." +
			" --follow streams operation events, running blocks' output and safe OpenShift installer and cephadm bootstrap progress until the operation ends." +
			" --tools is another way to follow an operation." +
			" --run prints a bounded run's output and --install the host's newest install output, or one named as --install=install-NNNNNN; either follows with --follow." +
			" Text output escapes every line for the terminal; JSON and YAML carry the exact output bytes. --detail full prints each event's full UTC timestamp. It reads under short shared locks and never holds a lease an apply waits on."})
}

type LogsService interface {
	Show(context.Context, logview.Selection) (*logview.Result, error)
	Follow(context.Context, logview.Selection, logview.Sink) (*logview.Summary, error)
}

func (s Services) invokeLogs(ctx context.Context, values *requestValues, _ []string) (commandResult, error) {
	if s.Logs == nil {
		return commandResult{}, errMissingService
	}
	selection := logview.Selection{
		Context: values.text("context"), Operation: values.text("operation"), Block: values.text("step"),
		Raw: values.boolean("raw"), Tools: values.boolean("tools"), Run: values.text("run"), Install: values.text("install"),
		FullTimes: stringValue(values.flags, "detail") == "full",
	}
	selection.Attempt = logNumber(values.flags, "attempt")
	selection.Resolution = logNumber(values.flags, "resolution")
	if values.boolean("follow") || selection.Tools {
		summary, err := invokeResult(ctx, values, selection, func(ctx context.Context, selection logview.Selection) (*logview.Summary, error) {
			return s.Logs.Follow(ctx, selection, newLogsPresenter(s.logOutput))
		})
		return commandResult{logsFollow: summary}, err
	}
	result, err := invokeResult(ctx, values, selection, s.Logs.Show)
	return commandResult{logs: result}, err
}

func validateLogsFlags(command *cobra.Command) string {
	flags := command.Flags()
	selection := logview.Selection{Context: stringValue(flags, "context"), Operation: stringValue(flags, "operation"), Block: stringValue(flags, "step"),
		Raw: boolValue(flags, "raw"), Tools: boolValue(flags, "tools"), Run: stringValue(flags, "run"), Install: stringValue(flags, "install")}
	selection.Attempt = logNumber(flags, "attempt")
	selection.Resolution = logNumber(flags, "resolution")
	if err := logview.Validate(selection); err != nil {
		if reported := diagnostics.Of(err); len(reported) == 1 {
			return reported[0].Message
		}
		return err.Error()
	}
	switch follow := boolValue(flags, "follow") || selection.Tools; {
	case follow && selection.Raw:
		return "--follow streams events and output as they are written; --raw reads one whole output"
	case selection.Tools && selectedStructured(command):
		return "--tools streams lines and has no " + structuredLabel(command) + " form; drop the streaming flags or --output"
	case follow && selectedStructured(command):
		return "--follow streams lines and has no " + structuredLabel(command) + " form; drop --follow or --output"
	}
	return ""
}

func logNumber(flags *pflag.FlagSet, name string) int {
	if !flags.Changed(name) {
		return 0
	}
	value := stringValue(flags, name)
	if number, err := strconv.Atoi(value); err == nil && number > 0 && strconv.Itoa(number) == value {
		return number
	}
	return -1
}

func logsOperandRemedy(flags *pflag.FlagSet) string {
	operands := flags.Args()
	if len(operands) != 1 || stringValue(flags, "install") != logview.NewestInstall || !strings.HasPrefix(operands[0], "install-") ||
		logview.Validate(logview.Selection{Install: operands[0]}) != nil {
		return ""
	}
	return "--install takes its value after =; write --install=" + operands[0]
}

type logsHint struct {
	Context, Operation, Run, Install string
	Running                          bool
}

func logsCommand(hint logsHint) string {
	var command string
	switch {
	case hint.Install != "":
		command = logview.Command(operationstore.OutputRef{Kind: operationstore.OutputInstall, Install: hint.Install}, "")
	case !dnsLabel(hint.Context):
		return ""
	case hint.Run != "":
		command = logview.Command(operationstore.OutputRef{Kind: operationstore.OutputRun, Run: hint.Run}, hint.Context)
	case hint.Running:
		command, hint.Operation = "bootwright logs --context "+hint.Context, ""
	case hint.Operation != "":
		command = "bootwright logs --context " + hint.Context + " --operation " + hint.Operation
	default:
		return ""
	}
	if command == "" || hint.Run == "" && hint.Install == "" && logview.Validate(logview.Selection{Context: hint.Context, Operation: hint.Operation}) != nil {
		return ""
	}
	if hint.Running {
		command += " --follow"
	}
	return command
}

const followLabel = "Follow"

func logFields(location string, hint logsHint) []field {
	if location == "" {
		return nil
	}
	fields := []field{{Label: logLocationLabel, Value: location, Tone: "path"}}
	if command := logsCommand(hint); command != "" {
		fields = append(fields, field{Label: followLabel, Value: command, Tone: "command"})
	}
	return fields
}
