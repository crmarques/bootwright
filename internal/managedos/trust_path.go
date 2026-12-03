package managedos

import (
	"regexp"
	"strings"
)

const (
	SatelliteCADirectory = "/etc/rhsm/ca"
	SatelliteCAPath      = SatelliteCADirectory + "/bootwright-satellite.pem"
	TrustPathRemedy      = "restore " + SatelliteCADirectory + " as a root-owned directory writable by root alone, with no link or other non-regular file at " + SatelliteCAPath
)

var trustPathCause = regexp.MustCompile(`^(directory|file):(missing|unopenable|link|not-directory|not-regular|too-large|owner:[0-9]{1,10}|mode:[0-7]{3,4})$`)

var trustPathFound = map[string]string{
	"missing": "missing", "unopenable": "not openable", "link": "a link", "not-directory": "not a directory",
	"not-regular": "not a regular file", "too-large": "larger than a CA bundle",
}

func TrustPathFinding(detail string) string {
	if !trustPathCause.MatchString(detail) {
		return "an unnamed path of " + SatelliteCADirectory + " is unknown"
	}
	place, found, _ := strings.Cut(detail, ":")
	path := SatelliteCADirectory
	if place == "file" {
		path = SatelliteCAPath
	}
	if owner, ok := strings.CutPrefix(found, "owner:"); ok {
		return path + " is owned by uid " + owner + ", not root"
	}
	if mode, ok := strings.CutPrefix(found, "mode:"); ok {
		return path + " is of mode 0" + strings.TrimLeft(mode, "0") + ", writable by others than root"
	}
	return path + " is " + trustPathFound[found]
}
