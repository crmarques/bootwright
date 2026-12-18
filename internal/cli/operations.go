package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

var staleOperation = errors.New("apply.replan-required: choose the current unfinished apply or destroy from bootwright operation list")

// APPLY-27: a preflight plans from the head, never from the pins of the
// unfinished operation, so it points at the read-only resume preview.
func unfinishedOperation(name string, op *engine.Operation) error {
	next := "bootwright operation resume --context " + name + " --id " + op.ID + " --dry-run"
	return engine.Remedy{Next: next, Err: fmt.Errorf("apply.pending-object: operation %s (%s, started %s) is unfinished; preview its continuation with %s", op.ID, op.Command, op.Started.UTC().Format(time.RFC3339), next)}
}

// Keep the invoked path in consent, audit records and command envelopes.
// The planner compares the underlying lifecycle verb to the persisted plan.
func (c *command) verb() string {
	if c.lifecycle != "" {
		return c.lifecycle
	}
	return c.path
}

func (c *command) operations(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	switch c.path {
	case "operation list":
		c.result, err = active.Operations(ctx)
		return err
	case "operation show":
		s, err := active.Operation(c.id)
		if err != nil {
			return err
		}
		op := s.Last
		steps := map[string]string{}
		var scope any = op.Scope
		switch op.Command {
		case "apply", "discover":
			if !decodeScope(op.Scope, &c.savedScope, &c.bindings) {
				return staleOperation
			}
			scope = map[string]any{"targets": c.savedScope, "withBindings": c.bindings}
		case "destroy", "forget":
			if !c.decodeRetirement(op.Scope) {
				return staleOperation
			}
			scope = map[string]any{"all": c.all, "undeclared": c.undeclared, "kind": c.kind, "name": c.name, "selector": c.selector, "target": c.target, "disposition": c.disposition}
		}
		if op.Command == "apply" || op.Command == "discover" || op.Command == "destroy" || op.Command == "forget" {
			for _, step := range op.Plan.Steps {
				// A receipt from a previous attempt cannot prove this attempt ran.
				result := outcome(reviewStep{Step: step}, s, op)
				if result == "blocked" && op.Complete {
					result = "unchanged"
				}
				steps[step.ID] = result
			}
		}
		if c.output == "text" {
			c.loadLogHints(active, s)
		}
		result := map[string]any{"operation": workspace.Summary(op), "commits": op.Commits, "scope": scope, "steps": steps}
		if len(op.Stops) > 0 {
			result["stops"] = op.Stops
		}
		c.result = result
		return nil
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	op := state.Last
	if op == nil || op.ID != c.id || op.Complete {
		by, err := active.SupersededBy(ctx, c.id)
		if err != nil {
			return err
		}
		if by != "" {
			return fmt.Errorf("apply.superseded: %s was closed by %s, review bootwright operation show --id %s", c.id, by, by)
		}
		return staleOperation
	}
	if err = active.RequireActive(); err != nil {
		return err
	}
	return c.continueOperation(ctx, op)
}

func (c *command) continueOperation(ctx context.Context, op *engine.Operation) error {
	c.expectedOperation = op.ID
	if c.path == "operation replan" {
		c.replan = op.PlanID()
	}
	c.lifecycle = op.Command
	// Decode the exact durable tuple, including selector expressions and the
	// add-on disposition. Never interpret malformed history as full scope.
	switch op.Command {
	case "apply":
		if !decodeScope(op.Scope, &c.savedScope, &c.bindings) || c.savedScope == nil && c.bindings {
			return staleOperation
		}
		if c.savedScope != nil {
			if (len(c.savedScope.Names) == 0) == (c.savedScope.Selector == nil) {
				return staleOperation
			}
			c.kind = string(c.savedScope.Kind)
			c.name = strings.Join(c.savedScope.Names, ",")
		}
		return c.apply(ctx)
	case "discover":
		var scope *api.TargetSet
		if !decodeScope(op.Scope, &scope, &c.bindings) || scope == nil || scope.Kind != api.Machine || len(scope.Names) == 0 || c.bindings {
			return staleOperation
		}
		c.savedScope, c.kind, c.name = scope, string(api.Machine), strings.Join(scope.Names, ",")
		c.inventory, c.lifecycle = scope.Names, "apply"
		return c.apply(ctx)
	case "destroy":
		if c.releaseRebuild != "" {
			return invalid("--release-rebuild requires an apply operation")
		}
		if !c.decodeRetirement(op.Scope) || c.checkRetirement() != nil {
			return staleOperation
		}
		return c.retire(ctx)
	default:
		return staleOperation
	}
}

func (c *command) decodeRetirement(raw string) bool {
	fields := []any{&c.all, &c.undeclared, &c.kind, &c.name, &c.target, &c.disposition}
	c.selector = ""
	return decodeScope(raw, fields...) || (decodeScope(raw, append(fields, &c.selector)...) && c.selector != "")
}

func decodeScope(raw string, fields ...any) bool {
	var parts []json.RawMessage
	if json.Unmarshal([]byte(raw), &parts) != nil || len(parts) != len(fields) {
		return false
	}
	for i, part := range parts {
		if json.Unmarshal(part, fields[i]) != nil {
			return false
		}
	}
	data, err := json.Marshal(fields)
	return err == nil && string(data) == raw
}

func (c *command) activate(ctx context.Context) error {
	c.lifecycle = "apply"
	return c.apply(ctx)
}
