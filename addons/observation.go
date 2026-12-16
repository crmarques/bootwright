package addons

// ObservationHint returns only local text. Package output and remote error
// strings must never become diagnostics or authorize an operation.
func ObservationHint(name, state string, values map[string]any) string {
	if name != "rhel-update" {
		return ""
	}
	switch state {
	case "unknown:release":
		return "Check /etc/redhat-release and the requested minor. Only approved forward updates within RHEL 9 are supported."
	case "unknown:registration":
		return "Satellite registration could not be verified. Run subscription-manager identity as root on the provided machine."
	case "unknown:environments":
		return "Verify subscription-manager environments --list-enabled and --list. The registered host must have one content view and support environments --set."
	case "unknown:view-unavailable":
		return "The requested environment and view are unavailable to the registered organization. Verify promotion in Satellite and subscription-manager environments --list."
	case "unknown:assignment":
		return "Check subscription-manager identity and environments --list-enabled. Verify the same registered consumer and view after refresh."
	case "unknown:release-query":
		return "Could not query the Satellite release lock or offered minors. Check subscription-manager release --list and --show as root."
	case "unknown:not-offered":
		if environment, _ := values["lifecycleEnvironment"].(string); environment == "" {
			return "The current registration does not offer the requested minor. This binding omits lifecycleEnvironment, so it cannot switch views. Check subscription-manager identity. To select a destination, declare lifecycleEnvironment and contentView together in spec.inputs.values and import the updated blueprint."
		}
		return "The assigned Satellite view does not offer the requested minor in subscription-manager release --list. Verify the minor-specific repositories are synced, enabled and promoted to the selected environment. A major version alone cannot satisfy an exact pin."
	case "unknown:dnf":
		return "Could not read DNF configuration. Verify /usr/bin/python3 can import dnf and run dnf repolist --enabled as root."
	case "unknown:repo-trust":
		return "Check the selected repositories in redhat.repo for signed packages, TLS verification and entitlement certificates. Select explicit repository IDs if unrelated repositories are enabled."
	case "unknown:endpoint":
		return "Check the configured Satellite contentBaseURL against the selected repository URLs and supply a valid content view label."
	case "unknown:view":
		return "The enabled repository path does not match the declared Satellite content view. Verify the host assignment, promoted view label and repository URLs."
	case "unknown:repositories":
		return "Check dnf repolist --enabled. Select enabled repository IDs from one Satellite organization and lifecycle environment."
	case "unknown:receipt":
		return "Inspect the previous RHEL update receipt, DNF history and release lock before retrying."
	case "unknown:monitor":
		return "An existing Ceph monitor requires coordinated maintenance. Do not run the initial OS update on a live monitor."
	case "unknown:update":
		return "The RHEL update observer could not verify the OS, boot identity or transaction receipt. Inspect the release and DNF history on the machine."
	}
	return ""
}
