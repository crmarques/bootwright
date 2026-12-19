package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

// Remover must prove native ownership at the mutation boundary. The
// execution engine independently checks absence before retiring a record.
type Remover interface {
	Driver
	Remove(context.Context, plan.Step, Record) error
}

// Withdrawer names the reviewed commit a binding withdrawal publishes.
type Withdrawer interface {
	Withdrawal() string
}

// Undoer names the package playbook that a removal runs (PACKAGES-25).
type Undoer interface {
	Undo() string
}

// Detacher is optional: a driver without it has nothing to release on detach.
type Detacher interface {
	Detach(context.Context, plan.Step, Record) error
}

type Retirement struct {
	Output       OutputOpener
	Track        StepTracker
	Dispatch     Dispatcher
	CheckStopped func(plan.Step, Record) error
	State        *State
	Operation    *Operation
	Receivers    map[string]string
	Drivers      map[string]Driver
	Check        map[string]func(context.Context, Record) error
	Save         func(*State) error
	Cleanup      func(string, Record) error
}

// RemovalInput is DESTROY-59: a removal runs no producing step, so a wait for
// a planned input can never end and is refused with its way out.
func RemovalInput(s plan.Step, err error) error {
	if !errors.Is(err, AwaitingInput) {
		return err
	}
	need := strings.ReplaceAll(err.Error(), AwaitingInput.Error()+": ", "")
	need = strings.Trim(strings.ReplaceAll(need, AwaitingInput.Error(), ""), ": ")
	if need == "" {
		need = AwaitingInput.Error()
	}
	cause := diagnostics.ErrRemovalInput.Detailf("a removal uses only recorded evidence and runs no planned step, and this one still asked for an input: %s", need)
	return Remedy{Err: cause, Next: "bootwright forget --context <context> --name " + s.Object + " --dry-run"}
}

func (r Retirement) inspect(ctx context.Context, s plan.Step) (Decision, error) {
	rec := r.State.Records[s.ID]
	// forget acts on no native object, so it needs no proof that a worker stopped.
	if s.Action != "forget" && rec.StopRequired {
		if err := checkStopped(r.CheckStopped, s, rec); err != nil {
			next := nextOf(err)
			if next == "" {
				next = r.State.resume(rec)
			}
			return Decision{}, Remedy{Err: fmt.Errorf("%w (%s)", err, s.ID), Next: next}
		}
	}
	// A run step that retires with its target may still have a worker.
	for _, id := range s.RetireWith {
		if child := r.State.Records[id]; child.StopRequired && child.Recipe != nil {
			if err := checkStopped(r.CheckStopped, *child.Recipe, child); err != nil {
				next := nextOf(err)
				if next == "" {
					next = r.State.resume(child)
				}
				return Decision{}, Remedy{Err: fmt.Errorf("%w (%s)", err, id), Next: next}
			}
		}
	}
	return r.observe(ctx, s, rec)
}

func (r Retirement) observe(ctx context.Context, s plan.Step, rec Record) (Decision, error) {
	_, ok := r.State.Records[s.ID]
	d := Decision{Step: s.ID, Decision: "retired", Pin: rec.Identity}
	if !ok {
		return d, nil
	}
	for _, id := range s.RetireWith {
		child := r.State.Records[id]
		// A member is its own object, another step of the parent's object, or
		// a step of an add-on run on the parent (DESTROY-60).
		run := child.Recipe != nil && child.Recipe.Binding != nil && child.Recipe.ID == id && child.Recipe.Target == s.Object && child.Creator != "" && child.Outcome != "retiring"
		if s.Action != "destroy" || id == s.ID || !run && (child.Object != id && child.Object != s.Object || child.Identity == "" || child.Creator == "" || child.Outcome != "done" || child.Recipe != nil) {
			return d, errors.New("destroy.in-use: invalid dependent inventory")
		}
	}
	if s.Action == "forget" {
		d.Decision = "forget"
		return d, nil
	}
	// A started attempt that never verified an identity is still the
	// creator's; only an observation can prove what it left behind.
	partial := rec.Identity == "" && rec.Creator != "" && (rec.Outcome == "failed" || rec.Outcome == "unknown" || rec.Outcome == "retiring") && s.Action == "destroy"
	// A failed inventory boot proved its worker stopped (PLAN-73) and left no
	// effect to remove; only its record is released.
	stopped := rec.Identity == "" && rec.Action == "inventory" && rec.Outcome == "failed" && !rec.StopRequired && s.Action == "release"
	// An add-on step without undo is released whatever it finished; inspect
	// proved that its worker stopped (DESTROY-60).
	stopped = stopped || rec.Identity == "" && s.Binding != nil && s.Action == "release" && rec.Outcome != "retiring"
	if rec.Request != s.Request || rec.Identity == "" && !partial && !stopped {
		return d, errors.New("safety.unknown-state")
	}
	if check := r.Check[s.ID]; check != nil {
		if err := check(ctx, rec); err != nil {
			return d, err
		}
	}
	if s.Action == "retain" {
		if rec.Outcome != "done" || rec.Recipe == nil || rec.Recipe.ID != s.ID || rec.Recipe.Request != rec.Request || rec.Recipe.Target != s.Target || rec.Recipe.Binding == nil || rec.Recipe.PackageDigest == "" || rec.Commit == "" || rec.Sources["blueprint"] != rec.Commit {
			return d, errors.New("destroy.in-use: incomplete retention recipe")
		}
		d.Decision = "retain"
		return d, nil
	}
	if s.Action == "release" {
		d.Decision = "release"
		return d, nil
	}
	driver, ok := r.Drivers[s.ID].(Remover)
	if !ok {
		return d, fmt.Errorf("no verified removal for %s", s.ID)
	}
	o, err := driver.Observe(ctx, s, rec)
	if errors.Is(err, AwaitingInput) {
		return d, RemovalInput(s, err)
	}
	if err != nil {
		// ARCHITECTURE-20: a play without verified evidence or a typed refusal is unknown.
		var cause ActionCause
		if errors.As(err, &cause) && !diagnostics.Typed(err) {
			err = diagnostics.Unknown(err)
		}
		return d, err
	}
	if partial {
		switch {
		case o.State == "absent" && o.Stopped:
			d.Decision = "absent"
		case o.State == "present" && o.Verified && o.Identity != "":
			// Bind consent and the execution recheck to the observed identity.
			d.Decision, d.Pin = "remove", o.Identity
			if o.Pin != "" {
				d.Pin = o.Pin
			}
		case o.State == "foreign":
			return d, diagnostics.ErrIdentityMismatch.Twin()
		default:
			return d, errors.New("safety.unknown-state: no verified identity, prove absence or forget it")
		}
		return d, nil
	}
	switch {
	case s.Action == "detach":
		if !o.Verified || o.State != "present" || o.Identity != rec.Identity || r.Receivers[s.ID] == "" {
			return d, errors.New("destroy.in-use: receiving owner not verified")
		}
		d.Decision = "detach"
		d.Pin = o.Pin
	case o.State == "absent" && o.Stopped:
		d.Decision = "absent"
	case o.State == "present" && o.Verified && o.Identity == rec.Identity:
		d.Decision = "remove"
		if s.Action == "destroy" && o.Pin != "" {
			d.Pin = o.Pin
		}
		if s.Action == "remove" && s.Binding != nil {
			if o.Pin == "" {
				return d, errors.New("destroy.in-use: missing inventory proof")
			}
			d.Pin = o.Pin
		}
	case o.State == "foreign" || o.Identity != "" && o.Identity != rec.Identity:
		return d, diagnostics.ErrIdentityMismatch.Twin()
	default:
		return d, errors.New("safety.unknown-state")
	}
	return d, nil
}

func (r Retirement) Preview(ctx context.Context) ([]Decision, error) {
	steps := r.Operation.Plan.Steps
	// A native child belongs to exactly one publication. A corrupt
	// continuation must never dispatch duplicate removers.
	seen := make(map[string]bool, len(steps))
	for _, s := range steps {
		if s.ID == "" || seen[s.ID] {
			return nil, errors.New("destroy.in-use: duplicate or empty retirement target")
		}
		seen[s.ID] = true
		for _, id := range s.RetireWith {
			if id == "" || seen[id] {
				return nil, errors.New("destroy.in-use: overlapping retirement inventories")
			}
			seen[id] = true
		}
	}
	result := make([]Decision, len(steps))
	err := parallel.Run(ctx, stepTasks(steps, r.Drivers, true), parallel.Independent, func(ctx context.Context, i int) error {
		s := steps[i]
		if deadline(s) == 0 {
			return errors.New("invalid step timeout")
		}
		stepCtx, stop := context.WithTimeout(ctx, deadline(s))
		stepCtx, finish := r.Track.start(stepCtx, i, s.ID, true)
		d, err := r.inspect(stepCtx, s)
		if err == nil {
			err = stepCtx.Err()
		}
		finish(err == nil)
		stop()
		if err != nil {
			return fmt.Errorf("%s: %w", s.ID, err)
		}
		result[i] = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Process a reverse topological order. A failure leaves the intent and
// every prerequisite in place so that a continuation can observe first.
func (r Retirement) Execute(ctx context.Context, approved []Decision) error {
	if err := r.State.checkPlan(r.Operation); err != nil {
		return err
	}
	current, err := r.Preview(ctx)
	if err != nil {
		return err
	}
	if !slices.Equal(current, approved) {
		return errors.New("retirement changed during review")
	}
	r.State.Last = r.Operation
	if r.State.Retired == nil {
		r.State.Retired = map[string][]Record{}
	}
	if err = r.Save(r.State); err != nil {
		return err
	}
	// Drivers and checks read the reviewed snapshot. Only the journal
	// updates the live records, always under its lock.
	published := *r.State
	published.Records = maps.Clone(r.State.Records)
	published.Retired = maps.Clone(r.State.Retired)
	defer func() { *r.State = published }()
	j := newJournal(ctx)
	defer j.cancel(nil)
	steps := r.Operation.Plan.Steps
	err = parallel.Run(j.ctx, stepTasks(steps, r.Drivers, true), parallel.Independent, func(ctx context.Context, i int) error {
		s := steps[i]
		bounded, stop := context.WithTimeout(ctx, deadline(s))
		defer stop()
		bounded, finish := r.Track.start(bounded, i, s.ID, false)
		err := r.retireStep(bounded, s, approved[i], j, &published)
		finish(err == nil)
		if err != nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("safety.unknown-state: %s exceeded %s", s.ID, deadline(s))
		}
		return err
	})
	if cause := context.Cause(j.ctx); cause != nil {
		return cause
	}
	if err != nil {
		return err
	}
	r.Operation.Complete = true
	r.Operation.Ended = time.Now().UTC()
	return r.Save(&published)
}

func (r Retirement) retireStep(ctx context.Context, s plan.Step, approved Decision, j *journal, live *State) error {
	save := func(rec Record) error {
		return j.write(ctx, func() error {
			live.Records[s.ID] = rec
			return r.Save(live)
		})
	}
	d, err := r.inspect(ctx, s)
	if err != nil {
		return err
	}
	if d != approved {
		return errors.New("retirement evidence changed")
	}
	if d.Decision == "retired" {
		return nil
	}
	rec := r.State.Records[s.ID]
	if d.Decision == "retain" {
		rec.Disposition = "retain"
		return save(rec)
	}
	if s.Binding != nil && (s.Action == "detach" || s.Action == "remove") {
		if rec.Outcome == "retiring" && (rec.Disposition != s.Action || rec.Receiver != r.Receivers[s.ID]) {
			return errors.New("destroy.in-use: retirement changed")
		}
		if writer, ok := r.Drivers[s.ID].(Withdrawer); ok {
			if rec.Withdrawal != "" && rec.Withdrawal != writer.Withdrawal() {
				return errors.New("destroy.in-use: reviewed withdrawal changed")
			}
			rec.Withdrawal = writer.Withdrawal()
		}
		rec.Disposition = s.Action
		rec.Receiver = r.Receivers[s.ID]
	}
	rec.Operation = r.Operation.ID
	// Native installation material and add-on outputs both belong to the
	// provisioning attempt. A retry must address the same withdrawal.
	if rec.RetirementID == "" {
		rec.RetirementID = r.Operation.ID
	}
	rec.StopRequired = r.CheckStopped != nil && (d.Decision == "remove" || d.Decision == "detach")
	if rec.StopRequired {
		rec.RetirementAttempt++
		rec.RetirementPin = d.Pin
		if ctx, rec.Worker, err = r.Dispatch.start(ctx); err != nil {
			return err
		}
	}
	rec.Outcome = "retiring"
	rec.ObservedAt = time.Now().UTC()
	if err = save(rec); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	acting, finish := r.Output.start(ctx, s.ID)
	defer finish(true)
	kept := func() error {
		if path := finish(true); path != "" {
			rec.Output = path
			return save(rec)
		}
		return nil
	}
	if d.Decision == "detach" {
		if driver, ok := r.Drivers[s.ID].(Detacher); ok {
			err = driver.Detach(acting, s, rec)
			if keepErr := kept(); err == nil {
				err = keepErr
			}
			if err != nil {
				return err
			}
		}
	}
	if d.Decision == "remove" {
		driver := r.Drivers[s.ID].(Remover)
		actionErr := RemovalInput(s, driver.Remove(acting, s, rec))
		if err = kept(); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if actionErr != nil && rec.StopRequired {
			return errors.Join(errors.New("safety.unknown-state: verify worker termination before resuming removal"), actionErr)
		}
		// Synchronous return lets this call inspect the postcondition.
		// A restarted process must pass the durable worker gate first.
		after, err := r.observe(ctx, s, rec)
		if err != nil || after.Decision != "absent" {
			return errors.Join(diagnostics.ErrAbsenceNotProved, err, actionErr)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return j.write(ctx, func() error {
		if r.Cleanup != nil {
			if err = r.Cleanup(s.ID, rec); err != nil {
				return err
			}
		}
		rec.StopRequired = false
		rec.Outcome = "removed"
		if s.Action == "detach" {
			rec.Outcome = "detached"
		}
		if s.Action == "forget" {
			rec.Outcome = "forgotten"
		} else if s.Action == "release" {
			rec.Outcome = "released"
		}
		rec.ObservedAt = time.Now().UTC()
		// Publish all subordinate retirements with the parent's verified
		// absence. No intermediate snapshot may orphan a native child.
		for _, id := range s.RetireWith {
			child := live.Records[id]
			child.Operation, child.RetirementID, child.ObservedAt, child.Outcome = rec.Operation, rec.RetirementID, rec.ObservedAt, "removed"
			live.Retired[id] = append(live.Retired[id], child)
			delete(live.Records, id)
		}
		live.Retired[s.ID] = append(live.Retired[s.ID], rec)
		delete(live.Records, s.ID)
		return r.Save(live)
	})
}
