package toolpolicy

import (
	"regexp"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// ReleaseFamily is the family whose signer approves a release image, and
// ReleaseFile the file of its release directory that names the image
// (CONTROLLER-40, CONTROLLER-53).
const (
	ReleaseFamily     = "openshift-install"
	ReleaseFile       = "release.txt"
	ReleaseArtifact   = "openshift-install-fips"
	ReleaseRepository = api.ReleaseRepository
)

// ReleaseVersion returns the version of a FIPS installer entry's name.
func ReleaseVersion(name string) (string, bool) {
	version, ok := strings.CutPrefix(name, ReleaseArtifact+"-")
	return version, ok && patchVersion.MatchString(version)
}

// ApprovedDigest is the release image digest that approved an extracted
// installer, by releaseImages or by a signer, or "" for any other entry.
func (p Provenance) ApprovedDigest(entry string) string {
	switch {
	case p.release():
		return p.ReleaseImage
	case p.Approval == ApprovalDigest && p.SHA256 != entry:
		return p.SHA256
	}
	return ""
}

var (
	pullFromLine = regexp.MustCompile(`^Pull From:[ \t]+([^ \t]+)[ \t]*$`)
	digestLine   = regexp.MustCompile(`^Digest:[ \t]+([^ \t]+)[ \t]*$`)
	nameLine     = regexp.MustCompile(`^Name:[ \t]+([^ \t]+)[ \t]*$`)
)

// ReleaseSigner returns the signer that approves the release image of
// version: the one that covers ReleaseFamily on its fixed host with a
// listed layout (CONTROLLER-40 step 3).
func (p Policy) ReleaseSigner(version string) (string, Signer, bool) {
	source, ok := VendorURL(ReleaseFamily, version)
	if !ok {
		return "", Signer{}, false
	}
	name, s, covered := p.SignerFor(ReleaseFamily, Host(source))
	if !covered || s.Layout() == LayoutPerFile {
		return "", Signer{}, false
	}
	return name, s, true
}

// ReleaseImage reads the SHA-256 of the release image that release.txt
// names in repository, strictly (CONTROLLER-53 step 3). An empty version
// skips the Name line, for a recheck that does not know it.
func ReleaseImage(text []byte, repository, version string) (string, error) {
	ref, digest, err := releasePull(text, version)
	if err != nil {
		return "", err
	}
	if ref != repository {
		return "", signatureFailed("the release.txt does not name a release image of " + repository + " by its SHA-256 digest")
	}
	return digest, nil
}

func releasePull(text []byte, version string) (string, string, error) {
	fail := func(check string) (string, string, error) { return "", "", signatureFailed(check) }
	s := string(text)
	if strings.ContainsRune(s, '\r') || strings.ContainsRune(s, 0) {
		return fail("the release.txt is malformed")
	}
	var pulls, digests, names []string
	for line := range strings.SplitSeq(s, "\n") {
		switch {
		case strings.HasPrefix(line, "Pull From:"):
			pulls = append(pulls, line)
		case strings.HasPrefix(line, "Digest:"):
			digests = append(digests, line)
		case strings.HasPrefix(line, "Name:"):
			names = append(names, line)
		}
	}
	if len(pulls) != 1 {
		return fail("the release.txt does not hold exactly one Pull From line")
	}
	m := pullFromLine.FindStringSubmatch(pulls[0])
	if m == nil {
		return fail("the Pull From line of release.txt is malformed")
	}
	ref, digest, ok := strings.Cut(m[1], "@sha256:")
	if !ok || ref == "" || !ValidDigest(digest) {
		return fail("the Pull From line of release.txt names no release image by its SHA-256 digest")
	}
	if len(digests) > 1 || len(names) > 1 {
		return fail("the release.txt repeats its Digest or Name line")
	}
	if len(digests) == 1 {
		if m = digestLine.FindStringSubmatch(digests[0]); m == nil || m[1] != "sha256:"+digest {
			return fail("the Digest line of release.txt disagrees with its Pull From line")
		}
	}
	if version != "" {
		if len(names) == 0 {
			return fail("the release.txt has no Name line")
		}
		if m = nameLine.FindStringSubmatch(names[0]); m == nil || m[1] != version {
			return fail("the release.txt names another release than " + version)
		}
	}
	return ref, digest, nil
}
