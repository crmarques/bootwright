package engine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
)

// A live route may need the new staged ref before it can be read.
// Deferral for a recorded object can authorize only a read and receipt
// refresh. A create, update or identity change needs a fresh preview.
func waitForStage(s plan.Step, r Record) bool {
	if r.Outcome != "done" || r.Identity == "" || r.Request == s.Request {
		return false
	}
	switch s.Action {
	case "authorize", "adopt", "reconcile", "activate":
		return true
	}
	return false
}

// A done placement waits for a planned producer to refresh its outputs
// (PACKAGES-55). The deferral authorizes only a read and receipt refresh.
func waitForOutputs(s plan.Step, r Record) bool {
	return s.Action == "placeSecrets" && r.Outcome == "done" && r.Identity != ""
}

func deferred(s plan.Step, r Record) bool {
	return waitForStage(s, r) || waitForOutputs(s, r)
}

func (e Execution) inspect(ctx context.Context, s plan.Step, rec Record) (Decision, Observation) {
	d := Decision{Step: s.ID, Decision: "blocked"}
	if history := e.State.Retired[s.ID]; len(history) > 0 && (history[len(history)-1].Outcome == "forgotten" || history[len(history)-1].Disposition == "detach" || history[len(history)-1].Disposition == "remove") {
		d.Reason = "safety.isolation-required"
		return d, Observation{}
	}
	if rec.Outcome == "retiring" {
		d.Reason = "safety.unknown-state"
		d.Note = "the removal by operation " + rec.Operation + " is unfinished"
		d.Next = e.State.resume(rec)
		return d, Observation{}
	}
	if rec.StopRequired {
		if err := checkStopped(e.CheckStopped, s, rec); err != nil {
			d.Reason = "safety.unknown-state"
			d.Note = strings.TrimPrefix(err.Error(), d.Reason+": ")
			if d.Next = nextOf(err); d.Next == "" {
				d.Next = e.State.resume(rec)
			}
			return d, Observation{}
		}
	}
	if changedImmutable(s, rec) {
		d.Reason = "apply.immutable-field-changed"
		return d, Observation{}
	}
	if pendingCreationChanged(s, rec) {
		d.Reason = "apply.pending-object"
		return d, Observation{}
	}
	driver := e.Drivers[s.ID]
	if driver == nil {
		d.Reason = "native verification unavailable"
		return d, Observation{}
	}
	o, err := driver.Observe(ctx, s, rec)
	if err != nil {
		if errors.Is(err, AwaitingInput) && (rec.Outcome == "" || deferred(s, rec)) && len(s.Needs) > 0 {
			d.Decision = "prepare"
			d.Reason = "waiting for a planned input"
			return d, Observation{}
		}
		d.Note = o.Note
		d.Next = nextOf(err)
		if hint := diagnostics.CheckHint(err); hint != "" {
			d.Note = hint
		}
		d.Reason = "safety.unknown-state"
		if code, ok := diagnostics.RefusalCode(err); ok {
			d.Reason = code
		}
		return d, Observation{}
	}
	if !Answers(o.State) {
		d.Reason = "safety.unknown-state"
		d.Note = "the driver answered " + strconv.Quote(o.State) + ", which is none of " + strings.Join(observationAnswers, ", ") + " (PLAN-20)"
		return d, Observation{}
	}
	d.Note = o.Note
	d.Pin = o.Pin
	d.Continuation = o.Continuation
	switch o.State {
	case "foreign":
		d.Reason = "safety.foreign"
	case "absent":
		if !o.Stopped && s.OptionalSecret && s.Action == "verify" && rec.Identity == "" {
			d.Decision = "unchanged"
		} else if !o.Stopped {
			d.Reason = "safety.unknown-state"
		} else if rec.Outcome != "" && rec.Outcome != "done" && !(o.RetrySafe && rec.Request == s.Request) {
			d.Reason = "apply.pending-object"
		} else {
			d.Decision = "create"
		}
	case "present":
		switch {
		case o.Identity == "" || !o.Verified && !o.LiveDrift:
			d.Reason = "safety.unknown-state"
		case unrecorded(rec) && o.TakeBack != nil:
			// SAFETY-9: only this context's mark with the creation it names
			// proposes a take back; anything less stays foreign.
			if t := o.TakeBack; t.Mark == "" || t.Creator == "" {
				d.Reason = "safety.foreign"
			} else {
				d.Decision = "record"
				d.TakeBack = &TakeBack{Identity: o.Identity, Mark: t.Mark, Creator: t.Creator}
			}
		case unrecorded(rec) && !o.Claimed && !declarative(s.Action):
			d.Reason = "safety.foreign"
		case rec.Identity != "" && rec.Identity != o.Identity && rec.Identity == o.Supersedes && o.Verified && rec.Request == s.Request && rec.Outcome == "done":
			d.Decision = "record"
		case rec.Identity != "" && rec.Identity != o.Identity:
			d.Reason = "safety.foreign"
		case o.LiveDrift && rec.Outcome == "done":
			// PLAN-70. A live change without an update path blocks and
			// never falls back to replacement or removal.
			if contract, err := s.Lifecycle(); err == nil && contract.Update == plan.UpdateUnsupported {
				d.Reason = "apply.update-unsupported"
				if d.Note == "" {
					kind, _, _ := strings.Cut(s.Object, "/")
					d.Note = "this build has no update path for " + kind
				}
				break
			}
			d.Decision = "update"
		case !o.Verified:
			d.Reason = "apply.pending-object"
		case o.Advanced && o.Verified && rec.Identity == o.Identity && rec.Request == s.Request && rec.Outcome == "done":
			d.Decision = "record"
		case o.Verified && o.Refresh && rec.Request != s.Request:
			d.Decision = "record"
		case rec.Request != "" && rec.Request != s.Request:
			d.Reason = "request changed and requires provider review"
		default:
			d.Decision = "unchanged"
		}
	case "partial":
		if o.Stopped && o.RetrySafe && rec.Request == s.Request && rec.Outcome != "" && rec.Outcome != "done" {
			d.Decision = "create"
		} else {
			d.Reason = "apply.pending-object"
		}
	default:
		d.Reason = "safety.unknown-state"
	}
	return d, o
}

var errNoStopCheck = errors.New("safety.unknown-state: this command cannot check that the worker of the recorded attempt stopped")

func checkStopped(check func(plan.Step, Record) error, s plan.Step, r Record) error {
	if check == nil {
		return errNoStopCheck
	}
	return check(s, r)
}

// resume names the command that continues the unfinished operation
// (SAFETY-62). With no unfinished operation there is nothing to resume.
func (st *State) resume(Record) string {
	if st == nil || st.Last == nil || st.Last.Complete || st.Last.ID == "" {
		return ""
	}
	return "bootwright operation resume --context <context> --id " + st.Last.ID
}

var observationAnswers = []string{"present", "absent", "partial", "foreign", "unknown"}

func Answers(state string) bool {
	return slices.Contains(observationAnswers, state)
}

func unrecorded(r Record) bool {
	return r.Identity == "" && r.Outcome == "" && r.Creator == ""
}

// These actions own no native object, so a present answer without a
// record grants no authority over it.
func declarative(action string) bool {
	switch action {
	case "verify", "declare", "generate", "enroll", "verifyEngine":
		return true
	}
	return false
}

func creationChanged(s plan.Step, r Record) bool {
	return r.Initial != s.Initial || !reflect.DeepEqual(s.Profile, r.Profile)
}
func pendingCreationChanged(s plan.Step, r Record) bool {
	return r.Creator != "" && r.Outcome != "done" && creationChanged(s, r)
}

func changedImmutable(s plan.Step, r Record) bool {
	for name, value := range s.ImmutableMembers {
		if recorded, ok := r.ImmutableMembers[name]; ok && recorded != value {
			return true
		}
	}
	return r.Request != "" && r.Immutable != s.Immutable
}

func (e Execution) Preview(ctx context.Context, observe bool) []Decision {
	steps := e.Operation.Plan.Steps
	decisions := make([]Decision, len(steps))
	machines := map[string]int{}
	for i, s := range steps {
		if strings.HasPrefix(s.ID, "Machine/") {
			machines[s.ID] = i
		}
	}
	unavailable := func(i int, target string) bool {
		j, ok := machines[target]
		if !ok || i == j {
			return false
		}
		d := decisions[j]
		return d.Decision == "blocked" && (d.Reason == "access.not-ready" || d.Reason == "trust.host-key-not-trusted")
	}
	inspect := func(ctx context.Context, i int) error {
		s := steps[i]
		r := e.State.Records[s.ID]
		d := Decision{Step: s.ID, Decision: "observe"}
		if deadline(s) == 0 {
			d.Decision, d.Reason = "blocked", "invalid step timeout"
		} else if observe && s.Action == "ansible" && unavailable(i, s.Target) {
			// The target already failed its SSH check. A second connection would
			// obscure the actionable refusal with an unrelated playbook error.
			d.Decision, d.Reason = "prepare", "waiting for SSH access to "+s.Target
		} else if observe {
			stepCtx, cancel := context.WithTimeout(ctx, deadline(s))
			stepCtx, finish := e.Track.start(stepCtx, i, s.ID, true)
			trace := &progress{}
			d, _ = e.inspect(context.WithValue(stepCtx, progressKey{}, trace), s, r)
			if stepCtx.Err() != nil {
				d.Decision, d.Reason = "blocked", "safety.unknown-state"
			}
			if d.Decision == "blocked" && (trace.recorded() || stepCtx.Err() != nil) {
				d.Progress = *trace.result(s, stepCtx.Err() != nil)
				d.Progress.Code = d.Reason
			}
			finish(d.Decision != "blocked")
			cancel()
		} else if changedImmutable(s, r) {
			d.Decision, d.Reason = "blocked", "apply.immutable-field-changed"
		} else if pendingCreationChanged(s, r) {
			d.Decision, d.Reason = "blocked", "apply.pending-object"
		} else if strings.HasPrefix(s.Object, "Secret/") && r.Identity != "" && r.Identity != e.Operation.SecretVersions[strings.TrimPrefix(s.Object, "Secret/")] {
			d.Decision = "review"
		} else if r.Outcome == "done" && r.Request == s.Request {
			d.Decision = "unchanged"
		} else if r.Request != "" && r.Request != s.Request {
			d.Decision = "review"
		}
		if d.Decision != "blocked" && r.Outcome == "done" && creationChanged(s, r) {
			d.Note = strings.TrimSpace(d.Note + " apply.initial-field-changed: new settings apply at the next creation")
		}
		decisions[i] = d
		return nil
	}
	var err error
	if observe {
		err = parallel.Run(ctx, stepTasks(steps, e.Drivers, false), parallel.Independent, inspect)
	} else {
		err = parallel.Each(ctx, len(steps), inspect)
	}
	if err != nil {
		for i, s := range steps {
			if decisions[i].Step == "" {
				decisions[i] = Decision{Step: s.ID, Decision: "blocked", Reason: "safety.unknown-state"}
			}
		}
	}
	return decisions
}
