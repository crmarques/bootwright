package cli

import (
	"context"
	"errors"
	"fmt"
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
	for _, option := range []struct{ flag, value string }{{"--kind", c.kind}, {"--name", c.name}, {"--selector", c.selector}, {"--replan", c.replan}, {"--recover", c.recoverPoint}} {
		if option.value != "" {
			cmd += " " + option.flag + " '" + strings.ReplaceAll(option.value, "'", "'\\''") + "'"
		}
	}
	if c.bindings {
		cmd += " --with-bindings"
	}
	if c.dry {
		cmd += " --dry-run"
	}
	if c.output != "text" {
		cmd += " --output " + c.output
	}
	return &rebuildRequired{targets: targets, alternatives: []string{cmd + " --release-rebuild replay", cmd + " --release-rebuild direct"}, next: "bootwright git repo log --context " + name + " --name " + targets[0].Repository}
}

func (c *command) releases(ctx context.Context, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, continuing bool) error {
	if c.path != "apply" && !(c.path == "diff" && c.observe) {
		return nil
	}
	targets, err := providers.ReleaseTargets(ctx, active, b, op, state)
	if err != nil {
		return err
	}
	if c.path == "diff" {
		op.ReleaseTargets = targets
		return nil
	}
	choice := c.releaseRebuild
	conflict := errors.New("versions.rebuild-way-conflict")
	if continuing {
		if !slices.Equal(op.ReleaseTargets, targets) || choice != "" && choice != op.ReleaseRebuild {
			return conflict
		}
		choice = op.ReleaseRebuild
	}
	var changed []engine.ReleaseTarget
	for _, t := range targets {
		if t.Version != t.Input {
			changed = append(changed, t)
		}
	}
	if len(changed) > 0 && choice == "" {
		return c.rebuildOptions(active.Name, changed)
	}
	if len(changed) == 0 && choice != "" {
		c.notes = append(c.notes, diagnostic{Code: "versions.rebuild-way-unused", Class: "note", Message: "The selected input and Git releases agree"})
		choice = ""
	}
	if c.replan != "" {
		for _, t := range state.Last.ReleaseTargets {
			rec := state.Records["OpenShiftCluster/"+t.Cluster]
			if rec.Outcome != "" && rec.Outcome != "done" && (choice != state.Last.ReleaseRebuild || !slices.Contains(targets, t)) {
				return conflict
			}
		}
	}
	for _, t := range changed {
		c.notes = append(c.notes, diagnostic{Code: "versions.input-differs-from-git", Class: "note", Message: fmt.Sprintf("%s has input %s and Git target %s in %s. Rebuild method is %s.", t.Cluster, t.Input, t.Version, t.Repository, choice)})
	}
	op.ReleaseRebuild, op.ReleaseTargets = choice, targets
	return providers.PinRebuilds(ctx, c.Store, active, b, op, state, continuing)
}
