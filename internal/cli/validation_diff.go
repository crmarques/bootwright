package cli

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/spf13/cobra"
)

func validateDiffFlags(command *cobra.Command) string {
	flags := command.Flags()
	if boolValue(flags, "update-policy") {
		switch {
		case boolValue(flags, "observe"):
			return "--update-policy conflicts with --observe"
		case boolValue(flags, "exit-code"):
			return "--update-policy conflicts with --exit-code"
		case stringValue(flags, "output-dir") != "":
			return "--update-policy conflicts with --output-dir"
		case stringValue(flags, "tool") != "":
			return "--update-policy conflicts with --tool"
		}
	}
	if stringValue(flags, "tool") == "" {
		return ""
	}
	switch {
	case stringValue(flags, "output-dir") != "":
		return "--tool conflicts with --output-dir"
	case selectedStructured(command):
		return "--tool requires --output text"
	}
	return ""
}

func validateStatusFlags(command *cobra.Command) string {
	flags := command.Flags()
	if !boolValue(flags, "history") {
		for _, flag := range []string{"history-cursor", "operation", "failed"} {
			if flags.Changed(flag) {
				return "--" + flag + " requires --history"
			}
		}
		return ""
	}
	if boolValue(flags, "paths") {
		return "--history conflicts with --paths"
	}
	if flags.Changed("operation") && !reconciliation.ValidOperationID(stringValue(flags, "operation")) {
		return "--operation names an operation as op- and 32 lowercase hexadecimal digits"
	}
	return ""
}

func (r *Runner) diffToolRefusal(command *cobra.Command) string {
	if stringValue(command.Flags(), "tool") == "" {
		return ""
	}
	if columns := r.config.Presentation.Columns; columns == nil || columns() <= 0 {
		return "--tool requires a terminal on standard output"
	}
	return ""
}
