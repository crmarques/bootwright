package toolpolicy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// How a catalog entry was approved (TRUST-48).
const (
	ApprovalAdmission = "admission"
	ApprovalDigest    = "digest"
	ApprovalSigner    = "signer"

	LayoutSignedList   = "signedList"
	LayoutChecksumList = "checksumList"
	LayoutPerFile      = "perFile"
)

// Fetched is one file Bootwright fetched for an approval: its origin host and
// URL path, never a user part or query.
type Fetched struct {
	Origin string `json:"origin"`
	Path   string `json:"path"`
}

// Provenance is what the catalog records with an entry about its approval.
type Provenance struct {
	Approval           string    `json:"approval"`
	SHA256             string    `json:"sha256,omitempty"`
	Signer             string    `json:"signer,omitempty"`
	Fingerprint        string    `json:"fingerprint,omitempty"`
	Layout             string    `json:"layout,omitempty"`
	File               string    `json:"file,omitempty"`
	Fetched            []Fetched `json:"fetched,omitempty"`
	ChecksumList       []byte    `json:"checksumList,omitempty"`
	ChecksumListSHA256 string    `json:"checksumListSHA256,omitempty"`
	Signature          []byte    `json:"signature,omitempty"`
	SignatureSHA256    string    `json:"signatureSHA256,omitempty"`
	Release            []byte    `json:"release,omitempty"`
	ReleaseSHA256      string    `json:"releaseSHA256,omitempty"`
	ReleaseImage       string    `json:"releaseImage,omitempty"`
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SignedProvenance records a signer approval with the bytes it checked. For
// signedList, signature is the signed message and list what gpgv took out
// of it.
func SignedProvenance(signer string, s Signer, file string, fetched []Fetched, list, signature []byte) Provenance {
	p := Provenance{Approval: ApprovalSigner, Signer: signer, Fingerprint: s.Fingerprint, Layout: s.Layout(), File: file, Fetched: fetched, Signature: signature, SignatureSHA256: digestOf(signature)}
	if p.Layout != LayoutPerFile {
		p.ChecksumList, p.ChecksumListSHA256 = list, digestOf(list)
	}
	return p
}

// ReleaseProvenance records a release image that a signer approved through
// the release.txt its verified list names (CONTROLLER-53, TRUST-48).
func ReleaseProvenance(signer string, s Signer, fetched []Fetched, list, signature, release []byte, image string) Provenance {
	p := SignedProvenance(signer, s, ReleaseFile, fetched, list, signature)
	p.Release, p.ReleaseSHA256, p.ReleaseImage = release, digestOf(release), image
	return p
}

func (p Provenance) listed() bool {
	return p.Layout == LayoutSignedList || p.Layout == LayoutChecksumList
}

func (p Provenance) release() bool { return p.ReleaseImage != "" }

// Summary drops the recorded bytes, for display (TRUST-48).
func (p Provenance) Summary() Provenance {
	p.ChecksumList, p.Signature, p.Release = nil, nil, nil
	return p
}

// Valid reports a record whose fields fit its approval.
func (p Provenance) Valid() bool {
	noRelease := p.Release == nil && p.ReleaseSHA256 == "" && p.ReleaseImage == ""
	switch p.Approval {
	case ApprovalAdmission:
		return p.SHA256 == "" && p.Signer == "" && p.Signature == nil && p.ChecksumList == nil && noRelease
	case ApprovalDigest:
		return ValidDigest(p.SHA256) && p.Signer == "" && p.Signature == nil && p.ChecksumList == nil && noRelease
	case ApprovalSigner:
		list := p.listed() && len(p.ChecksumList) > 0 && ValidDigest(p.ChecksumListSHA256) ||
			p.Layout == LayoutPerFile && p.ChecksumList == nil && p.ChecksumListSHA256 == ""
		release := noRelease || p.listed() && p.File == ReleaseFile && len(p.Release) > 0 && ValidDigest(p.ReleaseSHA256) && ValidDigest(p.ReleaseImage)
		return list && release && ValidSignerName(p.Signer) && fingerprint.MatchString(p.Fingerprint) && p.File != "" && len(p.Signature) > 0 && ValidDigest(p.SignatureSHA256)
	}
	return false
}

func changed(reason string) error { return diagnostics.ErrProvenanceChanged.Detail(reason) }

// Recheck re-verifies a signer approval for catalog verify (TRUST-49). name,
// origin and digest are the entry's name, recorded source and SHA-256, and
// content the path of its bytes. A note, with a nil error, says the
// signature can no longer be checked and the entry stays usable.
func (p Provenance) Recheck(ctx context.Context, policy Policy, name, origin, digest, content string) (string, error) {
	if p.Approval != ApprovalSigner {
		return "", nil
	}
	if !p.Valid() || digestOf(p.Signature) != p.SignatureSHA256 {
		return "", changed("the recorded signature differs from its recorded SHA-256")
	}
	if p.listed() {
		if digestOf(p.ChecksumList) != p.ChecksumListSHA256 {
			return "", changed("the recorded checksum list differs from its recorded SHA-256")
		}
		want, of := digest, "the entry's SHA-256"
		if p.release() {
			if digestOf(p.Release) != p.ReleaseSHA256 {
				return "", changed("the recorded release.txt differs from its recorded SHA-256")
			}
			version, ok := ReleaseVersion(name)
			if !ok {
				return "", changed("a release image approval is recorded for an entry that is no FIPS installer")
			}
			if image, err := ReleaseImage(p.Release, ReleaseRepository, version); err != nil || image != p.ReleaseImage {
				return "", changed("the recorded release.txt no longer names the recorded release image " + p.ReleaseImage + " of version " + version)
			}
			if !ListCarriesVersion(p.ChecksumList, version) {
				return "", changed("the recorded checksum list names no file of version " + version)
			}
			if origin != ReleaseRepository+"@sha256:"+p.ReleaseImage {
				return "", changed("the entry's recorded source is not the recorded release image " + p.ReleaseImage)
			}
			want, of = p.ReleaseSHA256, "its recorded SHA-256"
		}
		if listed, err := ListedDigest(p.ChecksumList, p.File); err != nil || listed != want {
			return "", changed("the recorded checksum list no longer names " + p.File + " with " + of)
		}
	}
	name, _, ok := policy.SignerByFingerprint(p.Fingerprint)
	if !ok {
		return "no declared signer has the fingerprint " + p.Fingerprint + ", so the signature can no longer be checked", nil
	}
	if problem := policy.KeyProblem(name); problem != "" {
		return "signer " + name + " is unusable because " + problem + ", so the signature can no longer be checked", nil
	}
	k, err := inspect(ctx, policy.Key(name))
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err == missingGnuPG:
		return "", err
	case err != nil:
		return "", changed("the key of signer " + name + " is no longer one usable signing key")
	case k.expired && !k.revoked:
		return "the key of signer " + name + " has expired, so the signature can no longer be checked", nil
	}
	check := func(file string) error { return k.verify(ctx, p.Fingerprint, p.Signature, file) }
	switch p.Layout {
	case LayoutSignedList:
		var list []byte
		if list, err = k.signedContent(ctx, p.Fingerprint, p.Signature); err == nil && !bytes.Equal(list, p.ChecksumList) {
			return "", changed("the recorded signed message no longer holds the recorded checksum list")
		}
	case LayoutChecksumList:
		err = withFile(p.ChecksumList, check)
	default:
		err = check(content)
	}
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err == missingGnuPG:
		return "", err
	case err != nil:
		return "", changed("the recorded signature no longer verifies with signer " + name)
	}
	return "", nil
}
