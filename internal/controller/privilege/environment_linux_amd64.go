//go:build linux && amd64

package privilege

import "os"

// ConfirmSudoEnvironment applies CONTROLLER-41 to a root process that sudo
// started. It reads only sudo's own variables before it decides.
func ConfirmSudoEnvironment() error {
	if os.Geteuid() != 0 || !environmentRequest().sudoMetadata() {
		return nil
	}
	return confirmEnvironment(os.Environ(), os.Unsetenv)
}
