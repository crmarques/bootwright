package lifecycle

import (
	"context"

	"github.com/crmarques/bootwright/internal/availability"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type dayTwo struct {
	workspace    Workspace
	compiler     Compiler
	binder       SecretBinder
	capabilities CapabilityResolver
	operations   OperationStoreFactory
	execution    adminExecution
	begin        BeginInvocation
	selection    CurrentSelection
	confirmer    confirm.Confirmer
	configured   bool
	journal      journalRecorder
}

func (s Service) dayTwo() dayTwo {
	return dayTwo{
		workspace: s.workspace, compiler: s.compiler, binder: s.binder, capabilities: s.capabilities,
		operations: s.options.Operations, execution: s, begin: s.options.BeginInvocation,
		selection: s.options.Selection, confirmer: confirm.Required(s.options.Confirmer), configured: s.configured(), journal: s.invocationJournal(),
	}
}

func (d dayTwo) store(view View) OperationStore {
	return d.operations(view.Operations(), view.Logs())
}

func (d dayTwo) resolve(ctx context.Context, name string) (string, error) {
	return resolveContext(ctx, d.selection, name)
}

type dayTwoAction[B any] struct {
	verb             string
	cluster          string
	read             func(context.Context, View, OperationStore) (B, error)
	reopen           func(context.Context, string, B) (confirm.Question, error)
	clear            func()
	skipConfirmation bool
	afterConfirm     func(context.Context, string, B) error
	recheck          func(context.Context, Transaction, OperationStore) (B, error)
	same             func(B, B) bool
	moved            func(string) error
	act              func(context.Context, Transaction, OperationStore, B, B, prerequisites.PythonLaunch) error
}

func runDayTwo[B any](ctx context.Context, d dayTwo, contextName string, action dayTwoAction[B]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.configured {
		return availability.ErrNotImplemented
	}
	if d.begin != nil {
		var release func()
		ctx, release = d.begin(ctx)
		defer release()
	}
	defer action.clear()
	name, err := d.resolve(ctx, contextName)
	if err != nil {
		return err
	}
	var basis B
	if err := d.workspace.ReadLifecycle(ctx, name, func(view View) error {
		var err error
		basis, err = action.read(ctx, view, d.store(view))
		return err
	}); err != nil {
		return err
	}
	question, err := action.reopen(ctx, name, basis)
	if err != nil {
		return err
	}
	if !action.skipConfirmation {
		if err := d.confirmer.Confirm(ctx, question); err != nil {
			return err
		}
	}
	if action.afterConfirm != nil {
		if err := action.afterConfirm(ctx, name, basis); err != nil {
			return err
		}
	}
	located, err := d.execution.approvedRuntime(ctx)
	if err != nil {
		return err
	}
	return d.workspace.MutateLifecycle(ctx, name, func(tx Transaction) error {
		store := d.store(tx)
		var current B
		var err error
		if action.recheck == nil {
			current, err = action.read(ctx, tx, store)
		} else {
			current, err = action.recheck(ctx, tx, store)
		}
		if err != nil {
			return err
		}
		if !action.same(current, basis) {
			return action.moved(name)
		}
		mode := "interactive"
		if action.skipConfirmation || !d.confirmer.Interactive() {
			mode = "unattended"
		}
		return d.journal.recordAction(ctx, tx, operationstore.JournalAdmission{
			Verb: action.verb, Confirmation: mode, Scope: operationstore.JournalScope{Clusters: []string{action.cluster}},
		}, func() error {
			return d.execution.withPython(ctx, located, func(launch prerequisites.PythonLaunch) error {
				return action.act(ctx, tx, store, basis, current, launch)
			})
		})
	})
}
