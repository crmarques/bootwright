package cli

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type operationInfo struct {
	ID            string            `json:"id,omitempty"`
	Commits       map[string]string `json:"commits,omitempty"`
	ContinuedFrom string            `json:"continuedFrom,omitempty"`
	ReplannedFrom string            `json:"replannedFrom,omitempty"`
	RecoveryPoint string            `json:"recoveryPoint,omitempty"`
	AcceptanceID  string            `json:"acceptanceId,omitempty"`
}

type reviewStep struct {
	Progress *engine.CheckProgress `json:"progress,omitempty"`
	Name     string                `json:"name"`
	Decision string                `json:"decision"`
	Reason   string                `json:"reason,omitempty"`
	Note     string                `json:"note,omitempty"`
	Pin      string                `json:"pin,omitempty"`
	plan.Step
}
type reviewObject struct {
	Kind  string       `json:"kind"`
	Name  string       `json:"name"`
	Steps []reviewStep `json:"steps"`
}
type reviewPlan struct {
	Goals   []string         `json:"goals"`
	Objects []reviewObject   `json:"objects"`
	Effects []map[string]any `json:"sensitiveEffects,omitempty"`
}

// Keep the public view separate from the pinned execution graph. A step
// retains its dependency IDs even when objects interleave in the graph.
func review(p *plan.Plan, decisions []engine.Decision) *reviewPlan {
	out := &reviewPlan{Goals: p.Goals, Objects: []reviewObject{}}
	positions := map[string]int{}
	for i, s := range p.Steps {
		at, ok := positions[s.Object]
		if !ok {
			at = len(out.Objects)
			positions[s.Object] = at
			kind, name, _ := strings.Cut(s.Object, "/")
			out.Objects = append(out.Objects, reviewObject{Kind: kind, Name: name})
		}
		d := decisions[i]
		obj := &out.Objects[at]
		item := reviewStep{Name: cmp.Or(s.FlowStep, s.Action), Decision: d.Decision, Reason: d.Reason, Note: d.Note, Pin: d.Pin, Step: s}
		if d.Progress.Step != "" {
			item.Progress = &d.Progress
		}
		obj.Steps = append(obj.Steps, item)
	}
	return out
}

type objectResult struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
}

func outcome(s reviewStep, state *engine.State, op *engine.Operation) string {
	if s.Decision == "retain" && state.Records[s.ID].Disposition == "retain" {
		return "done"
	}
	if s.Decision == "retired" || op == nil {
		return "unchanged"
	}
	if r, ok := state.Records[s.ID]; ok && r.Operation == op.ID {
		switch r.Outcome {
		case "done":
			if s.Decision == "unchanged" {
				return "unchanged"
			}
			return "done"
		case "failed", "waiting":
			return r.Outcome
		default:
			return "unknown"
		}
	}
	if history := state.Retired[s.ID]; len(history) > 0 && history[len(history)-1].Operation == op.ID {
		return "done"
	}
	if stop, ok := op.Stops[s.ID]; ok {
		return stop.Outcome
	}
	return "blocked"
}

var outcomeOrder = []string{"unknown", "failed", "blocked", "waiting", "done", "unchanged"}

func combinedOutcome(current, next string) string {
	rank := slices.Index(outcomeOrder, next)
	if rank < 0 {
		return "unknown"
	}
	if current == "" || rank < slices.Index(outcomeOrder, current) {
		return next
	}
	return current
}

// Determine outcomes from actual operation records. An earlier successful
// run cannot establish the outcome of a newly interrupted attempt.
func (c *command) finish(p *reviewPlan, state *engine.State, op *engine.Operation) {
	if op != nil {
		if c.operationInfo == nil {
			c.operationInfo = &operationInfo{}
		}
		info := c.operationInfo
		info.ID, info.Commits = op.ID, op.Commits
		info.ContinuedFrom, info.ReplannedFrom, info.RecoveryPoint = op.ContinuedFrom, op.ReplannedFrom, c.recoverPoint
	}
	order := outcomeOrder
	results := make([]objectResult, 0, len(p.Objects))
	for _, obj := range p.Objects {
		rank := len(order) - 1
		for _, step := range obj.Steps {
			rank = min(rank, slices.Index(order, outcome(step, state, op)))
		}
		results = append(results, objectResult{obj.Kind, obj.Name, order[rank]})
	}
	c.finished = true
	c.result = map[string]any{"objects": results}
}

type appliedStep struct {
	Object    string            `json:"object"`
	Outcome   string            `json:"outcome"`
	Observed  time.Time         `json:"observedAt,omitzero"`
	Blueprint string            `json:"blueprint,omitempty"`
	Children  map[string]string `json:"childRevisions,omitempty"`
}

func appliedRevisions(s *engine.State) map[string]appliedStep {
	result := map[string]appliedStep{}
	for id, r := range s.Records {
		step := appliedStep{Object: r.Object, Outcome: r.Outcome, Observed: r.ObservedAt}
		if r.Outcome == "done" {
			step.Blueprint = r.Commit
			for _, receipt := range r.Receipts {
				if receipt.Kind == "Revision" {
					if step.Children == nil {
						step.Children = map[string]string{}
					}
					step.Children[receipt.Name] = receipt.UID
				}
			}
		}
		result[id] = step
	}
	return result
}
