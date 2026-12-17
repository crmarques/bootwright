package cli

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func (c *command) sudoPolicy(ctx context.Context) privilege.Logging {
	if c.sudoLogging != nil {
		return c.sudoLogging(ctx)
	}
	return privilege.Resolver{}.SudoLogging(ctx)
}

// SECRETS-55: decide before the first byte is read, because sudo records
// input as it flows.
func (c *command) refuseLoggedInput(ctx context.Context, what string) error {
	switch option := c.sudoPolicy(ctx).InputLogged(); option {
	case "":
		return nil
	case "unlisted":
		return diagnostics.ErrLoggedInput.Detail("sudo did not list its policy, so whether it logs " + what + " is unknown")
	default:
		return diagnostics.ErrLoggedInput.Detail("the sudo policy sets " + option + ", which would log " + what)
	}
}

func (c *command) refuseLoggedOutput(ctx context.Context) error {
	switch option := c.sudoPolicy(ctx).OutputLogged(); option {
	case "":
		return nil
	case "unlisted":
		return errors.New("secrets.reveal-logged: sudo did not list its policy, so whether it logs the revealed value is unknown. Use --output-file")
	default:
		return errors.New("secrets.reveal-logged: the sudo policy sets " + option + ", which would log the revealed value. Use --output-file")
	}
}
