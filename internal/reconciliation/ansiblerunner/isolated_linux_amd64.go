//go:build linux && amd64

package ansiblerunner

import (
	"maps"
	"os"
	"os/exec"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

// Isolated is the tests' runner: its jobs and scratch live under the given
// parents, owned by the invoking user, and each adapter process is the one the
// adapter function builds for the run's block and operation from the command
// line the runner composed.
func Isolated(playbooks map[string]string, jobParent, scratchParent string, stager prerequisites.AutomationStager, adapter func(block, operation string, arguments []string) *exec.Cmd) Runner {
	return Runner{
		jobParent: jobParent, scratchParent: scratchParent, owner: uint32(os.Geteuid()),
		adapter:   adapter,
		playbooks: maps.Clone(playbooks), stager: stager,
	}
}
