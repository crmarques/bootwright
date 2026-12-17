package toolpolicy

import (
	"maps"
	"slices"
	"strings"
)

const openshiftMirror = "https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/"

// The build fixes where each family downloads from, and nothing else about
// its content (TRUST-12, DEC-138). virtctl has a location but its vendor
// signs nothing, so only a digest approves it.
var locations = map[string]func(version string) string{
	"openshift-clients": func(v string) string { return openshiftMirror + v + "/openshift-client-linux-" + v + ".tar.gz" },
	"openshift-install": func(v string) string { return openshiftMirror + v + "/openshift-install-linux-" + v + ".tar.gz" },
	"oc-mirror":         func(v string) string { return openshiftMirror + v + "/oc-mirror.tar.gz" },
	"helm":              func(v string) string { return "https://get.helm.sh/helm-v" + v + "-linux-amd64.tar.gz" },
	"kustomize": func(v string) string {
		return "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv" + v + "/kustomize_v" + v + "_linux_amd64.tar.gz"
	},
	"virtctl": func(v string) string {
		return "https://github.com/kubevirt/kubevirt/releases/download/v" + v + "/virtctl-v" + v + "-linux-amd64"
	},
}

// Families lists, sorted, the families that a downloads entry or a signer
// may name (CONTROLLER-34).
func Families() []string { return slices.Clone(families) }

var families = slices.DeleteFunc(slices.Sorted(maps.Keys(locations)), func(f string) bool { return f == "virtctl" })

// Signable reports a family that a downloads entry or a signer may name.
func Signable(family string) bool { return slices.Contains(families, family) }

// VendorURL is the fixed vendor location of a family's exact version.
func VendorURL(family, version string) (string, bool) {
	location, ok := locations[family]
	if !ok || !patchVersion.MatchString(version) {
		return "", false
	}
	return location(version), true
}

// Origin is the host of a family's fixed vendor location.
func Origin(family string) string {
	raw, ok := VendorURL(family, "0.0.0")
	if !ok {
		return ""
	}
	return Host(raw)
}

// CarriesVersion reports a file name that holds version as one token: no
// digit or "." before it, and no digit or "." and a digit after it
// (CONTROLLER-47 step 5).
func CarriesVersion(name, version string) bool {
	digit := func(i int) bool { return i >= 0 && i < len(name) && name[i] >= '0' && name[i] <= '9' }
	for at := 0; version != ""; {
		i := strings.Index(name[at:], version)
		if i < 0 {
			return false
		}
		start, end := at+i, at+i+len(version)
		before := start > 0 && (digit(start-1) || name[start-1] == '.')
		after := digit(end) || end < len(name) && name[end] == '.' && digit(end+1)
		if !before && !after {
			return true
		}
		at = start + 1
	}
	return false
}

// ListCarriesVersion reports a checksum list in which at least one file name
// carries version (CONTROLLER-47 step 5). It expects a list that
// ListedDigest accepted.
func ListCarriesVersion(list []byte, version string) bool {
	for line := range strings.SplitSeq(string(list), "\n") {
		if m := checksumLine.FindStringSubmatch(line); m != nil && CarriesVersion(m[2], version) {
			return true
		}
	}
	return false
}

// SplitArtifact splits an artifact name into a known family and its full
// version.
func SplitArtifact(name string) (string, string, bool) {
	for family := range locations {
		if version, ok := strings.CutPrefix(name, family+"-"); ok && patchVersion.MatchString(version) {
			return family, version, true
		}
	}
	return "", "", false
}
