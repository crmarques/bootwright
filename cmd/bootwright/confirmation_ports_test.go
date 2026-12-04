package main

import (
	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/confirm"
)

// The process's confirmer is the one port every service asks through, so no
// consumer reaches a second confirmation path.
var _ confirm.Confirmer = (*cli.Confirmation)(nil)
