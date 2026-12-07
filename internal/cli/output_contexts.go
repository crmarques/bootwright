package cli

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func validContextSummary(summary contexts.Summary) bool {
	if damage := summary.Damage; damage != nil && (damage.Scope != contexts.ContextDamage || damage.Subject != summary.Name || damage.Code == "" || damage.Message == "" || damage.Exit == "") {
		return false
	}
	return summary.Name != "" && (summary.Mode == contexts.Ready || summary.Mode == contexts.Initializing || summary.Mode == contexts.Deleting)
}

func validAdmission(result *contexts.AdmissionResult) bool {
	return result != nil && (validContextSummary(result.Context) || result.Checked && result.Context.Name != "") && result.FilesCopied >= 0 && result.Counts.FilesSeen >= 0 && result.Counts.ObjectsDecoded >= 0
}

func validContextList(result *contexts.ListResult) bool {
	if result == nil {
		return false
	}
	for _, summary := range result.Contexts {
		if !validContextSummary(summary) {
			return false
		}
	}
	return true
}

func writeContextSummary(out io.Writer, summary contexts.Summary) error {
	var text display
	contextSummaryFields(&text, summary)
	return text.writeTo(out)
}

func contextSummaryFields(text *display, summary contexts.Summary) {
	text.section("")
	fields := []field{
		{Label: "Name", Value: summary.Name},
		{Label: "Mode", Value: string(summary.Mode), Tone: "state"},
		{Label: "Current", Value: contextCurrent(summary.Current)},
		{Label: "Input", Value: contextInput(summary.Configured)},
	}
	if damage := summary.Damage; damage != nil {
		text.fields(append(fields, field{Label: "Damage", Value: damage.Message}, field{Label: "Next", Value: damage.Exit})...)
		return
	}
	text.fields(append(fields, field{Label: "Next", Value: contextNext(summary), Tone: "command"})...)
}

// writeAdmission reports an admission. Its warnings appear once on standard
// error, so an update whose plan already showed them does not repeat them.
func writeAdmission(out, errOut io.Writer, update bool, result *contexts.AdmissionResult) error {
	if !result.Presented {
		if err := writeHumanDiagnostics(errOut, displayDiagnostics(result.Diagnostics)); err != nil {
			return err
		}
	}
	if result.Checked {
		var text display
		text.headline("OK", "Context definition accepted")
		input := "unchanged"
		switch {
		case result.InputChanged && update:
			input = "would replace the frozen input"
		case result.InputChanged:
			input = "would import the supplied input"
		case !update:
			input = "empty context"
		}
		text.fields(field{Label: "Name", Value: result.Context.Name}, field{Label: "Input", Value: input},
			field{Label: "Files seen", Value: strconv.Itoa(result.Counts.FilesSeen)},
			field{Label: "Objects decoded", Value: strconv.Itoa(result.Counts.ObjectsDecoded)})
		return text.writeTo(out)
	}
	action := "initialized"
	if update {
		action = "updated"
	}
	var text display
	if !result.InputChanged {
		if update {
			action = "unchanged"
		}
		text.headline("OK", "Context "+action)
		contextSummaryFields(&text, result.Context)
		return text.writeTo(out)
	}
	text.headline("OK", "Context "+action)
	contextSummaryFields(&text, result.Context)
	text.section("Admitted input")
	text.fields(
		field{Label: "Files copied", Value: strconv.Itoa(result.FilesCopied)},
		field{Label: "Files seen", Value: strconv.Itoa(result.Counts.FilesSeen)},
		field{Label: "Objects decoded", Value: strconv.Itoa(result.Counts.ObjectsDecoded)},
	)
	return text.writeTo(out)
}

func writeContextUse(out io.Writer, result *contexts.UseResult) error {
	var text display
	text.headline("OK", "Current context selected")
	contextSummaryFields(&text, result.Context)
	return text.writeTo(out)
}

func writeContextList(out io.Writer, result *contexts.ListResult) error {
	var text display
	if len(result.Contexts) == 0 {
		text.headline("OK", "No contexts")
		return text.writeTo(out)
	}
	summaries := slices.Clone(result.Contexts)
	slices.SortStableFunc(summaries, func(a, b contexts.Summary) int { return strings.Compare(a.Name, b.Name) })
	rows := make([][]string, 0, len(summaries))
	for _, summary := range summaries {
		rows = append(rows, []string{summary.Name, string(summary.Mode), contextCurrent(summary.Current), contextInput(summary.Configured)})
	}
	text.resourceTable([]string{"NAME", "MODE", "CURRENT", "INPUT"}, rows, tableStyle{Kind: "context", Identity: 0, States: []int{1}})
	unfinished := [][]string{}
	for _, summary := range summaries {
		if summary.OperationsUnreadable && summary.Unfinished == nil {
			unfinished = append(unfinished, []string{summary.Name, "unknown", "unreadable", "unknown", "unknown"})
		}
		if operation := summary.Unfinished; operation != nil {
			build := operation.Build
			if build == "" {
				build = "unrecorded"
			}
			unfinished = append(unfinished, []string{summary.Name, operation.Verb, operation.State, build, operation.Operation})
		}
	}
	if len(unfinished) != 0 {
		text.section("Unfinished operations")
		text.resourceTable([]string{"CONTEXT", "VERB", "STATE", "BUILD", "OPERATION"}, unfinished, tableStyle{Kind: "context", Identity: 0, States: []int{2}})
	}
	damaged := [][]string{}
	for _, summary := range summaries {
		if damage := summary.Damage; damage != nil {
			damaged = append(damaged, []string{summary.Name, damage.Entry, damage.Exit})
		}
	}
	if len(damaged) != 0 {
		text.section("Damaged contexts")
		text.resourceTable([]string{"CONTEXT", "ENTRY", "NEXT"}, damaged, tableStyle{Kind: "context", Identity: 0})
	}
	return text.writeTo(out)
}

func writeContextCurrent(out io.Writer, result *contexts.CurrentResult, short bool) error {
	if short {
		_, err := fmt.Fprintln(out, escapeDisplayLine(result.Context.Name))
		return err
	}
	return writeContextSummary(out, result.Context)
}

func writeContextDelete(out, errOut io.Writer, result *contexts.DeleteResult) error {
	if result.OrphansAbandoned {
		warning := diagnostic{Severity: "warning", Code: "context.orphaned", Message: "the objects this context owned were abandoned and are no longer managed"}
		if err := writeHumanDiagnostics(errOut, displayDiagnostics([]diagnostic{warning})); err != nil {
			return err
		}
	}
	var text display
	if result.Outcome == "detached" {
		text.headline("OK", "Context detached")
	} else {
		text.headline("OK", "Context deleted")
	}
	text.section("")
	fields := []field{
		{Label: "Name", Value: result.Name},
		{Label: "Current cleared", Value: strconv.FormatBool(result.CurrentCleared)},
	}
	if result.OrphansAbandoned {
		fields = append(fields, field{Label: "Orphans abandoned", Value: "true"})
	}
	if result.Outcome == "detached" {
		fields = append(fields, field{Label: "Directory", Value: "Left in place"})
	}
	if len(result.ReleasedReservations) != 0 {
		fields = append(fields, field{Label: "Reservations released", Value: strings.Join(result.ReleasedReservations, ", ")})
	}
	text.fields(fields...)
	if len(result.Abandoned) != 0 {
		text.section("Abandoned objects")
		rows := make([][]string, 0, len(result.Abandoned))
		for _, object := range result.Abandoned {
			rows = append(rows, []string{object.Life, object.Kind + "/" + object.Name})
		}
		text.resourceTable([]string{"Life", "Object"}, rows, tableStyle{Kind: "abandoned object", Identity: 1, States: []int{0}})
	}
	return text.writeTo(out)
}

func contextCurrent(selected bool) string {
	if selected {
		return "yes"
	}
	return "no"
}

func contextInput(configured bool) string {
	if configured {
		return "imported"
	}
	return "not imported"
}

func contextNext(summary contexts.Summary) string {
	switch summary.Mode {
	case contexts.Initializing:
		return "bootwright context init --name " + summary.Name
	case contexts.Deleting:
		return "bootwright context delete --name " + summary.Name + " --purge"
	}
	if !summary.Configured {
		return "bootwright context update --name " + summary.Name + " --input-dir <directory>"
	}
	return "bootwright status --context " + summary.Name
}
