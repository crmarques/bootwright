package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/plan"
)

// Remover must prove native ownership at the mutation boundary. The
// execution engine independently checks absence before retiring a record.
type Remover interface {
	Driver
	Remove(context.Context, plan.Step, Record) error
}

type Retirement struct {
	Track        StepTracker
	CheckStopped func(plan.Step, Record) bool
	State        *State
	Operation    *Operation
	Receivers    map[string]string
	Drivers      map[string]Driver
	Check        map[string]func(context.Context) error
	Save         func(*State) error
	Cleanup      func(string, Record) error
}

func (r Retirement) inspect(ctx context.Context, s plan.Step) (Decision, error) {
	rec := r.State.Records[s.ID]
	if rec.StopRequired && (r.CheckStopped == nil || !r.CheckStopped(s, rec)) {
		return Decision{}, errors.New("safety.unknown-state: verify worker termination before retirement")
	}
	return r.observe(ctx, s)
}

func (r Retirement) observe(ctx context.Context, s plan.Step) (Decision, error) {
	rec, ok := r.State.Records[s.ID]
	d := Decision{Step: s.ID, Decision: "retired", Pin: rec.Identity}
	if !ok {
		return d, nil
	}
	for _, id := range s.RetireWith {
		child := r.State.Records[id]
		if s.Action != "destroy" || id == s.ID || child.Object != id || child.Identity == "" || child.Creator == "" || child.Outcome != "done" || child.Recipe != nil {
			return d, errors.New("destroy.in-use: invalid dependent inventory")
		}
	}
	if s.Action == "forget" {
		d.Decision = "forget"
		return d, nil
	}
	if rec.Request != s.Request || rec.Identity == "" {
		return d, errors.New("safety.unknown-state")
	}
	if check := r.Check[s.ID]; check != nil {
		if err := check(ctx); err != nil {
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
	if err != nil {
		return d, err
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
		return d, errors.New("safety.identity-mismatch")
	default:
		return d, errors.New("safety.unknown-state")
	}
	return d, nil
}

func (r Retirement) Preview(ctx context.Context) ([]Decision, error) {
	var result []Decision
	for i, s := range r.Operation.Plan.Steps {
		if deadline(s) == 0 {
			return nil, errors.New("invalid step timeout")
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
			return nil, fmt.Errorf("%s: %w", s.ID, err)
		}
		result = append(result, d)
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
	for i, s := range r.Operation.Plan.Steps {
		if err = ctx.Err(); err != nil {
			return err
		}
		bounded, stop := context.WithTimeout(ctx, deadline(s))
		bounded, finish := r.Track.start(bounded, i, s.ID, false)
		err = r.retireStep(bounded, s, approved[i])
		finish(err == nil)
		expired := errors.Is(bounded.Err(), context.DeadlineExceeded)
		stop()
		if err != nil {
			if expired {
				return fmt.Errorf("safety.unknown-state: %s exceeded %s", s.ID, deadline(s))
			}
			return err
		}
	}
	r.Operation.Complete = true
	r.Operation.Ended = time.Now().UTC()
	return r.Save(r.State)
}

func (r Retirement) retireStep(ctx context.Context, s plan.Step, approved Decision) error {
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
		r.State.Records[s.ID] = rec
		return r.Save(r.State)
	}
	if s.Binding != nil && (s.Action == "detach" || s.Action == "remove") {
		if rec.Outcome == "retiring" && (rec.Disposition != s.Action || rec.Receiver != r.Receivers[s.ID]) {
			return errors.New("destroy.in-use: retirement changed")
		}
		if writer, ok := r.Drivers[s.ID].(interface{ Withdrawal() string }); ok {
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
	}
	rec.Outcome = "retiring"
	rec.ObservedAt = time.Now().UTC()
	r.State.Records[s.ID] = rec
	if err = r.Save(r.State); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if d.Decision == "detach" {
		if driver, ok := r.Drivers[s.ID].(interface {
			Detach(context.Context, plan.Step, Record) error
		}); ok {
			if err = driver.Detach(ctx, s, rec); err != nil {
				return err
			}
		}
	}
	if d.Decision == "remove" {
		driver := r.Drivers[s.ID].(Remover)
		actionErr := driver.Remove(ctx, s, rec)
		if err = ctx.Err(); err != nil {
			return err
		}
		if actionErr != nil && rec.StopRequired {
			return errors.New("safety.unknown-state: verify worker termination before resuming removal")
		}
		// Synchronous return lets this call inspect the postcondition.
		// A restarted process must pass the durable worker gate first.
		after, err := r.observe(ctx, s)
		if err != nil || after.Decision != "absent" {
			return errors.Join(errors.New("destroy: absence not proved"), err, actionErr)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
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
		child := r.State.Records[id]
		child.Operation, child.RetirementID, child.ObservedAt, child.Outcome = rec.Operation, rec.RetirementID, rec.ObservedAt, "removed"
		r.State.Retired[id] = append(r.State.Retired[id], child)
		delete(r.State.Records, id)
	}
	r.State.Retired[s.ID] = append(r.State.Retired[s.ID], rec)
	delete(r.State.Records, s.ID)
	if err = r.Save(r.State); err != nil {
		return err
	}

	return nil
}
