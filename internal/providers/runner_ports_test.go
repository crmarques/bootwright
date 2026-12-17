package providers

import "github.com/crmarques/bootwright/internal/runner"

// Bind selects drivers with a type assertion on the controller's runner, so
// a method change on Ansible must break the build, not silently unbind steps.
var (
	_ remoteRunner    = (*runner.Ansible)(nil)
	_ cephRetirer     = (*runner.Ansible)(nil)
	_ cephRunner      = (*runner.Ansible)(nil)
	_ preparingRunner = (*runner.Ansible)(nil)
	_ packageRunner   = (*runner.Ansible)(nil)
)
