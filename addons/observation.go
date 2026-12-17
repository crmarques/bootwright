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
		return "Expected one environment and view. Check subscription-manager identity and environments --list-enabled for missing or multiple assignments."
	case "unknown:enabled-query":
		return "Could not read the enabled view. Run subscription-manager environments --list-enabled as root and check the host registration and Satellite connectivity."
	case "unknown:catalog-query":
		return "Could not list available views. Run subscription-manager environments --list as root and check the host registration and organization access."
	case "unknown:authorization":
		return "Satellite requires a user login to list destinations. Repeat with --ask-credentials <binding>/satellite or bind a dedicated usernamePassword Secret under spec.inputs.secrets.satellite."
	case "unknown:login":
		return "Satellite could not list destinations with the supplied login. Verify its credentials and permission to list views in the registered organization."
	case "unknown:server":
		return "Verify that the registered Satellite server and HTTPS port in /etc/rhsm/rhsm.conf match contentBaseURL and that TLS verification is enabled."
	case "unknown:unsupported":
		return "Satellite does not support changing views through Subscription Manager. Assign the requested environment and content view to this host in Satellite, refresh the subscription and repeat preflight."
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
		return "Supply a valid HTTPS contentBaseURL and content view label in the Satellite update binding."
	case "unknown:repo-url":
		return "Check the selected base URLs in redhat.repo. Each must use HTTPS without credentials, query or fragment."
	case "unknown:repo-host":
		return "A selected repository uses a different hostname from contentBaseURL. Check the enabled repositories in redhat.repo, including the current view before switching."
	case "unknown:repo-port":
		return "A selected repository uses a different HTTPS port from contentBaseURL. Check the ports in redhat.repo. An omitted port means 443."
	case "unknown:repo-path":
		return "A selected repository is outside the declared content path. Compare the contentBaseURL path with the enabled base URLs in redhat.repo."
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
