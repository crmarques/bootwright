package lifecycletest

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

const (
	ContextName = "lab"
	Revision    = "rev-0123456789abcdef0123456789abcdef"
)

var errUnsupported = errors.New("the lifecycle fixture holds no controller preparation")

type workspace struct {
	records, logs, runs *area
	evidence            []byte
	reservations        []infrastructureservices.HostReservation
	controller          prerequisites.StorageView
	inputs              desiredstate.Sources
	transacting         bool
}

type lentSecrets struct{ secretstore.Area }

func (w *workspace) admit(name string, called bool) error {
	switch {
	case name == "":
		return errors.New("explicit context required")
	case name != ContextName:
		return errors.New("the selected context does not exist")
	case !called:
		return errors.New("lifecycle callback is missing")
	}
	return nil
}

func (w *workspace) ReadHistory(ctx context.Context, name, _ string, callback func(lifecycle.ContextIdentity, contexts.SelectionHistory, operationstore.Area) error) error {
	return w.ReadLifecycle(ctx, name, func(view lifecycle.View) error {
		return callback(view.Identity(), contexts.SelectionHistory{}, view.Operations())
	})
}

func (w *workspace) ReadLifecycle(_ context.Context, name string, callback func(lifecycle.View) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	return callback(&view{workspace: w})
}

func (w *workspace) RunLifecycle(_ context.Context, name string, callback func(lifecycle.RunView) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	return callback(&view{workspace: w})
}

func (w *workspace) MutateLifecycle(_ context.Context, name string, callback func(lifecycle.Transaction) error) error {
	if err := w.admit(name, callback != nil); err != nil {
		return err
	}
	w.transacting = true
	defer func() { w.transacting = false }()
	return callback(&view{workspace: w})
}

func (w *workspace) AwaitLifecycle(ctx context.Context, name string, callback func(lifecycle.Transaction) error) error {
	return w.MutateLifecycle(ctx, name, callback)
}

func (w *workspace) AdmitLifecycle(ctx context.Context, name string, check func(lifecycle.View) error, callback func(lifecycle.Transaction) error) error {
	if err := w.ReadLifecycle(ctx, name, check); err != nil {
		return err
	}
	return w.MutateLifecycle(ctx, name, callback)
}

type view struct{ workspace *workspace }

func (v *view) Identity() lifecycle.ContextIdentity {
	return lifecycle.ContextIdentity{Name: ContextName, Revision: Revision, Mode: "ready"}
}

func (v *view) MutationLease(context.Context) (bool, []contexts.Holder, error) {
	return v.workspace.transacting, nil, nil
}

func (v *view) Inputs() desiredstate.Sources { return v.workspace.inputs }

func (v *view) InputCapacity(context.Context) (lifecycle.InputCapacity, error) {
	return lifecycle.InputCapacity{Selections: 1, SelectionLimit: contexts.MaxSelectionReceipts, Revisions: 1, RevisionLimit: 4096}, nil
}

func (v *view) Revision(_ context.Context, id string) (desiredstate.Sources, error) {
	if id != Revision {
		return desiredstate.Sources{}, errors.New("referenced input revision is missing or unsafe")
	}
	return v.workspace.inputs, nil
}

func (v *view) Controller() prerequisites.StorageView {
	state := v.workspace.controller
	state.State.Reservations = slices.Clone(v.workspace.reservations)
	return state
}

func (v *view) Evidence() []byte                { return slices.Clone(v.workspace.evidence) }
func (v *view) Operations() operationstore.Area { return v.workspace.records }
func (v *view) Logs() operationstore.Area       { return v.workspace.logs }
func (v *view) Runs() operationstore.Area       { return v.workspace.runs }

func (v *view) OpenRun(context.Context, *lifecycle.RunHold) (string, error) {
	return "", errUnsupported
}

func (v *view) PublishEvidence(_ context.Context, data []byte) error {
	previous, held := reconciliation.ReadMutationRecord(v.workspace.evidence)
	next, qualified := reconciliation.ReadMutationRecord(data)
	if !qualified || held && !previous.ImmediatelyPrecedes(next) {
		return errors.New("context mutation record must advance exactly one generation")
	}
	v.workspace.evidence = slices.Clone(data)
	return nil
}

func (v *view) Bind(_ context.Context, machine string, host evidence.InstalledHostIdentity) error {
	if !v.workspace.controller.State.Host.Equal(host) {
		return errors.New("this host is not the host this controller state belongs to")
	}
	digest, err := host.PrivateDigest()
	if err != nil {
		return err
	}
	for _, binding := range v.workspace.controller.State.Bindings {
		if binding.Context == ContextName {
			return nil
		}
	}
	v.workspace.controller.State.Bindings = append(v.workspace.controller.State.Bindings,
		prerequisites.ControllerBinding{Context: ContextName, Machine: machine, HostDigest: digest})
	return nil
}

func (v *view) Reserve(_ context.Context, reservations []infrastructureservices.HostReservation) error {
	v.workspace.reservations = slices.Clone(reservations)
	return nil
}

func (v *view) Claim(_ context.Context, reservation infrastructureservices.HostReservation) error {
	next := []infrastructureservices.HostReservation{reservation}
	for _, held := range v.workspace.reservations {
		if held.Kind != reservation.Kind || held.Service != reservation.Service {
			next = append(next, held)
		}
	}
	slices.SortFunc(next, func(x, y infrastructureservices.HostReservation) int {
		return strings.Compare(x.Kind+"\x00"+x.Service, y.Kind+"\x00"+y.Service)
	})
	v.workspace.reservations = next
	return nil
}

func (v *view) ReleaseReservations(context.Context) error {
	v.workspace.reservations = nil
	return nil
}

func (v *view) ReproveReservations(_ context.Context, check func([]infrastructureservices.HostReservation) error, releasing func(infrastructureservices.HostReservation) bool) error {
	if err := check(slices.Clone(v.workspace.reservations)); err != nil || releasing == nil {
		return err
	}
	for index, reservation := range v.workspace.reservations {
		if releasing(reservation) {
			v.workspace.reservations[index].Releasing = true
		}
	}
	return nil
}

func (v *view) ClientArea(context.Context, string) (prerequisites.BundleArea, error) {
	return nil, errUnsupported
}

func (v *view) SealClientArea(context.Context, string) error { return errUnsupported }

func (v *view) RetireToolAreas(context.Context, string) error { return errUnsupported }

func (v *view) RetainDependencies(context.Context, []prerequisites.DependencySource) error {
	return errUnsupported
}

func (v *view) Secrets(ctx context.Context, callback func(secretstore.Context, secretstore.Area) error) error {
	if callback == nil {
		return errors.New("lifecycle secret callback is missing")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !v.workspace.transacting {
		return errors.New("a secret area is lent only inside a lifecycle transaction")
	}
	return callback(secretstore.Context{Name: ContextName, Mode: "ready", Revision: Revision}, lentSecrets{})
}
