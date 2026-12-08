package contexts

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/availability"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type Service struct {
	reader     DirectoryReader
	compiler   Compiler
	repository Repository
	guard      ContextMutationGuard
	confirmer  confirm.Confirmer
	options    Options
}

func New(reader DirectoryReader, compiler Compiler, repository Repository, guard ContextMutationGuard, confirmer confirm.Confirmer, options ...Options) Service {
	s := Service{reader: reader, compiler: compiler, repository: repository, guard: guard, confirmer: confirm.Required(confirmer)}
	if len(options) != 0 {
		s.options = options[0]
	}
	return s
}

var namePattern = regexp.MustCompile(`^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$`)

func (s Service) ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.repository == nil {
		return availability.ErrNotImplemented
	}
	return nil
}

func validName(name string) error {
	if _, ok := api.ParseContextName(name); !ok {
		return StateError("context name must be a lowercase DNS label of at most 63 characters")
	}
	return nil
}

func summary(r Record, selected Selection) Summary {
	return Summary{Name: r.Name, Mode: r.Mode, Current: r.Name == selected.Name, Configured: r.Revision != ""}
}

func commitRegistry(ctx context.Context, tx Transaction, reg Registry) error {
	reg.Contexts = slices.Clone(reg.Contexts)
	slices.SortFunc(reg.Contexts, func(a, b Record) int { return strings.Compare(a.Name, b.Name) })
	return tx.Commit(ctx, reg)
}

func findRecord(reg Registry, name string) int {
	return slices.IndexFunc(reg.Contexts, func(r Record) bool { return r.Name == name })
}

func (s Service) disposition(ctx context.Context, tx Transaction, name string) (Disposition, error) {
	if s.guard == nil {
		return Disposition{}, StateError("context mutation guard is not configured")
	}
	data, err := tx.MutationState(ctx, name)
	if err != nil {
		return Disposition{}, err
	}
	current, err := tx.CurrentOperation(ctx, name)
	if canceled := ctx.Err(); canceled != nil {
		return Disposition{}, canceled
	}
	if errors.Is(err, ErrForeignOperationEvidence) {
		return Disposition{}, err
	}
	if err != nil {
		current = &CurrentOperation{}
	}
	result, err := s.guard.Check(ctx, data, current)
	if canceled := ctx.Err(); canceled != nil {
		return Disposition{}, canceled
	}
	return result, err
}

// confirmPresented asks the ordinary confirmation only after the presenter has
// shown what the command changes, immediately before the prompt, and never
// asks without showing it. It reports whether the plan was shown.
func (s Service) confirmPresented(ctx context.Context, skip bool, asked confirm.Question, present func(Presenter) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if skip {
		return false, nil
	}
	if s.options.Presenter == nil {
		return false, StateError("context plan presentation is not configured")
	}
	if err := present(s.options.Presenter); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	if err := confirm.Required(s.confirmer).Confirm(ctx, asked); err != nil {
		return true, err
	}
	return true, ctx.Err()
}

func selectionFor(record Record) Selection {
	return Selection{Version: SelectionVersion, Name: record.Name}
}

func (s Service) selection(ctx context.Context) (Selection, error) {
	if s.options.Selection == nil {
		return Selection{}, StateError("current context selection is not configured")
	}
	return s.options.Selection.Read(ctx)
}

func readyRecord(reg Registry, name string) (Record, error) {
	index := findRecord(reg, name)
	if index < 0 {
		return Record{}, AbsentContext(name)
	}
	record := reg.Contexts[index]
	if record.Mode != Ready {
		return Record{}, NotReady(record)
	}
	return record, nil
}

func (s Service) Init(ctx context.Context, request InitRequest) (*AdmissionResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if err := validName(request.Name); err != nil {
		return nil, err
	}
	if !request.Check && (s.options.Selection == nil || s.options.InitializeSecrets == nil) {
		return nil, StateError("context selection or secret initialization is not configured")
	}
	admitted, err := s.admitInputs(ctx, request.Name, request.InputFile, request.InputDirectory)
	if err != nil {
		return nil, err
	}
	config := DefaultConfiguration(request.Name)
	if admitted.config != nil {
		config = *admitted.config
	} else if err := s.validateConfiguration(ctx, config); err != nil {
		return nil, err
	}
	sources, environment, report := admitted.sources, admitted.environment, admitted.report
	if request.Check {
		err := s.repository.Inspect(ctx, "", func(tx Transaction) error {
			reg := tx.Registry()
			if index := findRecord(reg, request.Name); index >= 0 {
				record := reg.Contexts[index]
				if record.Mode != Ready {
					return NotReady(record)
				}
				return AlreadyExists(record)
			}
			return nil
		})
		if err != nil && !errors.Is(err, ErrNoContexts) {
			return nil, err
		}
		result := admissionResult(Record{Name: request.Name}, Selection{}, sources, report)
		result.Checked, result.FilesCopied = true, 0
		return result, nil
	}
	var result *AdmissionResult
	err = s.repository.Transact(ctx, true, slices.Clone(sources.Roots), func(tx Transaction) error {
		reg := tx.Registry()
		if index := findRecord(reg, request.Name); index >= 0 && reg.Contexts[index].Mode != Initializing {
			return AlreadyExists(reg.Contexts[index])
		}
		record, err := tx.Reserve(ctx, request.Name, environment, config.Canonical())
		if err != nil {
			return err
		}
		record.EnvironmentDirectory = environment
		if err := tx.InitializeSecrets(ctx, record.Name, func(area secretstore.Area) error {
			return s.options.InitializeSecrets(ctx, record, area)
		}); err != nil {
			return err
		}
		if report != nil {
			record.Revision, err = tx.Publish(ctx, record.Name, environment, sources, SelectionSummary{})
			if err != nil {
				return err
			}
		}
		record.Mode = Ready
		reg = tx.Registry()
		index := findRecord(reg, record.Name)
		if index < 0 {
			return StateError("context reservation did not publish its initializing record")
		}
		reg.Contexts[index] = record
		if err := commitRegistry(ctx, tx, reg); err != nil {
			return err
		}
		result = admissionResult(record, selectionFor(record), sources, report)
		if err := s.options.Selection.Write(ctx, selectionFor(record)); err != nil {
			return selectionNotUpdated(record.Name, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, StateError("context publication returned no result")
	}
	return result, nil
}

func admissionResult(record Record, selected Selection, sources desiredstate.Sources, report *compilation.Report) *AdmissionResult {
	result := &AdmissionResult{Context: summary(record, selected), FilesCopied: len(sources.Files), InputChanged: report != nil}
	if report != nil {
		result.Counts = report.Counts
		result.Diagnostics = slices.Clone(report.Diagnostics)
	}
	return result
}

func (s Service) Update(ctx context.Context, request UpdateRequest) (*AdmissionResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if err := validName(request.Name); err != nil {
		return nil, err
	}
	if request.InputFile == "" && request.InputDirectory == "" {
		return nil, ConfigurationError("context update requires --file or --input-dir")
	}
	var selected Selection
	if !request.Check {
		var err error
		selected, err = s.selection(ctx)
		if err != nil {
			return nil, err
		}
	}
	admitted, err := s.admitInputs(ctx, request.Name, request.InputFile, request.InputDirectory)
	if err != nil {
		return nil, err
	}
	if admitted.report != nil && s.options.AddsTo != nil {
		admitted.addsTo = s.options.AddsTo(ctx, request.Name, admitted.sources)
	}
	if admitted.report != nil && s.options.KeptChanges != nil {
		admitted.kept = s.options.KeptChanges(ctx, request.Name, admitted.sources)
	}
	if request.Check {
		decision, err := s.inspectUpdate(ctx, request, admitted)
		if err != nil {
			return nil, absentWhenEmpty(err, request.Name)
		}
		result := admissionResult(decision.record, Selection{}, admitted.sources, admitted.report)
		result.Checked, result.FilesCopied = true, 0
		result.InputChanged = admitted.report != nil && !decision.unchanged
		if result.InputChanged {
			result.Diagnostics = decision.warnings
		}
		return result, nil
	}
	var presented *updateDecision
	if !request.SkipConfirmation && admitted.report != nil {
		if presented, err = s.confirmUpdate(ctx, request, admitted); err != nil {
			return nil, absentWhenEmpty(err, request.Name)
		}
	}
	var result *AdmissionResult
	err = s.repository.Transact(ctx, false, slices.Clone(admitted.sources.Roots), func(tx Transaction) error {
		var err error
		result, err = s.updateUnder(ctx, tx, request, selected, admitted, presented)
		return err
	})
	if err != nil {
		return nil, absentWhenEmpty(err, request.Name)
	}
	if result == nil {
		return nil, StateError("update returned no result")
	}
	return result, nil
}

type updateDecision struct {
	record    Record
	unchanged bool
	warnings  []diagnostics.Diagnostic
	plan      UpdatePlan
}

func (s Service) inspectUpdate(ctx context.Context, request UpdateRequest, admitted admittedInput) (updateDecision, error) {
	var decided updateDecision
	err := s.repository.Inspect(ctx, "", func(tx Transaction) error {
		var err error
		decided, err = s.decideUnder(ctx, tx, request, admitted)
		return err
	})
	return decided, err
}

func (s Service) confirmUpdate(ctx context.Context, request UpdateRequest, admitted admittedInput) (*updateDecision, error) {
	decided, err := s.inspectUpdate(ctx, request, admitted)
	if err != nil {
		return nil, err
	}
	if decided.unchanged {
		return &decided, nil
	}
	if _, err := s.confirmPresented(ctx, false, confirm.Question{Kind: confirm.UpdateContext, Context: decided.record.Name}, func(presenter Presenter) error {
		return presenter.PresentUpdate(ctx, decided.plan)
	}); err != nil {
		return nil, err
	}
	return &decided, nil
}

func (s Service) decideUnder(ctx context.Context, tx Transaction, request UpdateRequest, admitted admittedInput) (updateDecision, error) {
	reg := tx.Registry()
	record, err := readyRecord(reg, request.Name)
	if err != nil {
		return updateDecision{}, err
	}
	if admitted.config != nil {
		if err := sameConfiguration(ctx, tx, record.Name, *admitted.config); err != nil {
			return updateDecision{}, err
		}
	}
	decided := updateDecision{record: record}
	if admitted.report == nil {
		return decided, nil
	}
	if decided.unchanged, decided.warnings, err = s.decideUpdate(ctx, tx, reg, record, admitted); err != nil {
		return updateDecision{}, err
	}
	if !decided.unchanged {
		decided.plan = UpdatePlan{
			Context: record.Name, InputDirectory: admitted.sources.Roots[0], InputFile: admitted.file,
			FilesCopied: len(admitted.sources.Files),
			Counts:      admitted.report.Counts, Diagnostics: slices.Clone(decided.warnings),
		}
	}
	return decided, nil
}

func changedWhileConfirming(name, action string) error {
	return StateErrorWithRemediation("context "+name+" changed while its "+action+" was being confirmed",
		"repeat the command, which presents what it now changes")
}

// updateUnder is the update under the root lock: it compares the Context
// configuration, decides the input update, and publishes changed input once
// its plan was presented and confirmed. Input equal to the selected revision
// keeps that revision, publishing nothing and asking nothing.
func (s Service) updateUnder(ctx context.Context, tx Transaction, request UpdateRequest, selected Selection, admitted admittedInput, presented *updateDecision) (*AdmissionResult, error) {
	decided, err := s.decideUnder(ctx, tx, request, admitted)
	if err != nil {
		return nil, err
	}
	if presented != nil && !reflect.DeepEqual(decided, *presented) {
		return nil, changedWhileConfirming(decided.record.Name, "update")
	}
	record := decided.record
	if admitted.report == nil {
		return admissionResult(record, selected, desiredstate.Sources{}, nil), nil
	}
	if decided.unchanged {
		result := admissionResult(record, selected, desiredstate.Sources{}, nil)
		result.Counts, result.Diagnostics = admitted.report.Counts, slices.Clone(admitted.report.Diagnostics)
		return result, nil
	}
	warnings := decided.warnings
	if presented == nil {
		if _, err := s.confirmPresented(ctx, request.SkipConfirmation, confirm.Question{Kind: confirm.UpdateContext, Context: record.Name}, func(presenter Presenter) error {
			return presenter.PresentUpdate(ctx, decided.plan)
		}); err != nil {
			return nil, err
		}
	}
	summary := s.summarizeSelection(ctx, tx, record, admitted.authored)
	if record.Revision, err = tx.Publish(ctx, record.Name, admitted.environment, admitted.sources, summary); err != nil {
		return nil, err
	}
	record.EnvironmentDirectory = admitted.environment
	reg := tx.Registry()
	reg.Contexts[findRecord(reg, record.Name)] = record
	if err := commitRegistry(ctx, tx, reg); err != nil {
		return nil, err
	}
	result := admissionResult(record, selected, admitted.sources, admitted.report)
	result.Diagnostics, result.Presented = warnings, presented != nil
	return result, nil
}

// sameConfiguration refuses a Context configuration other than the stored one,
// which is immutable.
func sameConfiguration(ctx context.Context, tx Transaction, name string, config Configuration) error {
	data, err := tx.Configuration(ctx, name)
	if err != nil {
		return err
	}
	stored, err := ParseConfiguration(name, data)
	if err != nil {
		return StateError("stored Context configuration is malformed")
	}
	if config != stored {
		return ConfigurationError("Context configuration is immutable; secret store changes require a separate context")
	}
	return nil
}

// decideUpdate runs every safeguard of an input update under the root lock and
// the context lease, in order: the controller binding, then the mutation guard,
// so every protected state refuses even an identical
// input, and only then whether the input changes the selected revision.
// Changed input returns admission's warnings and, over a completed apply or a
// trimmed context, the warning of what the next apply adds, refuses until a
// destroy, or refuses for a kept step.
func (s Service) decideUpdate(ctx context.Context, tx Transaction, reg Registry, record Record, admitted admittedInput) (bool, []diagnostics.Diagnostic, error) {
	if reg.Controller != (ControllerDescriptor{}) {
		if err := tx.CheckControllerInput(ctx, record.Name, admitted.controller); err != nil {
			return false, nil, err
		}
	}
	disposition, err := s.disposition(ctx, tx, record.Name)
	switch {
	case errors.Is(err, ErrUnreadableEvidence):
		return false, nil, unreadableEvidenceRefusal("context.state", record.Name, err)
	case err != nil:
		return false, nil, err
	case !disposition.Update:
		return false, nil, heldUpdate(record.Name, disposition)
	}
	unchanged, err := tx.Unchanged(ctx, record.Name, admitted.environment, admitted.sources)
	if err != nil || unchanged {
		return unchanged, nil, err
	}
	warnings := slices.Clone(admitted.report.Diagnostics)
	switch {
	case disposition.Applied && admitted.addsTo != "":
		warnings = append(warnings, AddedInputWarning(record.Name, admitted.addsTo))
	case disposition.Applied:
		warnings = append(warnings, appliedInputWarning(record.Name))
	case admitted.kept.Removal != "":
		warnings = append(warnings, keptInputWarning(record.Name, admitted.kept))
	}
	return false, warnings, nil
}

func (s Service) Use(ctx context.Context, request UseRequest) (*UseResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if err := validName(request.Name); err != nil {
		return nil, err
	}
	if s.options.Selection == nil {
		return nil, StateError("current context selection is not configured")
	}
	var result *UseResult
	err := s.repository.Transact(ctx, false, nil, func(tx Transaction) error {
		record, err := readyRecord(tx.Registry(), request.Name)
		if err != nil {
			return err
		}
		selected := selectionFor(record)
		if err := s.options.Selection.Write(ctx, selected); err != nil {
			return err
		}
		result = &UseResult{Context: summary(record, selected)}
		return nil
	})
	if err != nil {
		return nil, absentWhenEmpty(err, request.Name)
	}
	if result == nil {
		return nil, StateError("context selection returned no result")
	}
	return result, nil
}

func (s Service) List(ctx context.Context, _ ListRequest) (*ListResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	selected, err := s.selection(ctx)
	if err != nil {
		return nil, err
	}
	reg, damage, err := s.repository.View(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := &ListResult{Contexts: []Summary{}}
	for _, record := range reg.Contexts {
		listed := summary(record, selected)
		listed.Damage = damageOf(damage, record.Name)
		if record.Mode == Ready && listed.Damage == nil && s.options.Operations != nil {
			unfinished, err := s.options.Operations.Unfinished(ctx, record.Name)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			listed.OperationsUnreadable = err != nil
			if err == nil || unfinished != nil && unfinished.State == "unreadable" {
				listed.Unfinished = unfinished
			}
		}
		result.Contexts = append(result.Contexts, listed)
	}
	slices.SortFunc(result.Contexts, func(a, b Summary) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

func (s Service) Current(ctx context.Context, _ CurrentRequest) (*CurrentResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	selected, err := s.selection(ctx)
	if err != nil {
		return nil, err
	}
	if selected.Name == "" {
		return nil, NoSelection()
	}
	reg, damage, err := s.repository.View(ctx)
	if err != nil {
		return nil, err
	}
	record, err := readyRecord(reg, selected.Name)
	if err != nil {
		return nil, err
	}
	current := summary(record, selected)
	current.Damage = damageOf(damage, record.Name)
	return &CurrentResult{Context: current}, ctx.Err()
}

func damageOf(damage []Damage, name string) *Damage {
	for _, found := range damage {
		if found.Scope == ContextDamage && found.Subject == name {
			return &found
		}
	}
	return nil
}

// deleteAction is what a deletion's confirmation asks, naming what it abandons:
// objects bootwright status lists, or objects that cannot be listed and why,
// and with them any custodied access the keyring it removes holds, with the
// commands that export it first. A lost context's keyring went with its
// directory, so its confirmation names none.
var RevealCommands = []string{"cluster kubeconfig", "cluster info --secrets", "cluster keyring", "cluster info --object-user"}

func deleteAction(plan DeletionPlan) string {
	custody := " any custodied access (export it first with bootwright " + strings.Join(RevealCommands[:len(RevealCommands)-1], ", ") + " or " + RevealCommands[len(RevealCommands)-1] + ", each with --context " + plan.Context + " --name <object>)"
	left := retained(plan.WorkAreas) + " (remove the abandoned objects by hand and never use the same context name for a context again, on this controller or on another that shares a provider host)"
	switch {
	case plan.LeavesDirectory:
		return "detach the context and leave its unproved directory in place (" + plan.Reason + ")" + left
	case plan.Abandons == AbandonsUnlisted && plan.Lost:
		return "delete with orphaned objects that cannot be listed (" + plan.Reason + ")" + left
	case plan.Abandons == AbandonsUnlisted:
		return "delete with orphaned objects that cannot be listed (" + plan.Reason + "), removing" + custody + left
	case plan.Abandons == AbandonsOwned:
		if owned := DescribeOwnedObjects(plan.Context, plan.Owned); owned != "" {
			return "delete, abandoning " + owned + ", freeing the exclusive keys the plan names, and removing" + custody + left
		}
		return "delete, abandoning the objects bootwright status --context " + plan.Context + " and bootwright diff --context " +
			plan.Context + " list, freeing the exclusive keys the plan names, and removing" + custody + left
	}
	switch machines := plan.Remains.Machines(); {
	case machines == 1:
		return "delete, leaving on 1 Machine what its last destroy kept"
	case machines > 1:
		return "delete, leaving on " + strconv.Itoa(machines) + " Machines what its last destroy kept"
	case len(plan.Remains) != 0:
		return "delete, leaving in place what its last destroy kept"
	}
	return "delete"
}

func retained(areas []WorkArea) string {
	held := "Ceph keys and bootstrap material, erase custody and any installer work area"
	if len(areas) != 0 {
		held = "Ceph keys and bootstrap material, erase custody and the installer work areas and media of " + DescribeWorkAreas(areas)
	}
	return ", and leaving on their hosts the native-side material those objects retain outside the keyring (" + held + "), which goes only with them"
}

func DescribeWorkAreas(areas []WorkArea) string {
	named := make([]string, 0, len(areas))
	for _, area := range areas {
		machine := "the controller Machine"
		if area.Machine != "" {
			machine = "Machine " + area.Machine
		}
		named = append(named, area.Kind+" "+area.Object+" on "+machine)
	}
	return strings.Join(named, "; ")
}

func (s Service) Delete(ctx context.Context, request DeleteRequest) (*DeleteResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if err := validName(request.Name); err != nil {
		return nil, err
	}
	if !request.Purge {
		return nil, UnsafeDelete("context deletion requires --purge")
	}
	selected, err := s.selection(ctx)
	if err != nil {
		return nil, err
	}
	var presented *deletionDecision
	if !request.SkipConfirmation {
		if presented, err = s.confirmDeletion(ctx, request); err != nil {
			return nil, absentWhenEmpty(err, request.Name)
		}
	}
	var result *DeleteResult
	err = s.repository.TransactDeletion(ctx, request.Name, func(tx Transaction) error {
		decided, err := s.deletionUnder(ctx, tx, request)
		if err != nil {
			return err
		}
		if presented != nil && !reflect.DeepEqual(decided, *presented) {
			return changedWhileConfirming(decided.record.Name, "deletion")
		}
		record, plan := decided.record, decided.plan
		if err := tx.Delete(ctx, record); err != nil {
			return err
		}
		result = &DeleteResult{Name: record.Name, Outcome: "deleted", OrphansAbandoned: plan.Abandons != AbandonsNone, Abandoned: plan.Owned, ReleasedReservations: plan.Reservations}
		if plan.LeavesDirectory {
			result.Outcome = "detached"
		}
		if selected.Name == record.Name {
			if err := s.options.Selection.Clear(ctx, selected); err != nil {
				return StateError("context was deleted, but its current selection could not be cleared")
			}
			result.CurrentCleared = true
		}
		return nil
	})
	if err != nil {
		return nil, absentWhenEmpty(err, request.Name)
	}
	if result == nil {
		return nil, StateError("context deletion returned no result")
	}
	return result, nil
}

type deletionDecision struct {
	record   Record
	plan     DeletionPlan
	evidence [sha256.Size]byte
}

type evidenceRecorder struct {
	Transaction
	read bool
	data []byte
}

func (r *evidenceRecorder) MutationState(ctx context.Context, name string) ([]byte, error) {
	data, err := r.Transaction.MutationState(ctx, name)
	r.read, r.data = err == nil, data
	return data, err
}

func (s Service) deletionUnder(ctx context.Context, tx Transaction, request DeleteRequest) (deletionDecision, error) {
	reg := tx.Registry()
	index := findRecord(reg, request.Name)
	if index < 0 {
		return deletionDecision{}, AbsentContext(request.Name)
	}
	record := reg.Contexts[index]
	recorder := &evidenceRecorder{Transaction: tx}
	plan, err := s.decideDeletion(ctx, recorder, record, request.AllowOrphans)
	if err != nil {
		return deletionDecision{}, err
	}
	decided := deletionDecision{record: record, plan: plan}
	if record.Mode == Ready && recorder.read {
		operations, err := tx.OperationIndex(ctx, record.Name)
		if err != nil {
			return deletionDecision{}, err
		}
		digest := sha256.New()
		digest.Write(binary.BigEndian.AppendUint64(nil, uint64(len(recorder.data))))
		digest.Write(recorder.data)
		digest.Write(operations)
		copy(decided.evidence[:], digest.Sum(nil))
	}
	return decided, nil
}

func (s Service) confirmDeletion(ctx context.Context, request DeleteRequest) (*deletionDecision, error) {
	var decided deletionDecision
	err := s.repository.Inspect(ctx, request.Name, func(tx Transaction) error {
		var err error
		decided, err = s.deletionUnder(ctx, tx, request)
		return err
	})
	if err != nil {
		return nil, err
	}
	if _, err := s.confirmPresented(ctx, false, confirm.Question{Kind: confirm.DeleteContext, Context: decided.record.Name, Detail: deleteAction(decided.plan)}, func(presenter Presenter) error {
		plan := decided.plan
		plan.Owned = slices.Clone(plan.Owned)
		return presenter.PresentDeletion(ctx, plan)
	}); err != nil {
		return nil, err
	}
	return &decided, nil
}

// decideDeletion runs a deletion's safeguards under the root lock and the
// context lease and names what it removes and abandons, the host reservations
// it releases included, before anything asks or changes.
func (s Service) decideDeletion(ctx context.Context, tx Transaction, record Record, allowOrphans bool) (DeletionPlan, error) {
	plan := DeletionPlan{Context: record.Name, Mode: record.Mode, Revision: record.Revision, Abandons: AbandonsNone}
	if record.DetachOnDelete {
		plan.Abandons, plan.Reason, plan.LeavesDirectory = AbandonsUnlisted, "its directory cannot be removed safely", true
	}
	if record.Mode == Ready {
		if err := s.abandonment(ctx, tx, &plan, allowOrphans); err != nil {
			return DeletionPlan{}, err
		}
	}
	if record.Mode == Deleting && !record.DetachOnDelete {
		_, err := tx.MutationState(ctx, record.Name)
		if allowOrphans && errors.Is(err, ErrUnprovedContextDirectory) {
			plan.detach(err)
		} else if err != nil {
			return DeletionPlan{}, err
		}
	}
	reservations, err := tx.HostReservations(ctx, record.Name)
	if err != nil {
		return DeletionPlan{}, err
	}
	plan.Reservations = reservations
	if plan.Exclusive, err = tx.ExclusiveHostReservations(ctx, record.Name); err != nil {
		return DeletionPlan{}, err
	}
	if plan.WorkAreas, err = tx.InstallerWorkAreas(ctx, record.Name); err != nil {
		return DeletionPlan{}, err
	}
	if record.Mode == Ready && !plan.Lost && !plan.LeavesDirectory {
		remains, err := tx.Remains(ctx, record.Name)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return DeletionPlan{}, ctxErr
		}
		if err == nil {
			plan.Remains = remains
		} else {
			plan.RemainsUnread = true
		}
	}
	return plan, nil
}

// abandonment is what deleting a ready context abandons, from the guard's
// reading of its evidence under the lease that reading takes first, so a live
// lease refuses before anything else, and whether the context is lost. A
// context that owns objects, or whose directory or evidence leaves what it
// owns unlisted, is deleted only with the orphan acknowledgement.
func (s Service) abandonment(ctx context.Context, tx Transaction, plan *DeletionPlan, allowOrphans bool) error {
	name := plan.Context
	disposition, err := s.disposition(ctx, tx, name)
	switch {
	case errors.Is(err, ErrUnprovedContextDirectory):
		if !allowOrphans {
			return err
		}
		plan.detach(err)
		return nil
	case errors.Is(err, ErrLostContext):
		if !allowOrphans {
			return err
		}
		plan.Abandons, plan.Reason, plan.Lost = AbandonsUnlisted, "its directory is gone", true
		return nil
	case errors.Is(err, ErrUnreadableEvidence):
		if !allowOrphans {
			return unreadableEvidenceRefusal("context.unsafe-delete", name, err)
		}
		plan.Abandons, plan.Reason = AbandonsUnlisted, "its mutation evidence cannot be read"
		return nil
	case err != nil || disposition.Dispose:
		return err
	}

	if disposition.Hold == HoldUnregistered {
		if !allowOrphans {
			return heldDeletion(name, disposition, nil)
		}
		plan.Abandons, plan.Reason = AbandonsUnlisted, "the apply had not registered an operation"
		return nil
	}
	owned, err := tx.OwnedObjects(ctx, name)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, ErrUnreadableEvidence) {
		if !allowOrphans {
			return heldDeletion(name, disposition, nil)
		}
		plan.Abandons, plan.Reason = AbandonsUnlisted, "its owned inventory cannot be read"
		return nil
	}
	if err != nil {
		return err
	}
	if !allowOrphans {
		return heldDeletion(name, disposition, owned)
	}
	plan.Abandons, plan.Owned = AbandonsOwned, owned
	return nil
}

func (plan *DeletionPlan) detach(err error) {
	plan.Abandons, plan.Reason, plan.LeavesDirectory = AbandonsUnlisted, "its directory cannot be removed safely", true
	if reported := diagnostics.Of(err); len(reported) != 0 {
		plan.Reason = reported[0].Message
	}
}

// DescribeOwnedObjects shows at most 64 names. The checked result retains the full list.
func DescribeOwnedObjects(name string, owned []OwnedObject) string {
	const visible = 64
	entries := make([]string, 0, min(visible, len(owned)))
	for _, object := range owned[:min(visible, len(owned))] {
		entries = append(entries, object.Kind+"/"+object.Name+" ("+object.Life+")")
	}
	result := strings.Join(entries, ", ")
	if remaining := len(owned) - visible; remaining > 0 {
		result += " and " + strconv.Itoa(remaining) + " more, which bootwright status --context " + name + " lists"
	}
	return result
}
