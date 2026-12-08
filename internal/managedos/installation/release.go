package installation

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/managedos"
)

func expectedRelease(policy, declared string) (string, bool) {
	switch policy {
	case managedos.UpdateNone, managedos.UpdateWithinRelease, managedos.UpdateToRelease:
		if updateRelease.MatchString(declared) {
			return declared, true
		}
	case managedos.UpdateToLatest:
		if updateMajor.MatchString(declared) {
			return declared, true
		}
	}
	return "", false
}

func installedReleaseMatches(expected, observed string) bool {
	if !updateRelease.MatchString(observed) {
		return false
	}
	if updateMajor.MatchString(expected) {
		major, _, _ := strings.Cut(observed, ".")
		return major == expected
	}
	return observed == expected
}

func (r Request) validExpectedRelease() bool {
	policy := managedos.UpdateNone
	if r.Update != nil {
		policy = r.Update.Policy
		if policy == managedos.UpdateNone {
			return false
		}
	}
	_, ok := expectedRelease(policy, r.ExpectedRelease)
	return ok && (r.CloudInit == nil || updateRelease.MatchString(r.ExpectedRelease))
}

func releaseFor(profile api.Object) (string, *Update, error) {
	policy := managedos.UpdatePolicy(profile)
	declared := profile.Spec().Get("os", "version").Text()
	release, valid := expectedRelease(policy, declared)
	if !valid {
		switch policy {
		case managedos.UpdateToLatest:
			return "", nil, installUnsupported.Fail(profile.Identity()+" updates to the newest release of "+declared+
				", which is not a <major> such as 9",
				"set spec.os.version on "+profile.Identity()+" to the major alone, or set spec.updates.policy to none on "+profile.Identity())
		case managedos.UpdateWithinRelease, managedos.UpdateToRelease:
			return "", nil, installUnsupported.Fail(profile.Identity()+" updates "+(Update{Policy: policy}).wording(declared)+
				", which is not a <major>.<minor> release such as 9.8",
				"set spec.os.version on "+profile.Identity()+" to the exact release, or set spec.updates.policy to none on "+profile.Identity())
		default:
			return "", nil, installUnsupported.Fail(profile.Identity()+" declares no supported installation release",
				"set spec.os.version to an exact release and select a supported spec.updates.policy on "+profile.Identity())
		}
	}
	if policy == managedos.UpdateNone {
		return release, nil, nil
	}
	return release, &Update{Policy: policy}, nil
}
