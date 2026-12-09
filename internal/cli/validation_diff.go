package cli

import (
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/spf13/cobra"
)

func validateDiffFlags(command *cobra.Command) string {
	if stringValue(command.Flags(), "tool") != "" && selectedStructured(command) {
		return "--tool requires --output text"
	}
	return ""
}

func validateHistoryFlags(command *cobra.Command) string {
	flags := command.Flags()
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
