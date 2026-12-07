package contexts

import (
	"errors"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// AbsentContext refuses a named context the store does not hold, whether the
// name was given or read from the selection.
func AbsentContext(name string) error {
	return diagnostics.NewFailureWithRemediation("context.state", "context "+name+" does not exist", "",
		"create it with bootwright context init --name "+name+", or select an existing one with bootwright context use --name <context>; bootwright context list names them")
}

func NoSelection() error {
	return diagnostics.NewFailureWithRemediation("context.state", "no current context is selected", "",
		"select one with bootwright context use --name <context>, or create one with bootwright context init --name <context>")
}

func MissingInput(name string) error {
	return diagnostics.NewFailureWithRemediation("context.input", "context "+name+" has no desired state", "",
		"import it with bootwright context update --name "+name+" --input-dir <dir>")
}

// NotReady refuses a context an init or a deletion left unfinished, naming
// the command that finishes it.
func NotReady(record Record) error {
	if record.Mode == Initializing {
		return diagnostics.NewFailureWithRemediation("context.state", "context "+record.Name+" is still initializing: an earlier init did not finish", "",
			"finish it with bootwright context init --name "+record.Name+" and its original Context file, from any input directory, or discard it with bootwright context delete --name "+record.Name+" --purge")
	}
	return diagnostics.NewFailureWithRemediation("context.state", "context "+record.Name+" is being deleted", "",
		"finish the deletion with bootwright context delete --name "+record.Name+" --purge")
}

// AlreadyExists refuses an init over a name the store holds; an initializing
// name is the init's own to resume, so it never reaches this refusal.
func AlreadyExists(record Record) error {
	if record.Mode == Deleting {
		return diagnostics.NewFailureWithRemediation("context.state", "context "+record.Name+" is being deleted", "",
			"finish the deletion with bootwright context delete --name "+record.Name+" --purge, then repeat the init")
	}
	return diagnostics.NewFailureWithRemediation("context.state", "context "+record.Name+" already exists", "",
		"replace its input with bootwright context update --name "+record.Name+" --input-dir <dir>, or delete it with bootwright context delete --name "+record.Name+" --purge")
}

// IncompleteOperation names the way to take the frozen plan back and locate its registering build.
func IncompleteOperation(name string) error {
	return diagnostics.NewFailureWithRemediation("context.state", "context "+name+" has an incomplete operation, which continues from the input it froze", "",
		"take back what it owns with bootwright destroy --context "+name+", which plans from the frozen plan, or continue it with the build that registered it, which bootwright context list names, then repeat the update")
}

func heldCause(name string, held Disposition) (string, string, bool) {
	current := held.Current
	switch held.Hold {
	case HoldInterrupted, HoldFailed, HoldUnknown:
		reads := current.State
		if current.State == "running" {
			reads = "running at read time, interrupted or between two of its transactions"
		}
		return "context " + name + "'s " + current.Verb + " " + current.Operation + " is " + reads + ", and a change would alter the input it continues from",
			"bootwright status --context " + name + " names the command that continues or resolves it, or bootwright destroy --context " + name + " takes back what it owns", true
	case HoldFinalizationOwed:
		return "context " + name + "'s " + current.Verb + " " + current.Operation + " completed and its finalization is owed, or a later apply had not registered at read time",
			"bootwright " + current.Verb + " --context " + name + " finishes it without effects, and an apply over a changed input then also plans the change", true
	case HoldStagedReleasing:
		return "context " + name + "'s staged destroy " + current.Operation + " completed and the controller record still marks its host reservations releasing",
			"bootwright status --context " + name + " says whether its finalization is owed and names the step that finishes it", true
	case HoldUnregistered:
		return "an apply of context " + name + " had not registered an operation at read time and the context holds what it reserved; a command between its transactions reads the same",
			"bootwright destroy --context " + name + " releases what it reserved, or, where destroy refuses operation records no index names, bootwright context delete --name " + name + " --purge --allow-orphans abandons them", true
	}
	return "", "", false
}

func heldUpdate(name string, held Disposition) error {
	cause, remedy, named := heldCause(name, held)
	if !named {
		return IncompleteOperation(name)
	}
	return diagnostics.NewFailureWithRemediation("context.state", cause, "", remedy+", then repeat the update")
}

func heldDeletion(name string, held Disposition, owned []OwnedObject) error {
	cause, remedy, named := heldCause(name, held)
	if !named {
		return orphanRefusal(name, owned)
	}
	message := cause + "; deleting it would orphan what it owns"
	if list := DescribeOwnedObjects(name, owned); list != "" {
		message += ". The inventory names " + list
	}
	return UnsafeDeleteWithRemediation(message,
		remedy+", then repeat the deletion; where the records refuse, abandon what it owns with bootwright context delete --name "+name+" --purge --allow-orphans")
}

// absentWhenEmpty reports a store that holds no context yet as the absence of
// the one name the command was asked for.
func absentWhenEmpty(err error, name string) error {
	if errors.Is(err, ErrNoContexts) {
		return AbsentContext(name)
	}
	return err
}

// selectionNotUpdated keeps the selection store's own diagnosis of a created
// context it could not select.
func selectionNotUpdated(name string, err error) error {
	cause := err.Error()
	if reported := diagnostics.Of(err); len(reported) != 0 {
		cause = reported[0].Message
	}
	return diagnostics.NewFailureWithRemediation("context.state", "context "+name+" was created, but the current selection could not be updated: "+cause, "",
		"select it with bootwright context use --name "+name)
}

// reshapeFailure rewrites each diagnostic a refusal carries and keeps every
// other error as it is.
func reshapeFailure(err error, change func(*diagnostics.Diagnostic)) error {
	var failure *diagnostics.Failure
	if !errors.As(err, &failure) {
		return err
	}
	reported := diagnostics.Of(err)
	for index := range reported {
		change(&reported[index])
	}
	return &diagnostics.Failure{Diagnostics: reported, Usage: failure.Usage}
}

// ErrNoContexts marks a store that holds no context yet. A repository's
// refusal matches it with errors.Is and reports the NoContexts diagnostic; a
// caller that knows the name it was asked for reports AbsentContext for that
// name instead.
var ErrNoContexts = errors.New("no context exists on this host yet")

func NoContexts() error {
	return diagnostics.NewFailureWithRemediation("context.state", "no context exists on this host yet", "",
		"create one with bootwright context init --name <name>")
}

// ErrUnreadableEvidence marks the guard's refusal of mutation evidence it
// cannot read: missing, corrupt or unsupported. A guard's refusal matches it
// with errors.Is. Nothing then proves what the context owns, so only the
// explicit orphan acknowledgement deletes it, and it cannot list what it
// abandons.
var ErrUnreadableEvidence = errors.New("context mutation evidence is missing, corrupt or unsupported")

var ErrForeignOperationEvidence = errors.New("context operation evidence belongs to another owner")

// unreadableEvidenceRefusal is an update's or a default deletion's refusal
// over evidence the guard cannot read, naming the one exit that remains.
func unreadableEvidenceRefusal(code, name string, cause error) error {
	if reported := diagnostics.Of(cause); len(reported) == 1 && reported[0].Remediation != "" {
		return diagnostics.NewFailureWithRemediation(code, reported[0].Message, "", reported[0].Remediation)
	}
	return diagnostics.NewFailureWithRemediation(code,
		"the mutation evidence of context "+name+" is missing, corrupt or unsupported, so nothing proves what it owns", "",
		"review its records with bootwright status --context "+name+", then abandon whatever it owns with bootwright context delete --name "+name+" --purge --allow-orphans")
}

// orphanRefusal is a default deletion's refusal of a context whose evidence
// still attributes objects to it, naming status as their inventory.
func orphanRefusal(name string, owned []OwnedObject) error {
	message := "context " + name + " still owns realized objects; deleting it would orphan them"
	if list := DescribeOwnedObjects(name, owned); list != "" {
		message += ". The inventory names " + list
	}
	return UnsafeDeleteWithRemediation(message,
		"review them with bootwright status --context "+name+" and bootwright diff --context "+name+
			", which also lists what the selected input no longer declares, then remove them with bootwright destroy --context "+name+
			"; where that destroy refuses over damaged records, abandon them with bootwright context delete --name "+name+" --purge --allow-orphans")
}

func AddedInput(apply string) string {
	return "changed since " + apply + "; bootwright apply adds it to that apply without running any of its blocks"
}

func AddedInputWarning(name, apply string) diagnostics.Diagnostic {
	return warning(contextInputAdded, AddedInput(apply)+"; this predicts that admission without proving the custody of the material the added instances borrow, which bootwright diff --context "+
		name+" --observe and the apply prove", "run bootwright apply --context "+name)
}

func keptInputWarning(name string, kept KeptInputChange) diagnostics.Diagnostic {
	trimmed := "context " + name + " rests trimmed by the staged destroy " + kept.Removal + ", and "
	switch {
	case kept.Unchecked != "":
		return warning(contextRestoreUnchecked, trimmed+"the restoring apply's comparison of this input could not run: "+kept.Unchecked,
			"review the restore with bootwright apply --dry-run --context "+name)
	case len(kept.Released) != 0:
		settle := "the next apply restores the steps it declares again and releases " + strings.Join(kept.Released, ", ") + " for good"
		if kept.Empty {
			settle = "the next apply settles: it runs no step, releases " + strings.Join(kept.Released, ", ") + " and ends the trimmed state for good once confirmed in a terminal"
		}
		return warning(contextInputSettles, trimmed+"this input drops what it took back, so "+settle,
			"review it with bootwright apply --dry-run --context "+name+", then run bootwright apply --context "+name)
	case kept.Uncarried != "":
		return warning(contextInputChangesKept, trimmed+"this input "+kept.Uncarried+", which no step the restoring apply re-creates carries out, so the restoring apply refuses it", kept.Remedy)
	case len(kept.Added) != 0:
		return warning(contextInputChangesKept, trimmed+"this input declares steps no staged destroy took back: "+strings.Join(kept.Added, ", ")+
			"; the restoring apply refuses them, since it re-creates only what one took back", kept.Remedy)
	}
	return warning(contextInputChangesKept, trimmed+"this input would change the steps it kept: "+
		strings.Join(kept.Steps, ", ")+"; the restoring apply refuses it until they are taken back", kept.Remedy)
}

// appliedInputWarning is the warning of changed input over a completed apply,
// which apply refuses until a destroy takes back what that apply owns.
func appliedInputWarning(name string) diagnostics.Diagnostic {
	return warning(contextInputChanged, "context "+name+" holds a completed apply, and apply refuses changed desired state until what that apply owns is taken back; importing the original files again does not undo this update, because they become a new revision apply refuses the same way",
		"take it back with bootwright destroy --context "+name+", then run bootwright apply --context "+name)
}
