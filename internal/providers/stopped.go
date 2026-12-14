package providers

import (
	"path/filepath"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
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

func (p workerStop) valid(now time.Time, owner string, s plan.Step, r engine.Record) bool {
	attempt, pin := r.Attempt, r.ApprovedPin
	if r.Outcome == "retiring" {
		attempt, pin = r.RetirementAttempt, r.RetirementPin
	}
	return p.Context == owner && owner != "" && p.Step == s.ID && p.Operation == r.Operation && r.Operation != "" && p.Request == r.Request && r.Request == s.Request && p.Pin == pin && p.Attempt > 0 && p.Attempt == attempt && p.Stopped && !p.Checked.Before(r.ObservedAt) && !p.Checked.After(now) && now.Before(p.Expires) && p.Expires.Sub(p.Checked) <= 15*time.Minute
}

// Local state mutations use the workspace lock and their own CAS. Remote
// writes need independent evidence when the executor lost its result.
func CheckStopped(owner string, drivers map[string]engine.Driver) func(plan.Step, engine.Record) bool {
	return func(s plan.Step, r engine.Record) bool {
		if s.Action == "generate" || s.Action == "require" {
			return true
		}
		var proof workerStop
		return drivers[s.ID] != nil && protectedDocument(filepath.Join("/etc/bootwright/stopped", owner, digest(s.ID)+".json"), &proof) == nil && proof.valid(time.Now(), owner, s, r)
	}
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
