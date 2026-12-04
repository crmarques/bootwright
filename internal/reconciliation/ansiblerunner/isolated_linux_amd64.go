//go:build linux && amd64

package ansiblerunner

import (
	"maps"
	"os"
	"os/exec"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
)

func Isolated(playbooks map[string]string, jobParent, scratchParent string, stager prerequisites.AutomationStager, adapter func(block, operation string, arguments []string) *exec.Cmd) Runner {
	return Runner{
		jobParent: jobParent, scratchParent: scratchParent, owner: uint32(os.Geteuid()),
		adapter:   adapter,
		playbooks: maps.Clone(playbooks), stager: stager,
	}
}
