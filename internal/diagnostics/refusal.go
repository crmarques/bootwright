package diagnostics

import "errors"

// Only these values can carry an observation refusal through an error chain.
// Native output is never a diagnostic identifier.
type refusal string

const (
	ErrAccessNotReady        refusal = "access.not-ready"
	ErrInitialFieldChanged   refusal = "apply.initial-field-changed"
	ErrCephChangeNotPossible refusal = "ceph-resources.change-not-possible"
	ErrServerUnreachable     refusal = "git.server-unreachable"
	ErrGitDiverged           refusal = "git.diverged"
	ErrReaderRefused         refusal = "git.reader-refused"
	ErrReviewRequired        refusal = "git.review-required"
	ErrApprovalMismatch      refusal = "packages.approve-mismatch"
	ErrCSRNotApproved        refusal = "openshift.request-not-approved"
	ErrCapacityExceeded      refusal = "providers.capacity-exceeded"
	ErrHostNotReady          refusal = "providers.host-not-ready"
	ErrClaimedElsewhere      refusal = "safety.claimed-elsewhere"
	ErrControllerTarget      refusal = "safety.controller-target"
	ErrForeign               refusal = "safety.foreign"
	ErrIdentityMismatch      refusal = "safety.identity-mismatch"
	ErrIsolationRequired     refusal = "safety.isolation-required"
	ErrMachineOn             refusal = "safety.machine-on"
	ErrExpiredValue          refusal = "secrets.expired"
	ErrKeyringUnreadable     refusal = "secrets.keyring-unreadable"
	ErrMissingValue          refusal = "secrets.value-missing"
	ErrUnfitValue            refusal = "secrets.value-unfit"
	ErrRecoveryIncomplete    refusal = "state.recovery-incomplete"
	ErrContentUnavailable    refusal = "trust.content-unavailable"
	ErrHostKeyNotTrusted     refusal = "trust.host-key-not-trusted"
	ErrReleaseNotAccepted    refusal = "versions.release-not-accepted"
)

func (r refusal) Error() string { return string(r) }

// RefusalCode returns the stable reason without exposing wrapper text.
func RefusalCode(err error) (string, bool) {
	var code refusal
	if !errors.As(err, &code) {
		return "", false
	}
	return string(code), true
}

// Unverified observations stay blocked. Only these fixed descriptions can
// accompany the failure through a provider or a nested installation check.
type failedCheck string

const (
	ErrSSHLogin           failedCheck = "SSH could not establish a session with the declared lifecycle key. Verify the account and authorized key, or enroll the machine using an existing administrator login."
	ErrSSHPrivilege       failedCheck = "The SSH session did not prove root access. Check the declared privilege and passwordless sudo for the lifecycle account."
	ErrHardwareRead       failedCheck = "Redfish hardware proof failed. Verify the system endpoint, UUID, serial number, complete NIC inventory and power state."
	ErrControllerIdentity failedCheck = "Could not exclude the controller as the target. Verify the controller's system UUID and network interfaces."
	ErrCertificate        failedCheck = "TLS certificate verification failed. Check the endpoint name, certificate validity and trust bundle."
	ErrCredential         failedCheck = "Authentication or authorization failed. Check the configured account and permissions."
	ErrDNS                failedCheck = "Name resolution failed. Check the endpoint and controller DNS."
	ErrUnreachable        failedCheck = "The endpoint is unreachable. Check the route and listening port."
	ErrTimeout            failedCheck = "The endpoint timed out. Check connectivity and service health."
	ErrProxy              failedCheck = "The proxy request failed. Check the proxy route and credentials."
)

func (e failedCheck) Error() string { return "safety.unknown-state: " + string(e) }

func CheckHint(err error) string {
	var check failedCheck
	if errors.As(err, &check) {
		return string(check)
	}
	return ""
}
