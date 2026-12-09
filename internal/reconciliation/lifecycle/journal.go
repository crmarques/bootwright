package lifecycle

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

// JournalActor is the composition root's verified invoking account.
type JournalActor func(context.Context) (operationstore.JournalActor, error)

type journalView interface {
	WriteContextJournal(context.Context, func(operationstore.Area) error) error
}

// JournalRead lends the journal to one reader under its directory lock.
type JournalRead func(context.Context, func(operationstore.Area) error) error

type journalReader interface {
	ReadContextJournal(context.Context, func(operationstore.Area) error) error
}

// journalCloser closes an admission without a context lease another command may hold.
type journalCloser interface {
	CloseContextJournal(context.Context, ContextIdentity, func(operationstore.Area) error) error
}

func (r journalRecorder) close(ctx context.Context, closer journalCloser, identity ContextIdentity, ticket operationstore.JournalTicket, outcome operationstore.InvocationOutcome) {
	defer ticket.Release()
	if closer == nil || ticket.Sequence() == 0 {
		return
	}
	_ = closer.CloseContextJournal(ctx, identity, func(area operationstore.Area) error {
		return operationstore.NewJournal(area, r.clock).Writing(r.build, r.entropy).Finish(ctx, ticket, outcome)
	})
}

func readJournal(ctx context.Context, read JournalRead) operationstore.JournalView {
	view := operationstore.JournalView{Oldest: 1}
	if read == nil {
		return view
	}
	err := read(ctx, func(area operationstore.Area) error {
		var err error
		view, err = operationstore.NewJournal(area, nil).Read(ctx)
		return err
	})
	if err != nil {
		view = operationstore.JournalView{Oldest: 1, Contradictions: []string{"the context journal cannot be read: " + err.Error()}}
	}
	return view
}

type journalRecorder struct {
	clock   func() time.Time
	entropy reconciliation.Entropy
	build   Executable
	actor   JournalActor
}

func (s Service) invocationJournal() journalRecorder {
	if s.options.Clock == nil {
		return journalRecorder{}
	}
	return journalRecorder{clock: s.options.Clock.Now, entropy: s.options.Entropy, build: s.options.Executable, actor: s.options.JournalActor}
}

// admit never substitutes the elevated UID, nor fails the effect it attributes.
func (r journalRecorder) admit(ctx context.Context, tx View, admission operationstore.JournalAdmission) operationstore.JournalTicket {
	var ticket operationstore.JournalTicket
	view, hasJournal := tx.(journalView)
	if !hasJournal || r.actor == nil {
		return ticket
	}
	actor, actorErr := r.actor(ctx)
	if actorErr != nil {
		return ticket
	}
	admission.Actor = actor
	_ = view.WriteContextJournal(ctx, func(area operationstore.Area) error {
		var err error
		ticket, err = operationstore.NewJournal(area, r.clock).Writing(r.build, r.entropy).Admit(ctx, admission)
		return err
	})
	return ticket
}

func (r journalRecorder) finish(ctx context.Context, tx View, ticket operationstore.JournalTicket, outcome operationstore.InvocationOutcome) {
	defer ticket.Release()
	view, ok := tx.(journalView)
	if !ok || ticket.Sequence() == 0 {
		return
	}
	_ = view.WriteContextJournal(ctx, func(area operationstore.Area) error {
		return operationstore.NewJournal(area, r.clock).Writing(r.build, r.entropy).Finish(ctx, ticket, outcome)
	})
}

func (r journalRecorder) recordAction(ctx context.Context, tx Transaction, admission operationstore.JournalAdmission, act func() error) error {
	ticket := r.admit(ctx, tx, admission)
	err := act()
	r.finish(recordingContext(ctx), tx, ticket, dayTwoOutcome(ctx, err))
	return err
}

type commandAdmitter interface {
	AdmitCommand(context.Context, string) error
}

func (s Service) JournalCommand(ctx context.Context, admission operationstore.JournalAdmission, run func(context.Context) error) error {
	r := s.invocationJournal()
	if r.actor == nil {
		return run(ctx)
	}
	targets, err := (reconciliation.Selection{}).WithTargets(admission.Scope.Clusters, admission.Scope.Machines)
	if err != nil {
		return run(ctx)
	}
	actor, err := r.actor(ctx)
	if err != nil {
		return run(ctx)
	}
	admission.Actor = actor
	admission.Scope.Clusters, admission.Scope.Machines = targets.Clusters, targets.Machines
	journal := operationstore.NewCommandJournal(func(ctx context.Context, area operationstore.Area) (operationstore.JournalTicket, error) {
		return operationstore.NewJournal(area, r.clock).Writing(r.build, r.entropy).Admit(ctx, admission)
	})
	err = run(operationstore.WithCommandJournal(ctx, journal))
	outcome := dayTwoOutcome(ctx, err)
	journal.Finish(recordingContext(ctx), func(ctx context.Context, area operationstore.Area, ticket operationstore.JournalTicket) error {
		return operationstore.NewJournal(area, r.clock).Writing(r.build, r.entropy).Finish(ctx, ticket, outcome)
	})
	return err
}

// BoundedJournal attributes one day-two command across its concurrent runs; it
// gates nothing and holds no lease between callbacks.
type BoundedJournal struct {
	workspace journalCloser
	recorder  journalRecorder
	admission operationstore.JournalAdmission
	once      sync.Once
	identity  ContextIdentity
	ticket    operationstore.JournalTicket
}

func (s Service) NewBoundedJournal(admission operationstore.JournalAdmission) *BoundedJournal {
	recorder := s.invocationJournal()
	workspace, ok := s.workspace.(journalCloser)
	if !ok || recorder.actor == nil {
		return nil
	}
	return &BoundedJournal{workspace: workspace, recorder: recorder, admission: admission}
}

func (j *BoundedJournal) admit(ctx context.Context, view RunView) {
	if j == nil {
		return
	}
	j.once.Do(func() {
		j.identity = view.Identity()
		j.ticket = j.recorder.admit(ctx, view, j.admission)
	})
}

// Finish runs once after every run; a replaced context never gets the outcome.
func (j *BoundedJournal) Finish(ctx context.Context, cause error) {
	if j == nil {
		return
	}
	j.recorder.close(recordingContext(ctx), j.workspace, j.identity, j.ticket, dayTwoOutcome(ctx, cause))
}

// invocationJournal attributes a preparation and its install to one command.
type invocationJournal struct {
	admission operationstore.JournalAdmission
	identity  ContextIdentity
	ticket    operationstore.JournalTicket
	attempted bool
	bound     *ContextIdentity
}

func (s engine) configureJournal(decided operationPlan, tokens, rebinds []string, confirmation string) {
	j := s.journal
	if j == nil || j.attempted {
		return
	}
	j.admission.Confirmation = confirmation
	if decided.verb == reconciliation.Destroy {
		floor := decided.floor()
		j.admission.Scope = operationstore.JournalScope{Floor: floor.stage, Clusters: slices.Clone(floor.clusters)}
	}
	if j.admission.Phase == "" {
		j.admission.Authorization = journalAuthorization(tokens, rebinds, s.command.rollback, s.command.relaxing)
	}
}

func journalAuthorization(tokens, rebinds, rollbacks []string, relaxing eraseRelaxing) []operationstore.JournalAuthorization {
	var out []operationstore.JournalAuthorization
	add := func(kind, target string) {
		out = append(out, operationstore.JournalAuthorization{Kind: kind, Target: target})
	}
	for _, token := range tokens {
		kind, _, _ := strings.Cut(token, "=")
		if kind == reconciliation.AuthorizationDataLoss {
			add(kind, "")
			break
		}
	}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(rebinds))) {
		add("rebind", name)
	}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(rollbacks))) {
		add("rollback", name)
	}
	for _, name := range slices.Sorted(maps.Keys(relaxing.methods)) {
		kind := "erase"
		if relaxing.methods[name] == Abandon {
			kind = "abandon"
		}
		add(kind, name)
	}
	for _, name := range slices.Sorted(maps.Keys(relaxing.poweredOff)) {
		add("powered-off", name)
	}
	for _, name := range slices.Sorted(maps.Keys(relaxing.unregistered)) {
		add("unregistered", name)
	}
	return out
}

func (s engine) admitJournal(ctx context.Context, tx View, operation string) {
	j := s.journal
	if j == nil || j.attempted || j.admission.Confirmation == "" {
		return
	}
	j.attempted, j.identity, j.admission.Operation = true, tx.Identity(), operation
	j.ticket = s.invocationJournal().admit(ctx, tx, j.admission)
}

func (s engine) admitSettledJournal(ctx context.Context, identity ContextIdentity, decided operationPlan) {
	if s.deferSettledJournal || s.journal == nil || s.journal.attempted || s.options.JournalActor == nil {
		return
	}
	workspace, ok := s.workspace.(leasedReadWorkspace)
	if !ok {
		return
	}
	s.configureJournal(decided, nil, nil, "not-required")
	_ = workspace.ReadLifecycleUnderLease(ctx, identity.Name, func(view View) error {
		if view.Identity() == identity {
			s.admitJournal(ctx, view, decided.basis.operation)
		}
		return nil
	})
}

func (s engine) closeJournal(ctx context.Context, result *OperationResult, cause error) {
	s.closeJournalOutcome(ctx, operationInvocationOutcome(ctx, result, cause))
}

func (s engine) closeJournalOutcome(ctx context.Context, outcome operationstore.InvocationOutcome) {
	j := s.journal
	if j == nil {
		return
	}
	closer, _ := s.workspace.(journalCloser)
	s.invocationJournal().close(recordingContext(ctx), closer, j.identity, j.ticket, outcome)
}

func dayTwoOutcome(ctx context.Context, err error) operationstore.InvocationOutcome {
	switch {
	case err == nil:
		return operationstore.InvocationSucceeded
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), ctx.Err() != nil:
		return operationstore.InvocationCanceled
	default:
		return operationstore.InvocationFailed
	}
}
