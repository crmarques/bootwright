package diagnostics

import (
	"errors"
	"fmt"
	"slices"
)

// Only these values can carry an observation refusal through an error chain.
// Native output is never a diagnostic identifier.
type refusal string

const (
	ErrAccessNotReady        refusal = "access.not-ready"
	ErrInitialFieldChanged   refusal = "apply.initial-field-changed"
	ErrCephChangeNotPossible refusal = "ceph-resources.change-not-possible"
	ErrCephChangeUnsupported refusal = "ceph.change-unsupported"
	ErrAbsenceNotProved      refusal = "destroy.absence-not-proved"
	ErrRemovalInput          refusal = "destroy.input-unavailable"
	ErrServerUnreachable     refusal = "git.server-unreachable"
	ErrGitDiverged           refusal = "git.diverged"
	ErrReaderRefused         refusal = "git.reader-refused"
	ErrReviewRequired        refusal = "git.review-required"
	ErrApprovalMismatch      refusal = "packages.approve-mismatch"
	ErrCSRNotApproved        refusal = "openshift.request-not-approved"
	ErrInstallRefused        refusal = "os.install-refused"
	ErrInstallFailed         refusal = "os.install-failed"
	ErrCapacityExceeded      refusal = "providers.capacity-exceeded"
	ErrHostNotReady          refusal = "providers.host-not-ready"
	ErrDiskAmbiguous         refusal = "machines.disk-ambiguous"
	ErrMediaTrustUnavailable refusal = "machines.media-trust-unavailable"
	ErrClaimedElsewhere      refusal = "safety.claimed-elsewhere"
	ErrControllerTarget      refusal = "safety.controller-target"
	ErrForeign               refusal = "safety.foreign"
	ErrIdentityMismatch      refusal = "safety.identity-mismatch"
	ErrIsolationRequired     refusal = "safety.isolation-required"
	ErrMachineOn             refusal = "safety.machine-on"
	ErrExpiredValue          refusal = "secrets.expired"
	ErrKeyringUnreadable     refusal = "secrets.keyring-unreadable"
	ErrInteractionRequired   refusal = "secrets.interaction-required"
	ErrLoggedInput           refusal = "secrets.input-logged"
	ErrLoginRefused          refusal = "secrets.login-refused"
	ErrMissingValue          refusal = "secrets.value-missing"
	ErrRebindRefused         refusal = "secrets.rebind-refused"
	ErrUnfitValue            refusal = "secrets.value-unfit"
	ErrRecoveryIncomplete    refusal = "state.recovery-incomplete"
	ErrContentUnavailable    refusal = "trust.content-unavailable"
	ErrHostKeyNotTrusted     refusal = "trust.host-key-not-trusted"
	ErrProvenanceChanged     refusal = "trust.provenance-changed"
	ErrSignatureFailed       refusal = "trust.signature-failed"
	ErrFingerprintMismatch   refusal = "trust.signer-fingerprint-mismatch"
	ErrSignerKeyRefused      refusal = "trust.signer-key-refused"
	ErrSignerKeyUnsupported  refusal = "trust.signer-key-unsupported"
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

// A twin keeps the text of a literal that starts with a refusal code. Only
// the command report reads its code. RefusalCode never sees a twin, so an
// observation still needs the bare refusal to carry its reason.
type twin struct {
	code refusal
	err  error
}

func (t *twin) Error() string        { return t.err.Error() }
func (t *twin) Unwrap() error        { return t.err }
func (t *twin) Is(target error) bool { return target == error(t.code) }

// Twin returns an error with the bare code as its text.
func (r refusal) Twin() error { return &twin{r, errors.New(string(r))} }

// Detail returns an error with the text "code: detail".
func (r refusal) Detail(detail string) error {
	return &twin{r, errors.New(string(r) + ": " + detail)}
}

// Detailf formats the detail and may wrap a cause with %w.
func (r refusal) Detailf(format string, args ...any) error {
	return &twin{r, fmt.Errorf(string(r)+": "+format, args...)}
}

// Unknown keeps the text of an observation error that names no typed
// refusal and carries safety.unknown-state (ARCHITECTURE-20).
func Unknown(err error) error { return &twin{refusal("safety.unknown-state"), err} }

// Typed reports whether a value in err's chain carries a code.
func Typed(err error) bool {
	if _, ok := Carried(err); ok {
		return true
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return Typed(e.Unwrap())
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(e.Unwrap(), Typed)
	}
	return false
}

// Carried returns the code that err itself carries, without unwrapping.
func Carried(err error) (string, bool) {
	switch e := err.(type) {
	case refusal:
		return string(e), true
	case *twin:
		return string(e.code), true
	case failedCheck:
		return "safety.unknown-state", true
	}
	return "", false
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
