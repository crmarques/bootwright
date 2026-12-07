package substrate

type MachinePort struct {
	CAVariable           string `json:"caVariable,omitempty"`
	Endpoint             string `json:"endpoint"`
	MediaVolume          string `json:"mediaVolume,omitempty"`
	PasswordVariable     string `json:"passwordVariable,omitempty"`
	PinnedSerialVariable string `json:"pinnedSerialVariable,omitempty"`
	PinnedUUIDVariable   string `json:"pinnedUUIDVariable,omitempty"`
	UserVariable         string `json:"userVariable"`
	Verification         string `json:"verification,omitempty"`
	Verify               bool   `json:"verify"`
}

func (t Target) MachinePort(suffix string) MachinePort {
	return NewMachinePort(t.Port, t.Controller, suffix)
}

func NewMachinePort(arm Arm, controller Controller, suffix string) MachinePort {
	port := MachinePort{
		Endpoint: controller.Endpoint, Verify: controller.TLSVerify, Verification: controller.TLSVerification,
		MediaVolume:  controller.MediaVolume,
		UserVariable: "controllerUser" + suffix, PinnedUUIDVariable: "pinnedUUIDBase64" + suffix, PinnedSerialVariable: "pinnedSerialBase64" + suffix,
	}
	if _, password := ControllerCredential(arm); password != "" {
		port.PasswordVariable = "controllerPassword" + suffix
	}
	if controller.TrustBundleRef != "" {
		port.CAVariable = "controllerCA" + suffix
	}
	return port
}

func KubeVirtMediaVolume(name string) string { return name + "-media" }

func MachineControllerRemedy(arm Arm, identity string) string {
	correct := "correct spec.hardware.bmc.address on " + identity
	switch arm {
	case ArmKubeVirt:
		correct = "correct the kubeconfigRef or hostClusterRef of " + identity + "'s provider so it reaches the cluster that Machine was realized on"
	case ArmVSphere:
		correct = "correct the spec.vsphere.vcenters selection of " + identity + "'s provider so it reaches the vCenter that Machine was realized on"
	}
	return correct
}
