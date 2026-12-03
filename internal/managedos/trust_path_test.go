package managedos

import "testing"

func TestTrustPathFindingNamesThePathAndWhatStandsThere(t *testing.T) {
	for detail, want := range map[string]string{
		"directory:missing":       "/etc/rhsm/ca is missing",
		"directory:link":          "/etc/rhsm/ca is a link",
		"directory:not-directory": "/etc/rhsm/ca is not a directory",
		"directory:owner:1000":    "/etc/rhsm/ca is owned by uid 1000, not root",
		"directory:mode:775":      "/etc/rhsm/ca is of mode 0775, writable by others than root",
		"file:link":               "/etc/rhsm/ca/bootwright-satellite.pem is a link",
		"file:not-regular":        "/etc/rhsm/ca/bootwright-satellite.pem is not a regular file",
		"file:too-large":          "/etc/rhsm/ca/bootwright-satellite.pem is larger than a CA bundle",
		"file:unopenable":         "/etc/rhsm/ca/bootwright-satellite.pem is not openable",
		"":                        "an unnamed path of /etc/rhsm/ca is unknown",
		"file:/etc/passwd":        "an unnamed path of /etc/rhsm/ca is unknown",
		"directory:mode:77777":    "an unnamed path of /etc/rhsm/ca is unknown",
	} {
		if got := TrustPathFinding(detail); got != want {
			t.Errorf("TrustPathFinding(%q) = %q, want %q", detail, got, want)
		}
	}
}
