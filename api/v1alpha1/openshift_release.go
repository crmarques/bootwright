package v1alpha1

import (
	"regexp"
	"strings"
)

var releaseNumber = regexp.MustCompile("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")
var releaseNumberMajor4 = regexp.MustCompile(`^4\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var channelName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9.]{0,126}$`)
var standardChannel = regexp.MustCompile(`^(?:stable|fast|candidate|eus)-([0-9]+\.[0-9]+)$`)

// ValidReleaseNumber accepts a canonical major.minor.patch release of any major.
func ValidReleaseNumber(version string) bool { return releaseNumber.MatchString(version) }

// ValidReleaseNumberMajor4 accepts a canonical major.minor.patch release of major 4.
func ValidReleaseNumberMajor4(version string) bool { return releaseNumberMajor4.MatchString(version) }

// DefaultChannel names the stable channel of a version's major.minor.
func DefaultChannel(version string) (string, bool) {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return "", false
	}
	return "stable-" + strings.Join(parts[:2], "."), true
}

// ValidChannel checks consistency only. The update service determines
// which releases are reachable, including those on custom channels.
func (r OpenShiftRelease) ValidChannel() bool {
	if !releaseNumber.MatchString(r.Version) || !channelName.MatchString(r.Channel) {
		return false
	}
	match := standardChannel.FindStringSubmatch(r.Channel)
	if match == nil {
		return true
	}
	target := match[1] + ".0"
	baseline := r.Version[:strings.LastIndexByte(r.Version, '.')] + ".0"
	return releaseNumber.MatchString(target) && !advances(target, baseline)
}

// Canonical decimal components compare by length, then lexically, without overflow.
func advances(from, to string) bool {
	a, b := strings.Split(from, "."), strings.Split(to, ".")
	for i, x := range a {
		if len(x) != len(b[i]) {
			return len(x) < len(b[i])
		}
		if x != b[i] {
			return x < b[i]
		}
	}
	return false
}
