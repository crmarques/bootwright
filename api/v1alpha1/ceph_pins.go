package v1alpha1

import (
	"errors"
	"fmt"
	"strings"
)

// CephImageEvidence comes from the trusted verifier or a retained receipt.
// The registry resolver must verify each manifest before including its digest.
// It is never accepted as a blueprint input.
type CephImageEvidence struct {
	FSID                 string
	Release              CephRelease
	CanonicalRepository  string
	Digest               string
	VerifiedRepositories map[string]string
}

// PinnedRelease is the private playbook input for one end of a hop.
// Only the selected pull location can be used to start an upgrade.
type PinnedRelease struct {
	CephRelease
	VerifiedImages []string `json:"verifiedImages"`
}

func (r ImageRoute) pin(fsid string, release CephRelease, proof CephImageEvidence) (PinnedRelease, error) {
	var result PinnedRelease
	if fsid == "" || fsid != proof.FSID || proof.Release != release || !release.valid() {
		return result, errors.New("unproven Ceph release or cluster identity")
	}
	image := release.DaemonImage
	name := image[:strings.IndexAny(image, ":@")]
	origin := r.Origin + "/" + name
	suffix := "@" + proof.Digest
	if proof.CanonicalRepository != origin || !imageVersion.MatchString(suffix) ||
		strings.Contains(image, "@") && image != name+suffix {
		return result, errors.New("Ceph repository or digest mismatch")
	}
	result.HostPackageVersion = release.HostPackageVersion
	// A recorded canonical identity may be observed even if it cannot be pulled.
	result.VerifiedImages = []string{origin + suffix}
	for _, attempt := range r.Attempts {
		repo := attempt.Repository + "/" + name
		digest, ok := proof.VerifiedRepositories[repo]
		if !ok {
			continue
		}
		if digest != proof.Digest {
			return PinnedRelease{}, errors.New("Ceph pull location has a different digest")
		}
		if repo != origin {
			result.VerifiedImages = append(result.VerifiedImages, repo+suffix)
		}
		if result.DaemonImage == "" {
			result.DaemonImage = repo + suffix
		}
	}
	if result.DaemonImage == "" {
		return PinnedRelease{}, errors.New("no verified Ceph pull location")
	}
	return result, nil
}

// PinCephUpgrade pairs the two declared releases with independent proofs.
// A changed route can alter the pull location without changing the receipt.
func (d *Dependencies) PinCephUpgrade(id, fsid string, from, to CephImageEvidence) (map[string]PinnedRelease, error) {
	run, ok := d.Runs[id]
	if !ok || run.Target.Kind != CephCluster || RoleOf(run.Binding.Addon.Name) != RoleCephReleaseTransition || run.Binding.Inputs == nil {
		return nil, errors.New("expected an admitted Ceph upgrade")
	}
	routes := d.ImageSources[run.Target.Identity()]
	if len(routes) != 1 || from.Digest == to.Digest {
		return nil, errors.New("ambiguous Ceph route or transition")
	}
	out := map[string]PinnedRelease{}
	for _, pair := range []struct {
		name  string
		proof CephImageEvidence
	}{{"from", from}, {"to", to}} {
		release, ok := releaseInput(run.Binding.Inputs.Values[pair.name])
		if !ok {
			return nil, fmt.Errorf("invalid %s release", pair.name)
		}
		pinned, err := routes[0].pin(fsid, release, pair.proof)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pair.name, err)
		}
		out[pair.name] = pinned
	}
	return out, nil
}
