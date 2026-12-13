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
