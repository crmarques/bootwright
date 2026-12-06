package kubevirt

import (
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// The protocol names a path in the VM shape the adapter builds. A parent
// field is valid when the host omitted the entire object, list or subtree.
var frozenLeaves = []string{
	"runStrategy",
	"dataVolumeTemplates.#.spec.source.blank",
	"dataVolumeTemplates.#.spec.source.snapshot.name",
	"dataVolumeTemplates.#.spec.source.snapshot.namespace",
	"dataVolumeTemplates.#.spec.storage.resources.requests.storage",
	"dataVolumeTemplates.#.spec.storage.storageClassName",
	"template.metadata.labels.app.kubernetes.io@managed-by",
	"template.metadata.labels.bootwright.io@context",
	"template.metadata.labels.bootwright.io@machine",
	"template.metadata.labels.bootwright.io@spread",
	"template.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution.#.weight",
	"template.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution.#.podAffinityTerm.topologyKey",
	"template.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution.#.podAffinityTerm.labelSelector.matchLabels.bootwright.io@spread",
	"template.spec.domain.cpu.cores",
	"template.spec.domain.cpu.sockets",
	"template.spec.domain.cpu.threads",
	"template.spec.domain.memory.guest",
	"template.spec.domain.resources.requests.memory",
	"template.spec.domain.firmware.bootloader.efi.secureBoot",
	"template.spec.domain.devices.disks.#.name",
	"template.spec.domain.devices.disks.#.bootOrder",
	"template.spec.domain.devices.disks.#.disk.bus",
	"template.spec.domain.devices.interfaces.#.name",
	"template.spec.domain.devices.interfaces.#.bridge",
	"template.spec.domain.devices.interfaces.#.macAddress",
	"template.spec.domain.devices.tpm.persistent",
	"template.spec.evictionStrategy",
	"template.spec.networks.#.name",
	"template.spec.networks.#.multus.networkName",
	"template.spec.volumes.#.name",
	"template.spec.volumes.#.dataVolume.name",
}

var indexField = regexp.MustCompile(`\.(0|[1-9][0-9]{0,2})(\.|$)`)

func frozenField(detail string) string {
	if len(detail) == 0 || len(detail) > 160 {
		return ""
	}
	shape := indexField.ReplaceAllString(detail, ".#${2}")
	for _, leaf := range frozenLeaves {
		if shape == leaf || strings.HasPrefix(leaf, shape+".") {
			return "spec." + strings.ReplaceAll(indexField.ReplaceAllString(detail, "[${1}]${2}"), "@", "/")
		}
	}
	return ""
}

func machineDriftRefusal(execution lifecycle.Execution, request MachineRequest) lifecycle.DetailRefusal {
	return lifecycle.DetailRefusal{Render: func(detail string) error {
		target := "VirtualMachine " + request.Namespace + "/" + request.Name
		field := "the differing field of " + target
		if path := frozenField(detail); path != "" {
			field = target + " field " + path
		}
		repeat := execution.Continuation
		if repeat == "" {
			repeat = execution.ContextCommand("apply")
		}
		preview := execution.ContextCommand("destroy", "--from-stage", "machines", "--dry-run")
		return kubevirtMachineDrifted.Fail("the frozen request differs at "+field,
			"restore "+field+" outside Bootwright, then run "+repeat+
				". To take back the installation instead, review "+preview+" before authorizing a removal")
	}}
}
