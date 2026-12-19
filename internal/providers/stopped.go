package providers

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/protected"
)

type workerStop struct {
	Context   string    `json:"context"`
	Step      string    `json:"step"`
	Operation string    `json:"operation"`
	Attempt   int       `json:"attempt"`
	Request   string    `json:"request"`
	Pin       string    `json:"pin"`
	Stopped   bool      `json:"stopped"`
	Checked   time.Time `json:"checked"`
	Expires   time.Time `json:"expires"`
}

func (p workerStop) valid(owner string, s plan.Step, r engine.Record) bool {
	attempt, pin := r.Attempt, r.ApprovedPin
	if r.Outcome == "retiring" {
		attempt, pin = r.RetirementAttempt, r.RetirementPin
	}
	return p.Context == owner && owner != "" && p.Step == s.ID && p.Operation == r.Operation && r.Operation != "" && p.Request == r.Request && r.Request == s.Request && p.Pin == pin && p.Attempt > 0 && p.Attempt == attempt && p.Stopped && !p.Checked.Before(r.ObservedAt)
}

// Dispatch records this process as the worker of a new attempt and marks the
// processes started for it (SAFETY-60).
func Dispatch(processes nativeexec.Processes) engine.Dispatcher {
	return func(ctx context.Context) (context.Context, *engine.Worker, error) {
		w, err := processes.Self()
		if err != nil {
			return ctx, nil, fmt.Errorf("safety.unknown-state: the identity of this worker cannot be read, so nothing was dispatched: %w", err)
		}
		recorded := engine.Worker(w)
		return nativeexec.WithWorker(ctx, w.Marker), &recorded, nil
	}
}

// Local state mutations use the workspace lock and their own CAS. A remote
// write that lost its result needs its worker's stop first: Bootwright's own
// proof (SAFETY-61), else a stop proof file (SAFETY-56).
func CheckStopped(owner string, drivers map[string]engine.Driver, processes nativeexec.Processes) func(plan.Step, engine.Record) error {
	return func(s plan.Step, r engine.Record) error {
		if s.Action == "generate" || s.Action == "require" {
			return nil
		}
		// A step without a driver, such as an add-on step that retires with its
		// target, never admits itself; the process check and stop proof still apply.
		driver := drivers[s.ID]
		why := "recorded no worker identity"
		if r.Worker != nil {
			live, err := processes.Survivors(nativeexec.Worker(*r.Worker))
			switch {
			case err != nil:
				why = "has a worker that Bootwright cannot check (" + strings.TrimPrefix(err.Error(), "safety.unknown-state: ") + ")"
			case len(live) > 0:
				return running(r, live)
			default:
				if _, observed := driver.(engine.RemoteObserved); observed {
					return nil
				}
				why = "ended on this controller, but the driver of this step cannot show that its remote work stopped"
				if driver == nil {
					why = "ended on this controller, but this step has no driver to observe its remote work"
				}
			}
		} else if driver == nil {
			why += ", and this step has no driver to observe its remote work"
		}
		path := protected.Stopped.Path(owner, digest(s.ID))
		var proof workerStop
		if _, err := protected.Stopped.Admit(path, owner, time.Now(), &proof, func() bool { return proof.valid(owner, s, r) }); err == nil {
			return nil
		}
		return missingStop(s, r, path, why)
	}
}

func recordedAttempt(r engine.Record) (int, string) {
	if r.Outcome == "retiring" {
		return r.RetirementAttempt, r.RetirementPin
	}
	return r.Attempt, r.ApprovedPin
}

// SAFETY-61: a process of the attempt that still runs is named and left alone.
func running(r engine.Record, live []nativeexec.Survivor) error {
	attempt, _ := recordedAttempt(r)
	named, pids := make([]string, len(live)), make([]string, len(live))
	for i, p := range live {
		pids[i] = strconv.Itoa(p.PID)
		named[i] = fmt.Sprintf("%d (%s, group %d, session %d)", p.PID, cmp.Or(p.Command, "?"), p.Group, p.Session)
	}
	return fmt.Errorf("safety.unknown-state: attempt %d of operation %s still runs on this controller as process %s; Bootwright leaves them alone: wait for them to end, or stop all of them with sudo kill %s, then resume, which names any process of the attempt that is left", attempt, r.Operation, strings.Join(named, ", "), strings.Join(pids, " "))
}

// SAFETY-62: without a stop that Bootwright can admit itself only the stop
// proof file admits.
func missingStop(s plan.Step, r engine.Record, path, why string) error {
	attempt, pin := recordedAttempt(r)
	return fmt.Errorf("safety.unknown-state: attempt %d of operation %s %s; check that nothing of it still works, then write the stop proof %s as root with context, step %q, operation %q, attempt %d, request %q, pin %q, stopped true, and checked and expires at most 15 minutes apart", attempt, r.Operation, why, path, s.ID, r.Operation, attempt, r.Request, pin)
}
func retryAllocation(s plan.Step, r engine.Record, pin string) bool {
	return s.Action != "destroy" && r.StopRequired && r.Outcome == "unknown" && r.Creator != "" && r.Attempt > 0 && r.Identity == "" && len(r.Receipts) == 0 && r.Request == s.Request && r.Immutable == s.Immutable && pin != "" && pin == r.ApprovedPin
}
func absentAllocation(s plan.Step, r engine.Record, pin string) engine.Observation {
	o := engine.Observation{State: "absent", Stopped: true, Pin: pin}
	if retryAllocation(s, r, pin) {
		o.RetrySafe = true
		o.Continuation = "retry-allocation"
	}
	return o
}

func resumableCeph(live object, r engine.Record, pin, request string) bool {
	return r.StopRequired && r.Outcome == "unknown" && r.Attempt > 0 && r.Creator != "" && r.Identity == "" && r.Request == request && pin != "" && r.ApprovedPin == pin && live["owned"] == true && live["exists"] == true && live["partial"] == true && live["ready"] == false && live["removed"] == false && (live["health"] == "HEALTH_OK" || live["health"] == "HEALTH_WARN") && textField(live, "incarnation") != "" && textField(live, "fsid") != ""
}
