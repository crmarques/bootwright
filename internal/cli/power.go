package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) power(ctx context.Context) error {
	verb := strings.TrimPrefix(strings.TrimPrefix(c.path, "machine "), "power ")
	if verb == "media eject" {
		verb = "eject-media"
	}
	if verb == "bmc restart" {
		verb = "restart-bmc"
	}

	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	c.context = active.Name
	if verb != "check" {
		release, err := active.Maintenance()
		if err != nil {
			return err
		}
		defer release()
		if p, err := active.Recovery(); err != nil {
			return err
		} else if p != nil {
			return errors.New("state.recovery-required")
		}
	}
	c.kind = string(api.Machine)
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	names := batchNames(b.Objects, scope)
	if len(names) == 0 {
		c.result = map[string]any{"machines": []providers.MachineState{}}
		return nil
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.OpenIntents().HasReplacement() {
		return pendingReplacement
	}
	machines := map[string]*api.MachineSpec{}
	hosts := map[string]*api.BareMetalHostSpec{}
	guests := false
	for _, o := range b.Objects {
		if host, ok := o.Spec.(*api.BareMetalHostSpec); ok {
			hosts[o.Metadata.Name] = host
		}
		if !scope.Matches(o) {
			continue
		}
		spec := o.Spec.(*api.MachineSpec)
		if spec.Access != nil && spec.Access.Local != nil {
			return diagnostics.ErrControllerTarget.Detailf("Machine/%s is the controller", o.Metadata.Name)
		}
		if spec.OS.Provided != nil {
			return fmt.Errorf("machines.power-refused: Machine/%s uses a provided OS and must be controlled by its owner", o.Metadata.Name)
		}
		if spec.Hardware == nil || spec.Hardware.HostRef == "" {
			guests = true
		}
		machines[o.Metadata.Name] = spec
	}
	if guests && verb == "restart-bmc" {
		return errors.New("machines.power-refused: BMC restart requires bare metal")
	}
	graph, err := plan.Build(b, scope, false)
	if err != nil {
		return err
	}
	op := &engine.Operation{Commit: head, Plan: graph}
	run := engine.Execution{State: state, Operation: op}
	if guests {
		run.Drivers, err = providers.Bind(ctx, c.Store, active, b, op, c.Local, false)
	} else {
		err = active.PinCredentials(op, false)
	}
	if err != nil {
		return err
	}
	bind := func(name string) (machineControl, error) {
		spec := machines[name]
		var target *providers.Control
		var err error
		if spec.Hardware != nil && spec.Hardware.HostRef != "" {
			target, err = providers.PhysicalControl(c.Store, active, name, spec, hosts[spec.Hardware.HostRef], c.Local, run)
		} else {
			target, err = providers.MachineControl(active.ID, name, spec, c.Local, run)
		}
		if err != nil {
			return nil, err
		}
		if verb == "eject-media" {
			target.BindMedia(active, state)
		}
		return target, nil
	}
	if verb == "check" {
		return c.checkMachines(ctx, names, bind)
	}
	var controls []machineControl
	for _, name := range names {
		target, err := bind(name)
		if err != nil {
			return machineError(name, err)
		}
		controls = append(controls, target)
	}
	return c.controlMachines(ctx, active, head, state, names, controls, verb)
}

func (c *command) checkMachines(ctx context.Context, names []string, bind func(string) (machineControl, error)) error {
	controls := make([]machineControl, len(names))
	errs := make([]error, len(names))
	for i, name := range names {
		controls[i], errs[i] = bind(name)
	}
	readings, err := readMachines(c, ctx, names, controlTasks(controls), func(ctx context.Context, i int) (providers.MachineState, error) {
		if errs[i] != nil {
			return providers.MachineState{}, errs[i]
		}
		return controls[i].Check(ctx, "check")
	})
	if len(readings) > 0 {
		c.result = map[string]any{"action": "check", "hard": false, "machines": readings}
	}
	return err
}

// Keep independent reads in selection order, including partial results.
func readMachines[T any](c *command, ctx context.Context, names []string, tasks []parallel.Task, read func(context.Context, int) (T, error)) ([]T, error) {
	results := make([]T, len(names))
	errs := make([]error, len(names))
	if err := parallel.Run(ctx, tasks, parallel.Independent, func(ctx context.Context, i int) error {
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		results[i], errs[i] = read(step, i)
		if step.Err() != nil {
			errs[i] = step.Err()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var readings []T
	var issues diagnosticBatch
	for i, name := range names {
		err := errs[i]
		if err == nil {
			readings = append(readings, results[i])
			continue
		}
		code, message := machineIssue(name, err)
		issue := diagnostic{Code: code, Class: c.classify(code, "blocked"), Message: message, Details: map[string]any{"machine": name}}
		var hinted interface{ Next() string }
		var remedy engine.Remedy
		if errors.As(err, &remedy) && remedy.Next != "" {
			issue.Next = strings.ReplaceAll(remedy.Next, "<context>", c.context)
		} else if errors.As(err, &hinted) && hinted.Next() != "" {
			issue.Next = hinted.Next()
		} else if c.path == "machine discover" && code == "machines.discovery-unavailable" && c.context != "" {
			issue.Next = "bootwright machine bmc info --context " + c.context + " --name " + name
		}
		issues = append(issues, issue)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(issues) > 0 {
		return readings, issues
	}
	return readings, nil
}

func machineError(name string, err error) error {
	code, message := machineIssue(name, err)
	return fmt.Errorf("%s: %s", code, message)
}

func machineIssue(name string, err error) (string, string) {
	code, detail, _ := strings.Cut(err.Error(), ":")
	if !codePattern.MatchString(code) {
		code = "safety.unknown-state"
		detail = ""
	}
	if detail == "" {
		switch code {
		case "machines.power-refused":
			detail = "no matching machine or provider record, or the requested operation is unavailable"
		case "secrets.missing", "secrets.value-missing", "secrets.value-unfit", "secrets.expired":
			detail = "check the declared credentials and trust bundle. A pinned BMC needs exactly one valid non-CA server certificate"
		case "safety.identity-mismatch":
			detail = "hardware identity differs from the declaration or saved claim"
		case "safety.controller-target":
			detail = "the target is the controller"
		case "safety.claimed-elsewhere":
			detail = "another machine or context holds the hardware claim"
		default:
			detail = "could not verify the provider response or current state"
		}
	}
	return code, fmt.Sprintf("Machine/%s — %s", name, strings.TrimSpace(detail))
}

type machineControl interface {
	Check(context.Context, string) (providers.MachineState, error)
	Reservation() (workspace.MachineClaim, bool)
	Change(context.Context, string, bool, providers.MachineState) (providers.MachineState, error)
}

func controlTasks(controls []machineControl) []parallel.Task {
	tasks := make([]parallel.Task, len(controls))
	for i, control := range controls {
		if owner, ok := control.(interface{ ExclusiveResource() string }); ok {
			tasks[i].Exclude(owner.ExclusiveResource())
		}
	}
	return tasks
}

func checkControls(ctx context.Context, p *liveProgress, names []string, controls []machineControl, verb string, approved []providers.MachineState) ([]providers.MachineState, error) {
	readings := make([]providers.MachineState, len(controls))
	label := "Check"
	if approved != nil {
		label = "Recheck"
	}
	err := parallel.Run(ctx, controlTasks(controls), parallel.Independent, func(ctx context.Context, i int) error {
		step, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		step, finish := p.begin(step, i, label, "Machine/"+names[i], approved == nil)
		seen, err := controls[i].Check(step, verb)
		if step.Err() != nil {
			err = errors.New("safety.unknown-state: hardware check canceled or timed out")
		} else if err == nil && approved != nil && seen != approved[i] {
			err = errors.New("machines.power-refused: state changed during review, repeat the preview")
		}
		finish(err == nil)
		if err != nil {
			return machineError(names[i], err)
		}
		readings[i] = seen
		return nil
	})
	return readings, err
}

func (c *command) controlMachines(ctx context.Context, active workspace.Context, head string, state *engine.State, names []string, controls []machineControl, verb string) error {
	progress := c.progress(len(controls))
	action := map[string]string{"start": "Start", "stop": "Stop", "restart": "Restart", "restart-bmc": "Restart BMC", "eject-media": "Eject media"}[verb]
	readings, err := checkControls(ctx, progress, names, controls, verb, nil)
	if err != nil {
		return err
	}
	changes := slices.ContainsFunc(readings, func(s providers.MachineState) bool { return s.NeedsChange(verb) })
	preview := map[string]any{"action": verb, "hard": c.hard, "machines": readings}
	c.result = preview
	if !changes {
		if c.accept != "" {
			return errors.New("safety.acceptance-required: the machines already have the requested state")
		}
		return nil
	}
	if err := c.reviewPower(active.ID, head, state, readings, preview); err != nil || c.dry {
		return err
	}
	// A stale target anywhere in the batch must stop even the first change.
	if _, err := checkControls(ctx, progress, names, controls, verb, readings); err != nil {
		return err
	}
	var claims []workspace.MachineClaim
	for i, target := range controls {
		if claim, needed := target.Reservation(); needed && readings[i].NeedsChange(verb) {
			claims = append(claims, claim)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.Store.ReserveHardware(claims); err != nil {
		return err
	}
	// Rechecks cover the full selection. Count only machines needing
	// the approved change in the subsequent action phase.
	positions := make([]int, len(readings))
	count := 0
	for i, reading := range readings {
		if reading.NeedsChange(verb) {
			positions[i] = count
			count++
		}
	}
	progress = c.progress(count)
	attempted := make([]bool, len(controls))
	failures := make([]error, len(controls))
	tasks := controlTasks(controls)
	if verb == "stop" || verb == "restart" {
		// Membership is a shared availability constraint even on separate BMCs.
		for i, name := range names {
			for _, cluster := range recordedClusters(state, "Machine/"+name) {
				tasks[i].Exclude(cluster)
			}
		}
	}
	err = parallel.Run(ctx, tasks, parallel.StopOnError, func(ctx context.Context, i int) error {
		if !readings[i].NeedsChange(verb) {
			return nil
		}
		attempted[i] = true
		step, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		step, finish := progress.begin(step, positions[i], action, "Machine/"+names[i], false)
		seen, err := controls[i].Change(step, verb, c.hard, readings[i])
		if err == nil {
			err = step.Err()
		}
		finish(err == nil)
		readings[i] = seen
		if err != nil {
			failures[i] = machineError(names[i], err)
		}
		return failures[i]
	})
	if err != nil {
		c.finished = true
		var failed, skipped []string
		var results []providers.MachineState
		for i, name := range names {
			if !attempted[i] && readings[i].NeedsChange(verb) {
				skipped = append(skipped, name)
				continue
			}
			results = append(results, readings[i])
			if failures[i] != nil {
				failed = append(failed, name)
			}
		}
		preview["machines"], preview["failed"], preview["notAttempted"] = results, failed, skipped
	}
	return err
}

func (c *command) reviewPower(owner, head string, state *engine.State, readings []providers.MachineState, preview map[string]any) error {
	if c.path == "machine power start" || c.path == "machine bmc restart" {
		return c.authorize(preview)
	}
	var effects []map[string]any
	for _, m := range readings {
		id := "Machine/" + m.Name
		if m.Unrecorded {
			effects = append(effects, map[string]any{"class": "data-loss", "object": id, "identity": m.Identity, "unrecordedMediaSHA256": m.MediaDigest})
		}
		if c.hard {
			for _, cluster := range recordedClusters(state, id) {
				effects = append(effects, map[string]any{"class": "data-loss", "object": id, "identity": m.Identity, "cluster": cluster, "clusterIdentity": state.Records[cluster].Identity})
			}
		}
	}
	scope, err := json.Marshal([]any{c.hard, readings})
	if err != nil {
		return err
	}
	return c.sensitive(owner, string(scope), nil, map[string]string{api.Blueprint: head}, effects, preview)
}

// Use the recorded dependencies, including later joins, even if a newer
// blueprint has already removed the machine from the cluster.
func recordedClusters(state *engine.State, machine string) []string {
	clusters := map[string]bool{}
	for _, r := range state.Records {
		if (strings.HasPrefix(r.Object, "OpenShiftCluster/") || strings.HasPrefix(r.Object, "CephCluster/")) && slices.Contains(r.Needs, machine) {
			clusters[r.Object] = true
		}
	}
	for _, x := range state.Replacements {
		if "Machine/"+x.To == machine && state.Records[x.Cluster].Object != "" {
			clusters[x.Cluster] = true
		}
	}
	return slices.Sorted(maps.Keys(clusters))
}
