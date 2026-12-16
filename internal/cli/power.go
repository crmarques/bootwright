package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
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
	if c.name == "" {
		return invalid("supply the machine name with --name")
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
			return errors.New("safety.object-busy")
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
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Replacement != nil {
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
			return fmt.Errorf("safety.controller-target: Machine/%s is the controller", o.Metadata.Name)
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
		if err == nil && verb == "eject-media" {
			target.BindMedia(active, state)
		}
		return target, err
	}
	if verb == "check" {
		return c.checkMachines(ctx, scope.Names, bind)
	}
	var controls []machineControl
	for _, name := range scope.Names {
		target, err := bind(name)
		if err != nil {
			return machineError(name, err)
		}
		controls = append(controls, target)
	}
	return c.controlMachines(ctx, active, head, state, scope.Names, controls, verb)
}

func (c *command) checkMachines(ctx context.Context, names []string, bind func(string) (machineControl, error)) error {
	var readings []providers.MachineState
	var issues diagnosticBatch
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := bind(name)
		if err == nil {
			var seen providers.MachineState
			step, cancel := context.WithTimeout(ctx, 5*time.Minute)
			seen, err = target.Check(step, "check")
			cancel()
			if err == nil {
				readings = append(readings, seen)
				continue
			}
		}
		code, message := machineIssue(name, err)
		issues = append(issues, diagnostic{Code: code, Class: c.classify(code, "blocked"), Message: message, Details: map[string]any{"machine": name}})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(readings) > 0 {
		c.result = map[string]any{"action": "check", "hard": false, "machines": readings}
	}
	if len(issues) > 0 {
		return issues
	}
	return nil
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

// Physical BMCs have independent drivers. Overlap only those reads,
// and join the entire batch before considering a write. Guests may
// share a provider, so their checks remain serial.
func checkControls(ctx context.Context, p *liveProgress, names []string, controls []machineControl, verb string, approved []providers.MachineState) ([]providers.MachineState, error) {
	readings := make([]providers.MachineState, len(controls))
	errs := make([]error, len(controls))
	label := "Check"
	if approved != nil {
		label = "Recheck"
	}
	width := 1
	if verb == "restart-bmc" {
		width = 4
	}
	check := func(i int) {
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
		readings[i], errs[i] = seen, err
	}
	for start := 0; start < len(controls); start += width {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+width, len(controls))
		if end-start == 1 {
			check(start)
		} else {
			var batch sync.WaitGroup
			for i := start; i < end; i++ {
				batch.Go(func() { check(i) })
			}
			batch.Wait()
		}
		for i := start; i < end; i++ {
			if errs[i] != nil {
				return nil, machineError(names[i], errs[i])
			}
		}
	}
	return readings, ctx.Err()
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
	for i, target := range controls {
		if !readings[i].NeedsChange(verb) {
			continue
		}
		step, cancel := context.WithTimeout(ctx, 15*time.Minute)
		step, finish := progress.begin(step, i, action, "Machine/"+names[i], false)
		seen, err := target.Change(step, verb, c.hard, readings[i])
		finish(err == nil)
		cancel()
		readings[i] = seen
		if err != nil {
			c.finished = true
			preview["stoppedAt"] = names[i]
			preview["machines"] = readings[:i+1]
			preview["notAttempted"] = names[i+1:]
			return machineError(names[i], err)
		}
	}
	return nil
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
