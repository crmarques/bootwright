package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type receiptPresentation struct {
	Operation string `json:"operation"`
	Verb      string `json:"verb"`
	State     string `json:"state"`
	Next      string `json:"next"`
	Stop      string `json:"stop,omitempty"`
}

func displayReceipt(receipt lifecycle.Receipt) receiptPresentation {
	return receiptPresentation{Operation: escapeDisplayLine(receipt.Operation), Verb: escapeDisplayLine(receipt.Verb), State: escapeDisplayLine(receipt.State), Next: escapeDisplayLine(receipt.Next), Stop: escapeDisplayLine(receipt.Stop)}
}

type planStepPresentation struct {
	ID              string                 `json:"id"`
	Description     string                 `json:"description"`
	Kind            string                 `json:"kind"`
	Object          string                 `json:"object"`
	Stage           string                 `json:"stage"`
	DeclaredStage   string                 `json:"declaredStage,omitempty"`
	Phase           string                 `json:"phase,omitempty"`
	Impacts         []string               `json:"impacts"`
	State           string                 `json:"state"`
	Selection       string                 `json:"selection"`
	WaitsOn         string                 `json:"waitsOn"`
	After           []int                  `json:"after"`
	PreviousFailure *statusFailure         `json:"previousFailure,omitempty"`
	Wave            int                    `json:"wave"`
	Consumes        []string               `json:"consumes"`
	Retains         []string               `json:"retains,omitempty"`
	LeavesWith      []string               `json:"leavesWith,omitempty"`
	Nothing         string                 `json:"nothing,omitempty"`
	Survivors       []survivorPresentation `json:"survivors,omitempty"`
	ProofRenewal    *renewalPresentation   `json:"proofRenewal,omitempty"`
}

type renewalPresentation struct {
	Before string `json:"before"`
	Times  int    `json:"times"`
}

func displayRenewal(renewal *lifecycle.ProofRenewal) *renewalPresentation {
	if renewal == nil {
		return nil
	}
	return &renewalPresentation{Before: escapeDisplayLine(renewal.Before), Times: renewal.Times}
}

type survivorPresentation struct {
	Machine   string `json:"machine"`
	RemovedBy string `json:"removedBy,omitempty"`
}

func displaySurvivors(survivors []lifecycle.Survivor) []survivorPresentation {
	if len(survivors) == 0 {
		return nil
	}
	shown := make([]survivorPresentation, 0, len(survivors))
	for _, survivor := range survivors {
		shown = append(shown, survivorPresentation{Machine: escapeDisplayLine(survivor.Machine), RemovedBy: escapeDisplayLine(survivor.RemovedBy)})
	}
	return shown
}

func displayPlanSteps(steps []lifecycle.PlanStep) []planStepPresentation {
	shown := make([]planStepPresentation, 0, len(steps))
	for _, s := range steps {
		shown = append(shown, planStepPresentation{ID: escapeDisplayLine(s.ID), Description: escapeDisplayLine(s.Description), Kind: escapeDisplayLine(s.Kind), Object: escapeDisplayLine(s.Object), Stage: escapeDisplayLine(s.Stage), Phase: escapeDisplayLine(s.Phase), Impacts: displayLines(s.Impacts), State: escapeDisplayLine(s.State), Selection: escapeDisplayLine(s.Selection), WaitsOn: escapeDisplayLine(s.WaitsOn), After: append([]int{}, s.After...), Wave: s.Wave, PreviousFailure: displayFailure(s.PreviousFailure), Consumes: displayLines(s.Consumes),
			DeclaredStage: escapeDisplayLine(s.DeclaredStage), Retains: displayLines(s.Retains), LeavesWith: displayLines(s.LeavesWith), Nothing: escapeDisplayLine(s.Nothing), Survivors: displaySurvivors(s.Survivors), ProofRenewal: displayRenewal(s.Renewal)})
	}
	return shown
}

type planBuildPresentation struct {
	RegisteredBy string `json:"registeredBy"`
	Steps        []int  `json:"steps"`
}

type planCheckPresentation struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Remedy  string `json:"remedy"`
}

type planPresentation struct {
	KeepGoing           bool                    `json:"keepGoing,omitempty"`
	Checks              []planCheckPresentation `json:"checks,omitempty"`
	Context             resultContext           `json:"context"`
	Verb                string                  `json:"verb"`
	Steps               []planStepPresentation  `json:"steps"`
	Stages              []string                `json:"stages"`
	Clusters            []string                `json:"clusters,omitempty"`
	Machines            []string                `json:"machines,omitempty"`
	Until               string                  `json:"until,omitempty"`
	Waves               int                     `json:"waves"`
	Widest              int                     `json:"widest"`
	Bound               int                     `json:"bound"`
	Startable           int                     `json:"startable"`
	Later               int                     `json:"later,omitempty"`
	Blocked             int                     `json:"blocked,omitempty"`
	Excluded            int                     `json:"excluded,omitempty"`
	Deferred            int                     `json:"deferred"`
	Continuation        bool                    `json:"continuation"`
	Settled             bool                    `json:"settled,omitempty"`
	Finalizes           bool                    `json:"finalizes"`
	AddsTo              string                  `json:"addsTo,omitempty"`
	Restores            string                  `json:"restores,omitempty"`
	Releases            []string                `json:"releases,omitempty"`
	TakesBack           []string                `json:"takesBack,omitempty"`
	PowersOn            []string                `json:"powersOn,omitempty"`
	Updates             []updatePresentation    `json:"updates,omitempty"`
	Scope               *scopePresentation      `json:"scope,omitempty"`
	Widens              *wideningPresentation   `json:"widens,omitempty"`
	AnotherBuild        *planBuildPresentation  `json:"anotherBuild,omitempty"`
	PowerOff            []string                `json:"powerOff"`
	PowerOffAfterOnline []string                `json:"powerOffAfterOnline"`
	StartsKeptOn        []string                `json:"startsKeptOn,omitempty"`
	AuthorizationSteps  []int                   `json:"authorizationSteps,omitempty"`
	Authorizations      []string                `json:"authorizations,omitempty"`
	Remains             []remainsPresentation   `json:"remains,omitempty"`
	InputDigest         string                  `json:"inputDigest,omitempty"`
	ReviewDigest        string                  `json:"reviewDigest,omitempty"`
	Plan                string                  `json:"plan,omitempty"`
	Receipt             receiptPresentation     `json:"receipt"`
}

func (planPresentation) resultKind() string { return "LifecyclePlan" }

type updatePresentation struct {
	Step    string   `json:"step"`
	Secrets []string `json:"secrets"`
}

func displayPlan(result *lifecycle.PlanResult) planPresentation {
	shown := planPresentation{KeepGoing: result.KeepGoing, Context: resultContext{Name: escapeDisplayLine(result.Context.Name), Mode: escapeDisplayLine(result.Context.Mode)}, Verb: escapeDisplayLine(result.Verb), Steps: displayPlanSteps(result.Steps), Stages: displayLines(result.Stages), Until: escapeDisplayLine(result.Until), Waves: result.Waves, Widest: result.Widest, Bound: result.Bound, Startable: result.Startable, Deferred: result.Deferred, Continuation: result.Continuation, Finalizes: result.Finalizes, Settled: result.Settled, PowerOff: displayLines(result.PowerOff), PowerOffAfterOnline: displayLines(result.PowerOffAfterOnline), Authorizations: displayLines(result.Authorizations), Plan: escapeDisplayLine(result.Plan), Receipt: displayReceipt(result.Receipt)}
	for _, check := range result.Checks {
		shown.Checks = append(shown.Checks, planCheckPresentation{ID: escapeDisplayLine(check.ID), Status: escapeDisplayLine(check.Status), Summary: escapeDisplayLine(check.Summary), Remedy: escapeDisplayLine(check.Remedy)})
	}
	shown.Clusters, shown.Machines = displayLines(result.Clusters), displayLines(result.Machines)
	shown.Later, shown.Blocked, shown.Excluded = result.Later, result.Blocked, result.Excluded
	shown.AuthorizationSteps = slices.Clone(result.AuthorizationSteps)
	shown.InputDigest = escapeDisplayLine(result.InputDigest)
	shown.ReviewDigest = escapeDisplayLine(result.ReviewDigest)
	shown.AddsTo, shown.TakesBack, shown.Scope = escapeDisplayLine(result.AddsTo), displayLines(result.TakesBack), displayScope(result.Scope)
	shown.Restores, shown.PowersOn, shown.StartsKeptOn, shown.Remains = escapeDisplayLine(result.Restores), displayLines(result.PowersOn), displayLines(result.StartsKeptOn), displayRemains(result.Remains)
	shown.Releases = displayLines(result.Releases)
	for _, update := range result.Updates {
		shown.Updates = append(shown.Updates, updatePresentation{Step: escapeDisplayLine(update.Step), Secrets: displayLines(update.Secrets)})
	}
	if w := result.Widens; w != nil {
		shown.Widens = &wideningPresentation{Operation: escapeDisplayLine(w.Operation), From: escapeDisplayLine(w.From), FromClusters: displayLines(w.FromClusters)}
		if len(w.FromObjects) != 0 {
			shown.Widens.FromObjects = displayLines(w.FromObjects)
		}
	}
	if b := result.AnotherBuild; b != nil {
		shown.AnotherBuild = &planBuildPresentation{RegisteredBy: escapeDisplayLine(b.RegisteredBy), Steps: append([]int{}, b.Steps...)}
	}
	return shown
}

type operationPresentation struct {
	KeepGoing         bool                         `json:"keepGoing,omitempty"`
	Remaining         []string                     `json:"remaining,omitempty"`
	UnstartedBranches []string                     `json:"unstartedBranches,omitempty"`
	RetiringWithHosts []string                     `json:"retiringWithHosts,omitempty"`
	Context           resultContext                `json:"context"`
	Verb              string                       `json:"verb"`
	Steps             []planStepPresentation       `json:"steps"`
	Blocks            []operationBlockPresentation `json:"blocks"`
	Settled           bool                         `json:"settled"`
	Recovered         string                       `json:"recovered"`
	NextCommand       string                       `json:"nextCommand"`
	RemainingSteps    *remainingStepsPresentation  `json:"remainingSteps,omitempty"`
	Scope             *scopePresentation           `json:"scope,omitempty"`
	Remains           []remainsPresentation        `json:"remains,omitempty"`
	Receipt           receiptPresentation          `json:"receipt"`
}

func (operationPresentation) resultKind() string { return "LifecycleOperation" }

type remainingStepsPresentation struct {
	Count  int      `json:"count"`
	Stages []string `json:"stages"`
}

type scopePresentation struct {
	Floor            string   `json:"floor"`
	Clusters         []string `json:"clusters"`
	Objects          []string `json:"objects,omitempty"`
	RemovedSteps     []string `json:"removedSteps"`
	KeptSteps        []string `json:"keptSteps"`
	KeptPowerTargets []string `json:"keptPowerTargets"`
}

type remainsPresentation struct {
	Machine string                    `json:"machine,omitempty"`
	Place   string                    `json:"place,omitempty"`
	Lines   []remainsLinePresentation `json:"lines"`
}

type remainsLinePresentation struct {
	Object   string `json:"object"`
	Location string `json:"location"`
	Why      string `json:"why"`
}

func displayRemains(remains lifecycle.Remains) []remainsPresentation {
	if len(remains) == 0 {
		return nil
	}
	shown := make([]remainsPresentation, 0, len(remains))
	for _, target := range remains {
		lines := make([]remainsLinePresentation, 0, len(target.Lines))
		for _, line := range target.Lines {
			lines = append(lines, remainsLinePresentation{Object: escapeDisplayLine(line.Object), Location: escapeDisplayLine(line.Location), Why: escapeDisplayLine(line.Why)})
		}
		shown = append(shown, remainsPresentation{Machine: escapeDisplayLine(target.Machine), Place: escapeDisplayLine(target.Place), Lines: lines})
	}
	return shown
}

type wideningPresentation struct {
	Operation    string   `json:"operation"`
	From         string   `json:"from"`
	FromClusters []string `json:"fromClusters"`
	FromObjects  []string `json:"fromObjects,omitempty"`
}

func displayScope(scope *lifecycle.StagedScope) *scopePresentation {
	if scope == nil {
		return nil
	}
	shown := &scopePresentation{Floor: escapeDisplayLine(scope.Floor), Clusters: displayLines(scope.Clusters), RemovedSteps: displayLines(scope.Removed), KeptSteps: displayLines(scope.Kept), KeptPowerTargets: displayLines(scope.KeptPowerTargets)}
	if len(scope.Objects) != 0 {
		shown.Objects = displayLines(scope.Objects)
	}
	return shown
}

type operationBlockPresentation struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	Stage       string            `json:"stage"`
	State       string            `json:"state"`
	Outcome     string            `json:"outcome"`
	Attempts    int               `json:"attempts"`
	Unresolved  *statusUnresolved `json:"unresolved,omitempty"`
	Failure     *statusFailure    `json:"failure,omitempty"`
	WaitsFor    []string          `json:"waitsFor,omitempty"`
}

func displayOperation(result *lifecycle.OperationResult) operationPresentation {
	shown := operationPresentation{KeepGoing: result.KeepGoing, RetiringWithHosts: displayLines(result.RetiringWithHosts), Context: resultContext{Name: escapeDisplayLine(result.Context.Name), Mode: escapeDisplayLine(result.Context.Mode)}, Verb: escapeDisplayLine(result.Verb), Steps: displayPlanSteps(result.Steps), Blocks: []operationBlockPresentation{}, Settled: result.Settled, Recovered: escapeDisplayLine(result.Recovered), NextCommand: escapeDisplayLine(result.NextCommand), RemainingSteps: displayRemaining(result.Remaining), Scope: displayScope(result.Scope), Remains: displayRemains(result.Remains), Receipt: displayReceipt(result.Receipt)}
	shown.UnstartedBranches = displayLines(result.UnstartedBranches)
	for _, b := range result.Blocks {
		block := operationBlockPresentation{ID: escapeDisplayLine(b.ID), Description: escapeDisplayLine(b.Description), Stage: escapeDisplayLine(b.Stage), State: escapeDisplayLine(b.State), Outcome: escapeDisplayLine(b.Outcome), Attempts: b.Attempts}
		if b.Unresolved != nil {
			block.Unresolved = &statusUnresolved{Reason: escapeDisplayLine(b.Unresolved.Reason), Remedy: escapeDisplayLine(b.Unresolved.Remedy)}
		}
		block.Failure = displayFailure(b.Failure)
		block.WaitsFor = displayLines(b.WaitsFor)
		shown.Blocks = append(shown.Blocks, block)
		if result.KeepGoing && b.State != "done" {
			shown.Remaining = append(shown.Remaining, block.ID)
		}
	}
	return shown
}

func writeStructuredOperation(out io.Writer, path string, operation *lifecycle.OperationResult, reported []diagnostic, exitCode int) error {
	return writeEnvelope(out, newEnvelope(path, exitCode, displayOperation(operation), displayDiagnosticsInOrder(append(slices.Clone(operation.Warnings), reported...)), displayLines(operation.Logs)))
}

func displayRemaining(remaining *lifecycle.RemainingSteps) *remainingStepsPresentation {
	if remaining == nil {
		return nil
	}
	return &remainingStepsPresentation{Count: remaining.Count, Stages: displayLines(remaining.Stages)}
}

func remainingLine(remaining *lifecycle.RemainingSteps) string {
	noun := "steps"
	if remaining.Count == 1 {
		noun = "step"
	}
	stages := "stage"
	if len(remaining.Stages) != 1 {
		stages = "stages"
	}
	return fmt.Sprintf("%d %s in %s %s", remaining.Count, noun, stages, escapeDisplayLine(strings.Join(remaining.Stages, ", ")))
}
