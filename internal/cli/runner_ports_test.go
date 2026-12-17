package cli

import "github.com/crmarques/bootwright/internal/runner"

var _ enroller = (*runner.Ansible)(nil)
