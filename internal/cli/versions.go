package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

type rebuildRequired struct {
	targets      []engine.ReleaseTarget
	alternatives []string
	next         string
}

func (t *rebuildRequired) Error() string {
	var lines []string
	for _, v := range t.targets {
		lines = append(lines, fmt.Sprintf("%s uses input %s and Git target %s in %s", v.Cluster, v.Input, v.Version, v.Repository))
	}
	return "versions.rebuild-way-required: " + strings.Join(lines, ", ") + ". Replay installs the input release and follows the verified update path. Direct installs the Git release. Neither choice upgrades a running cluster.\n" + strings.Join(t.alternatives, "\n")
}

func (c *command) rebuildOptions(name string, targets []engine.ReleaseTarget) error {
	cmd := "bootwright apply --context " + name
	if c.path == "controller prepare" {
		cmd = "bootwright controller prepare --context " + name
	}
	if c.replan != "" {
		cmd = "bootwright operation replan --context " + name + " --id " + c.id
	} else {
		cmd += c.selectionFlags()
	}
	if c.dry {
		cmd += " --dry-run"
	}
	if c.output != "text" {
		cmd += " --output " + c.output
	}
	return &rebuildRequired{targets: targets, alternatives: []string{cmd + " --release-rebuild replay", cmd + " --release-rebuild direct"}, next: "bootwright git log --context " + name + " --name " + targets[0].Repository}
}

func (c *command) releases(ctx context.Context, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, continuing bool) error {
	if c.verb() != "apply" && !(c.verb() == "diff" && c.observe) {
		return nil
	}
	targets, err := providers.ReleaseTargets(ctx, c.Store, active, b, op, state)
	if err != nil {
		return err
	}
	if c.verb() == "diff" {
		op.ReleaseTargets = targets
		return nil
	}
	conflict := errors.New("versions.rebuild-way-conflict")
	if continuing && !slices.Equal(op.ReleaseTargets, targets) {
		return conflict
	}
	var changed []engine.ReleaseTarget
	for _, t := range targets {
		if t.Version == t.Input {
			continue
		}
		rec := state.Records["OpenShiftCluster/"+t.Cluster]
		if rec.Outcome == "done" && (!continuing || op.ReleaseRebuild[t.Cluster] == "") {
			c.notes = append(c.notes, diagnostic{Code: "versions.input-differs-from-git", Class: "note", Message: fmt.Sprintf("%s installed from %s, Git requests %s. Verify running state without rebuilding.", t.Cluster, t.Input, t.Version)})
			continue
		}
		changed = append(changed, t)
	}
	choice, err := releaseChoices(c.releaseRebuild, changed)
	if err != nil {
		return err
	}
	if continuing {
		if c.releaseRebuild != "" && !maps.Equal(choice, op.ReleaseRebuild) {
			return conflict
		}
		choice = op.ReleaseRebuild
	}
	if len(changed) > 0 && len(choice) != len(changed) {
		return c.rebuildOptions(active.Name, changed)
	}
	if len(changed) == 0 && c.releaseRebuild != "" {
		c.notes = append(c.notes, diagnostic{Code: "versions.rebuild-way-unused", Class: "note", Message: "No new installation requires a route"})
	}
	if c.replan != "" {
		for _, t := range state.Last.ReleaseTargets {
			rec := state.Records["OpenShiftCluster/"+t.Cluster]
			if rec.Outcome != "" && rec.Outcome != "done" && (choice[t.Cluster] != state.Last.ReleaseRebuild[t.Cluster] || !slices.Contains(targets, t)) {
				return conflict
			}
		}
	}
	op.ReleaseRebuild, op.ReleaseTargets = choice, targets
	return providers.PinRebuilds(ctx, c.Store, active, b, op, state, continuing)
}

func releaseChoices(value string, targets []engine.ReleaseTarget) (map[string]string, error) {
	if value == "" {
		return nil, nil
	}
	result := map[string]string{}
	if value == "direct" || value == "replay" {
		for _, t := range targets {
			result[t.Cluster] = value
		}
		return result, nil
	}
	for _, entry := range strings.Split(value, ",") {
		name, method, _ := strings.Cut(entry, "=")
		if (method != "direct" && method != "replay") || name == "" || result[name] != "" || !slices.ContainsFunc(targets, func(t engine.ReleaseTarget) bool { return t.Cluster == name }) {
			return nil, invalid("expected direct, replay or unique cluster=method pairs for mismatched installations")
		}
		result[name] = method
	}
	return result, nil
}

func (c *command) selectionFlags() string {
	var cmd string
	for _, option := range []struct{ flag, value string }{{"--kind", c.kind}, {"--name", c.name}, {"--selector", c.selector}} {
		if option.value != "" {
			cmd += " " + option.flag + " '" + strings.ReplaceAll(option.value, "'", "'\\''") + "'"
		}
	}
	if c.bindings {
		cmd += " --with-bindings"
	}
	return cmd
}
