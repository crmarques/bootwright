package cli

import (
	"fmt"
	"strings"

	"github.com/crmarques/bootwright/internal/providers"
)

// announceLogins lists the Secrets asked before the first effect and the
// steps that may request each (SECRETS-73). The prompts follow it.
func (c *command) announceLogins(progress *liveProgress) func([]providers.Login) {
	return func(logins []providers.Login) {
		resume := progress.pause()
		defer resume()
		var b strings.Builder
		b.WriteString("\n  Logins needed before the run starts. Bootwright asks for them now and does not stop to ask later.\n")
		for _, login := range logins {
			fmt.Fprintf(&b, "    %s for\n", plain(login.Secret))
			for _, consumer := range login.Consumers {
				fmt.Fprintf(&b, "      %s\n", plain(consumer))
			}
		}
		b.WriteString("\n")
		fmt.Fprint(c.Err, b.String())
	}
}
