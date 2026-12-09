package machine

import api "github.com/crmarques/bootwright/api/v1alpha1"

const (
	SELinuxFamily   = "os-selinux"
	SELinuxManaged  = "managed"
	SELinuxExternal = "external"
)

// SELinuxManagement resolves who owns the Machine's SELinux state.
func SELinuxManagement(machine api.Object, catalog api.Catalog) string {
	switch authored := machine.Spec().Get("selinux", "management").Text(); authored {
	case SELinuxManaged, SELinuxExternal:
		return authored
	}
	if !installed(machine) || nonEnforcingProfile(machine, catalog) {
		return SELinuxExternal
	}
	return SELinuxManaged
}

// ManagedSELinuxHost reports a remote provided Machine whose SELinux state a host-preparation block converges.
func ManagedSELinuxHost(machine api.Object, catalog api.Catalog, controller string) bool {
	if !api.MachineProvided(machine) || SELinuxManagement(machine, catalog) != SELinuxManaged || machine.Name() == controller {
		return false
	}
	_, err := PlacementFor(machine, controller)
	return err == nil
}

func nonEnforcingProfile(machine api.Object, catalog api.Catalog) bool {
	profile, found := catalog.Find(api.MachineInstallProfile, api.MachineInstallProfileRef(machine))
	mode := profile.Spec().Get("customizations", "security", "selinux", "mode").Text()
	return found && (mode == "permissive" || mode == "disabled")
}

func validateSELinux(machine api.Object, catalog api.Catalog) []api.Issue {
	const field = "$.spec.selinux.management"
	if machine.Spec().Get("selinux", "management").Text() != SELinuxManaged {
		return nil
	}
	switch {
	case !api.MachineProvided(machine) && !installed(machine):
		return []api.Issue{invariant(field, "the downstream installer owns this Machine's SELinux state", "remove spec.selinux.management, or set it to external")}
	case installed(machine) && nonEnforcingProfile(machine, catalog):
		return []api.Issue{invariant(field, "managed SELinux keeps the Machine enforcing, but its install profile sets security.selinux.mode to permissive or disabled",
			"remove security.selinux.mode from the install profile or set it to enforcing, or set spec.selinux.management to external")}
	case installed(machine):
		return nil
	case machine.Name() == ControllerName(catalog):
		return []api.Issue{invariant(field, "managed SELinux can reboot a remote Machine but cannot reboot the controller", "set spec.selinux.management to external and maintain the controller's SELinux state separately")}
	}
	if _, err := PlacementFor(machine, ControllerName(catalog)); err != nil {
		return []api.Issue{invariant(field, "managed SELinux on a provided Machine requires pinned lifecycle SSH access", "author spec.access.lifecycle or a pinned root login in spec.access.ssh")}
	}
	return nil
}
