package lifecycletest

import "github.com/crmarques/bootwright/internal/substrate/libvirt"

// LibvirtDefinition is the native read-back of a test's unchanged definition.
func LibvirtDefinition(request libvirt.MachineRequest) *libvirt.MachineDefinition {
	definition := &libvirt.MachineDefinition{
		MemoryBytes: uint64(request.MemoryMiB) << 20, CurrentMemoryBytes: uint64(request.MemoryMiB) << 20,
		VCPU: uint32(request.VCPU), CurrentVCPU: uint32(request.VCPU),
		BootOrder: []libvirt.BootDevice{"hd", "cdrom"}, DeviceBootOrder: []libvirt.DeviceBoot{},
		Interfaces: make([]libvirt.DefinitionInterface, 0, len(request.Interfaces)),
	}
	tpm := libvirt.DefinitionName("")
	if request.TPM {
		tpm = "tpm-crb"
	}
	definition.TPM = &tpm
	for _, nic := range request.Interfaces {
		observed := libvirt.DefinitionInterface{
			MAC: libvirt.DefinitionMAC(nic.MACAddress), Type: "network", Network: libvirt.DefinitionName(nic.Network),
		}
		if nic.Network == "" {
			observed.Type = "bridge"
			observed.Bridge = libvirt.DefinitionName(nic.Bridge)
		}
		definition.Interfaces = append(definition.Interfaces, observed)
	}
	return definition
}
