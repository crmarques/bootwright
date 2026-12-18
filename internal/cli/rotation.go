package cli

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) rotate(ctx context.Context, active workspace.Context, run *engine.Execution, logins *providers.Logins, rotation *providers.Rotation, verified []engine.Decision) error {
	op := run.Operation
	effect := map[string]any{"class": "trust", "object": "GitServer/" + rotation.Record.Server, "action": "prepare", "rotation": rotation.Record, "commits": op.Commits}
	preview := map[string]any{"next": "Repeat full apply to verify consumers with the replacement credentials."}
	lock := active.PublishLock
	var pin string
	if verified != nil {
		for _, d := range verified {
			if r := run.State.Records[d.Step]; r.Outcome != "done" || !maps.Equal(r.Pins, op.SecretVersions) {
				return errors.New("apply.pending-object: verify every credential consumer")
			}
		}
		var err error
		pin, err = rotation.Review(ctx)
		if err != nil {
			return err
		}
		lock = active.Maintenance
		effect["action"], effect["approval"] = "retire", pin
		preview = map[string]any{"verifiedConsumers": len(verified)}
	}
	if err := c.sensitive(active.ID, op.Scope, nil, op.Commits, []map[string]any{effect}, preview); err != nil || c.dry {
		return err
	}
	logins.Seal()
	release, err := lock()
	if err != nil {
		return err
	}
	defer release()
	state, err := active.Records()
	if err != nil || !reflect.DeepEqual(state, run.State) {
		return errors.New("operation changed during review")
	}
	if point, err := active.Recovery(); err != nil || point != nil {
		return errors.New("state.recovery-required")
	}
	check := *op
	if err = active.PinCredentials(&check, false); err != nil || !maps.Equal(check.SecretVersions, op.SecretVersions) {
		return errors.New("credential changed during review")
	}
	if head, err := active.Head(ctx); err != nil || head != op.Commit {
		return errors.New("blueprint changed during review")
	}
	if verified == nil {
		if err = rotation.Prepare(ctx); err != nil {
			return err
		}
		return errors.New("apply.pending-object: repeat full apply to verify consumers with the replacement credentials")
	}
	if !slices.Equal(verified, run.Preview(ctx, true)) {
		return errors.New("apply.pending-object: consumer evidence changed")
	}
	return rotation.Retire(ctx, pin)
}
