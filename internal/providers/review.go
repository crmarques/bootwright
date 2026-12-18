package providers

import (
	"errors"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// These capabilities supply evidence only. They cannot grant approval.
type diskReviewer interface {
	diskEffects(diskReview, engine.Decision) ([]object, error)
}

type diskReview struct {
	records map[string]engine.Record
	drivers map[string]engine.Driver
}

type trustSource interface {
	TrustSource() string
}

type inputTrust interface {
	inputTrust(plan.Step) (object, error)
}

// ReviewEffects binds a preview to its exact plan. Missing disk proof
// blocks the affected decision in place. Preserve a stable consent order
// across retries: disks, sorted trust transitions, then step sources.
func ReviewEffects(run engine.Execution, decisions []engine.Decision) ([]map[string]any, error) {
	op := run.Operation
	if len(decisions) != len(op.Plan.Steps) {
		return nil, errors.New("incomplete preview")
	}
	review := diskReview{run.State.Records, run.Drivers}
	var disks, sources []object
	for i, d := range decisions {
		step := op.Plan.Steps[i]
		if step.ID != d.Step {
			return nil, errors.New("preview step does not match plan")
		}
		if t := d.TakeBack; t != nil {
			sources = append(sources, object{"class": "trust", "action": "take back", "object": step.Object, "step": step.ID,
				"identity": t.Identity, "mark": t.Mark, "creator": t.Creator, "decision": d.Decision})
			continue
		}
		switch d.Decision {
		case "create", "update", "prepare":
		default:
			continue
		}
		driver := run.Drivers[d.Step]
		if driver == nil {
			return nil, errors.New("missing preview driver")
		}
		if reviewer, ok := driver.(diskReviewer); ok {
			effects, err := reviewer.diskEffects(review, d)
			if err != nil {
				decisions[i].Decision, decisions[i].Reason = "blocked", "safety.isolation-required"
				if errors.Is(err, diagnostics.ErrDiskAmbiguous) {
					decisions[i].Reason = string(diagnostics.ErrDiskAmbiguous)
				}
				decisions[i].Note = inspectionNote(err)
				if decisions[i].Note == "" {
					decisions[i].Note = "Cannot prove the target disk identity or exclusive control. Check the hardware, allocation and prior installation records."
				}
				continue
			}
			disks = append(disks, effects...)
		}
		if declared, ok := driver.(inputTrust); ok {
			effect, err := declared.inputTrust(step)
			if errors.Is(err, delivery.PendingInput) {
				decisions[i].Decision, decisions[i].Reason = "blocked", "safety.unknown-state"
				decisions[i].Note = "An input of this step that asks for consent comes from another binding's output that is not available yet. Apply the producing binding first, then review the plan again."
				continue
			}
			if err != nil {
				return nil, err
			}
			if effect != nil {
				sources = append(sources, effect)
			}
		}
		supplier, ok := driver.(trustSource)
		if !ok {
			continue
		}
		source := supplier.TrustSource()
		if source == "" {
			continue
		}
		prior := run.State.Records[d.Step]
		effect := object{
			"class": "trust", "object": step.Object, "identity": step.ID, "source": source,
			"request": step.Request, "priorRequest": prior.Request, "continuation": d.Continuation,
			"pin": d.Pin, "decision": d.Decision, "commits": op.Commits,
			"releaseRebuild": op.ReleaseRebuild, "releaseTargets": op.ReleaseTargets, "rebuilds": op.Rebuilds,
		}
		if step.ServiceTag != "" && step.ServiceTag == prior.ServiceTag && prior.ServiceImage != "" && step.ServiceImage != prior.ServiceImage {
			effect["code"] = "trust.content-changed"
			effect["previousImage"], effect["image"] = prior.ServiceImage, step.ServiceImage
		}
		sources = append(sources, effect)
	}
	effects := disks
	for _, name := range slices.Sorted(maps.Keys(op.Trust)) {
		effects = append(effects, object{"class": "trust", "object": "Secret/" + name, "transition": op.Trust[name]})
	}
	return append(effects, sources...), nil
}
