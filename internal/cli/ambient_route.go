package cli

import (
	"os"

	"github.com/crmarques/bootwright/internal/controller/ambientroute"
)

var lookupEnvironment = os.LookupEnv

// CLI-38: only a command that belongs to no context and acquires from outside
// reads the proxy variables. Every other command, and a dry run, gets the
// direct route without looking at the environment.
func (c *command) ambientRoute() (ambientroute.Route, error) {
	if c.dry {
		return ambientroute.Route{}, nil
	}
	switch c.path {
	case "controller install":
	case "catalog artifact add", "controller trust signer add", "controller trust approve":
		if c.url == "" && c.urlFile == "" {
			return ambientroute.Route{}, nil
		}
	default:
		return ambientroute.Route{}, nil
	}
	return ambientroute.FromEnvironment(lookupEnvironment)
}
