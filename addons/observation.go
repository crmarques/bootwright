package addons

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	repositoryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	bareOrigin   = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*(:[1-9][0-9]{0,4})?$`)
)

const updateAddon = "rhel-update"

const originRemedy = "To re-register the host to the declared Satellite, set reregisterFrom to the server.hostname that subscription-manager config --list shows and bind the organization, activationKey and satelliteTrust Secrets. If the host uses a Capsule or another name of the declared Satellite, set contentBaseURL to the host's own rhsm.baseurl instead."

// observationFields splits a state into its check and the fixed fields that
// follow it. Only a validated repository ID and two bare HTTPS origins
// survive; anything else from the host is dropped.
func observationFields(state string) (string, map[string]string) {
	words := strings.Split(state, " ")
	check := words[0]
	switch check {
	case "unknown:repo-host", "unknown:repo-port", "unknown:repo-path":
	default:
		if len(words) > 1 {
			return "", nil
		}
		return check, nil
	}
	if len(words) != 4 {
		return check, nil
	}
	fields := map[string]string{}
	for i, key := range []string{"repository", "found", "expected"} {
		value, ok := strings.CutPrefix(words[i+1], key+"=")
		if !ok {
			return check, nil
		}
		fields[key] = value
	}
	if !repositoryID.MatchString(fields["repository"]) {
		return check, nil
	}
	for _, key := range []string{"found", "expected"} {
		origin := fields[key]
		if !bareOrigin.MatchString(origin) || len(origin) > 8+253+6 {
			return check, nil
		}
		if n := strings.LastIndex(origin, ":"); n > len("https:") {
			if port, err := strconv.Atoi(origin[n+1:]); err != nil || port > 65535 {
				return check, nil
			}
		}
	}
	return check, fields
}

// ObservationNext returns the command-level remedy for a state whose repair
// is an input change, or "" to keep the generic one.
func ObservationNext(name, state string) string {
	if name != updateAddon {
		return ""
	}
	const imported = ", import the input with bootwright git update --context <context> --from-dir <dir>, then run bootwright apply --context <context>"
	switch check, _ := observationFields(state); check {
	case "unknown:repo-host", "unknown:repo-port", "unknown:repo-path":
		return "Set reregisterFrom of <binding> to the host's current Subscription Manager server to re-register it to the declared Satellite, or set contentBaseURL to the Capsule's rhsm.baseurl" + imported
	case "unknown:registration-input", "unknown:registration-server":
		return "Correct reregisterFrom and the registration Secrets of <binding>" + imported
	case "unknown:unregister":
		return "Make the earlier server reachable, or run subscription-manager clean as root on the machine, then run bootwright apply --context <context>"
	case "unknown:server-unreachable", "unknown:server-trust", "unknown:server-proxy":
		return "On the machine run subscription-manager identity as root until it answers without a connection, certificate or proxy error, then run bootwright operation resume --context <context> --id <operation> for the unfinished operation that bootwright operation list --context <context> shows, or bootwright apply --context <context> when none is unfinished"
	case "unknown:running":
		return "bootwright operation resume --context <context> --id <operation>"
	case RunningElsewhere:
		return "Wait for the rhel-update module that another run started on <machine> to end, then run bootwright apply --context <context>"
	}
	return ""
}

// RunningElsewhere is the remedy key of a held update lock when no
// unfinished attempt of this step names the run that holds it.
const RunningElsewhere = "unknown:running-elsewhere"

// ObservationHint returns only local text. Package output and remote error
// strings must never become diagnostics or authorize an operation.
func ObservationHint(name, state string, values map[string]any) string {
	if name != updateAddon {
		return ""
	}
	state, fields := observationFields(state)
	switch state {
	case "unknown:release":
		return "Check /etc/redhat-release and the requested minor. Only approved forward updates within RHEL 9 are supported."
	case "unknown:registration":
		return "Satellite registration could not be verified. Run subscription-manager identity as root on the provided machine. With reregisterFrom, a machine without a consumer is registered only while rhsm.conf still names reregisterFrom or an interrupted move is recorded."
	case "unknown:environments":
		return "Expected one environment and view. Check subscription-manager identity and environments --list-enabled for missing or multiple assignments."
	case "unknown:enabled-query":
		return "Could not read the enabled view. Run subscription-manager environments --list-enabled as root and check the host registration and Satellite connectivity."
	case "unknown:catalog-query":
		return "Could not list available views. Run subscription-manager environments --list as root and check the host registration and organization access."
	case "unknown:authorization":
		return "Verify the dedicated Satellite username and password bound under spec.inputs.secrets.satellite."
	case "unknown:login":
		return "subscription-manager failed with the supplied login for a reason Bootwright does not classify. Run subscription-manager environments --list as root at a terminal on the machine, type the same login and read its message. If it names a connection or certificate problem, fix that first; otherwise verify the account's permission to list views in the registered organization."
	case "unknown:login-prompt":
		return "subscription-manager did not take the login at its Username and Password prompts, so Satellite never checked it. Run subscription-manager environments --list as root at a terminal on the machine. If it lists the views with the same login, the add-on's terminal transport failed: keep the retained output of bootwright logs --raw for a report."
	case "unknown:login-refused":
		return "Satellite refused the supplied login. Check the account and its permissions, then resume the operation to type it again."
	case "unknown:login-permission":
		return "Satellite accepted the login but denied the Satellite user the permission to list views or to change this host's content view and lifecycle environment. Grant the user edit_hosts in the registered organization, assign the view by registering the host with an activation key that sets it, or declare the lifecycleEnvironment and contentView the host already has, then resume the operation."
	case "unknown:server-unreachable":
		return "subscription-manager could not reach the registered Satellite: the connection was refused, the name did not resolve, there was no route or it timed out. Check the host's route and DNS, the proxy settings in /etc/rhsm/rhsm.conf, HTTPS_PROXY and NO_PROXY in root's environment, and that the Satellite answers on its rhsm port. The login is not at fault."
	case "unknown:server-trust":
		return "subscription-manager could not verify the Satellite's TLS certificate. Check the CA files in /etc/rhsm/ca, the server certificate's host name and validity, and the host's clock."
	case "unknown:server-proxy":
		return "subscription-manager could not pass the proxy. Check the proxy host, port and proxy account in /etc/rhsm/rhsm.conf, HTTPS_PROXY and NO_PROXY in root's environment, and that the proxy allows the Satellite."
	case "unknown:server":
		return "Verify that the registered Satellite server and HTTPS port in /etc/rhsm/rhsm.conf match contentBaseURL and that TLS verification is enabled."
	case "unknown:registration-input":
		return "To re-register, set reregisterFrom to the Subscription Manager server host the machine uses now, different from the contentBaseURL host, and bind the organization, activationKey and satelliteTrust Secrets of the declared Satellite."
	case "unknown:registration-server":
		return "The machine is registered to neither reregisterFrom nor the contentBaseURL host, or its RHSM configuration disables TLS verification. Compare server.hostname and server.insecure in /etc/rhsm/rhsm.conf, correct reregisterFrom and repeat preflight."
	case "unknown:registration-left":
		return "Bootwright moved this machine to the declared Satellite earlier, and it is now unregistered or registered to another server. Find out who changed the registration. Register it to reregisterFrom or the declared Satellite with the Satellite's own tools, then repeat preflight."
	case "unknown:registration-precheck":
		return "Before unregistering, the declared Satellite must answer https://<contentBaseURL host>/rhsm/status over TLS verified by the satelliteTrust bundle alone, through the proxy in rhsm.conf. Check that bundle, the host name in the server certificate and the proxy settings. Nothing changed."
	case "unknown:unregister":
		return "subscription-manager unregister failed against the earlier server, so the machine stays registered there. Make that server reachable, or run subscription-manager clean as root on the machine, which keeps rhsm.conf naming reregisterFrom, then run apply again."
	case "unknown:registration-trust":
		return "Subscription Manager failed TLS verification of the declared Satellite with the CA files in /etc/rhsm/ca. The machine is unregistered. Check the satelliteTrust bundle against the server certificate, then run apply again to resume."
	case "unknown:registration-trust-path":
		return "Make /etc/rhsm/ca a directory owned by root that no other user can write. If the machine is already unregistered, run apply again to resume."
	case "unknown:registration-collision":
		return "Satellite already holds a host with this machine's DMI UUID. Remove that stale host record in the declared Satellite, then run apply again to resume. The machine is unregistered."
	case "unknown:registration-refused":
		return "The declared Satellite refused the bound organization and activation key. Check both Secrets and the activation key's content view and host limit, then run apply again to resume. The machine is unregistered."
	case "unknown:registration-unavailable":
		return "Subscription Manager could not reach the declared Satellite over its D-Bus service. Check the rhsm service, the network and the proxy in rhsm.conf, then run apply again to resume. The machine is unregistered."
	case "unknown:registration-config":
		return "Subscription Manager did not keep the declared Satellite in /etc/rhsm/rhsm.conf. Run subscription-manager config --list as root, then run apply again to resume."
	case "unknown:registration-refresh":
		return "The machine is registered to the declared Satellite, but subscription-manager refresh failed. Check Satellite connectivity, then run apply again; it refreshes before any other check."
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
		if fields != nil {
			return "Repository " + fields["repository"] + " in redhat.repo uses " + fields["found"] + " but contentBaseURL expects " + fields["expected"] + ". " + originRemedy
		}
		return "A selected repository uses a different hostname from contentBaseURL. " + originRemedy
	case "unknown:repo-port":
		if fields != nil {
			return "Repository " + fields["repository"] + " in redhat.repo uses " + fields["found"] + " but contentBaseURL expects " + fields["expected"] + ". An omitted port means 443. " + originRemedy
		}
		return "A selected repository uses a different HTTPS port from contentBaseURL. An omitted port means 443. " + originRemedy
	case "unknown:repo-path":
		if fields != nil {
			return "Repository " + fields["repository"] + " in redhat.repo is served by " + fields["found"] + " outside the contentBaseURL path. Compare the contentBaseURL path with the base URL in redhat.repo. " + originRemedy
		}
		return "A selected repository is outside the declared content path. Compare the contentBaseURL path with the enabled base URLs in redhat.repo. " + originRemedy
	case "unknown:view":
		return "The enabled repository path does not match the declared Satellite content view. Verify the host assignment, promoted view label and repository URLs."
	case "unknown:repositories":
		return "Check dnf repolist --enabled. Select enabled repository IDs from one Satellite organization and lifecycle environment."
	case "unknown:receipt":
		return "Inspect the RHEL update receipts /var/lib/bootwright-rhel-update-<run>.json and .registration.json, the DNF history and the release lock before retrying. An unreadable or malformed receipt needs operator review."
	case "unknown:monitor":
		return "An existing Ceph monitor requires coordinated maintenance. Do not run the initial OS update on a live monitor."
	case "unknown:update":
		return "The RHEL update observer could not verify the OS, boot identity or transaction receipt. Inspect the release and DNF history on the machine."
	case "unknown:running":
		return "An earlier rhel-update module still runs on <machine> and holds /run/bootwright-rhel-update.lock, so how far it got is unknown. Bootwright does not stop it; wait for it to end."
	}
	return ""
}
