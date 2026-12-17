package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

var errLayoutTooLarge = errors.New("layout file too large")

type layoutBuffer struct {
	data []byte
	over bool
}

func (b *layoutBuffer) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > toolpolicy.MaxLayoutSize {
		b.over = true
		return 0, errLayoutTooLarge
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func fetched(raw string) toolpolicy.Fetched {
	u, err := url.Parse(raw)
	if err != nil {
		return toolpolicy.Fetched{}
	}
	return toolpolicy.Fetched{Origin: u.Hostname(), Path: u.EscapedPath()}
}

func restart(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err := f.Seek(0, io.SeekStart)
	return err
}

// sameBytes holds the copy that gpgv checks to the bytes the catalog
// admits, so a per-file signature never covers other content (CONTROLLER-47
// step 4).
func sameBytes(f *os.File, digest string) error {
	if err := f.Sync(); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return diagnostics.ErrSignatureFailed.Detail("the copy checked by gpgv differs from the downloaded bytes")
	}
	return nil
}

// layoutFetch fetches the files of a signer's layout over the route of one
// acquisition and records where each was finally read (CONTROLLER-47).
type layoutFetch struct {
	ctx     context.Context
	a       Acquisition
	signer  string
	ca      []byte
	fetch   FetchTool
	sources []toolpolicy.Fetched
}

func (f *layoutFetch) failed(check string) error {
	return diagnostics.ErrSignatureFailed.Detailf("%s, signer %s: %s", f.a.Name, f.signer, check)
}

func (f *layoutFetch) named(err error) error {
	if check := toolpolicy.FailedCheck(err); check != "" {
		return f.failed(check)
	}
	return err
}

// landed holds a fetch to the signer's origins after redirects, even when
// the fetch tool did not, and records where the bytes came from.
func (f *layoutFetch) landed(final string) (toolpolicy.Fetched, error) {
	u, err := url.Parse(final)
	if err != nil || u.Hostname() == "" {
		return toolpolicy.Fetched{}, f.failed("the fetch reported no final URL")
	}
	if err = f.a.Reached(u); err != nil {
		return toolpolicy.Fetched{}, err
	}
	return fetched(final), nil
}

func (f *layoutFetch) small(raw string) ([]byte, error) {
	var buf layoutBuffer
	layout := f.a
	layout.Source = raw
	name := raw[strings.LastIndexByte(raw, '/')+1:]
	final, err := f.fetch(f.ctx, layout, f.ca, &buf)
	if err != nil {
		switch {
		case f.ctx.Err() != nil:
			return nil, f.ctx.Err()
		case errors.Is(err, diagnostics.ErrSignatureFailed):
			return nil, err
		case buf.over:
			return nil, f.failed(name + " is larger than 1 MiB")
		}
		return nil, f.failed(name + " could not be fetched from " + toolpolicy.Host(raw))
	}
	where, err := f.landed(final)
	if err != nil {
		return nil, err
	}
	f.sources = append(f.sources, where)
	return buf.data, nil
}

// verifiedList fetches a listed layout from dir and returns the checksum
// list that the signature covers and the signature or signed message.
func (f *layoutFetch) verifiedList(key []byte, s toolpolicy.Signer, dir string) (list, signature []byte, err error) {
	if s.SignedList != nil {
		if signature, err = f.small(dir + s.SignedList.File); err != nil {
			return nil, nil, err
		}
		if list, err = toolpolicy.VerifySigned(f.ctx, key, s.Fingerprint, signature); err != nil {
			return nil, nil, f.named(err)
		}
		return list, signature, nil
	}
	if list, err = f.small(dir + s.ChecksumList.File); err != nil {
		return nil, nil, err
	}
	if signature, err = f.small(dir + s.ChecksumList.Signature); err != nil {
		return nil, nil, err
	}
	if err = toolpolicy.VerifyBytes(f.ctx, key, s.Fingerprint, signature, list); err != nil {
		return nil, nil, f.named(err)
	}
	return list, signature, nil
}

// listedFor reads the digest that a verified list gives file and binds the
// list to the acquisition's version (CONTROLLER-47 steps 4 and 5).
func (f *layoutFetch) listedFor(list []byte, file string) (string, error) {
	listed, err := toolpolicy.ListedDigest(list, file)
	if err != nil {
		return "", f.named(err)
	}
	if !toolpolicy.ListCarriesVersion(list, f.a.version) {
		return "", f.failed("the signed checksum list names no file of version " + f.a.version)
	}
	return listed, nil
}

// startSigned checks that the reviewed signer still decides and opens the
// fetch of its layout.
func (a Acquisition) startSigned(ctx context.Context, active workspace.Context, policy toolpolicy.Policy, signer string, s toolpolicy.Signer, fetch FetchTool) (*layoutFetch, error) {
	f := &layoutFetch{ctx: ctx, a: a, signer: signer, fetch: fetch}
	if problem := policy.KeyProblem(signer); problem != "" {
		return nil, f.failed("the signer is unusable because " + problem)
	}
	access, err := a.access(active)
	if err != nil {
		return nil, err
	}
	f.ca = access.CA
	f.a.origins = strings.Join(s.Origins, ",")
	return f, nil
}

func signerChanged(name string) error {
	return diagnostics.ErrContentUnavailable.Detail("the signer that approved " + name + " in the review changed; review the preparation again")
}

// acquireSigned admits a download that a signer approves (CONTROLLER-47,
// TRUST-47, TRUST-48). The layout files come from the download's own
// directory over the same route, and the signer is the one the review
// showed: a changed scope or key never falls through to another signer.
func (a Acquisition) acquireSigned(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, fetch FetchTool) error {
	signer, s, covered := policy.SignerFor(a.family, toolpolicy.Host(a.Source))
	if !covered || signer != a.Signer || s.Fingerprint != a.Fingerprint {
		return signerChanged(a.Name)
	}
	if _, listed := policy.Downloads[a.Name]; listed {
		return diagnostics.ErrContentUnavailable.Detail("a downloads entry approves " + a.Name + " since the review, and a digest decides before a signer; review the preparation again")
	}
	f, err := a.startSigned(ctx, active, policy, signer, s, fetch)
	if err != nil {
		return err
	}
	a = f.a
	slash := strings.LastIndexByte(a.Source, '/')
	file, err := url.PathUnescape(a.Source[slash+1:])
	if slash < 0 || err != nil || file == "" {
		return unavailableTool
	}
	if s.PerFile != nil && !toolpolicy.CarriesVersion(file, a.version) {
		return f.failed("the file name carries no version, so its signature cannot bind version " + a.version)
	}
	key := policy.Key(signer)
	var list, signature []byte
	var listed string
	if s.PerFile != nil {
		if signature, err = f.small(a.Source + s.PerFile.Suffix); err != nil {
			return err
		}
	} else {
		if list, signature, err = f.verifiedList(key, s, a.Source[:slash+1]); err != nil {
			return err
		}
		if listed, err = f.listedFor(list, file); err != nil {
			return err
		}
		if policy.IsRevoked(listed) {
			return diagnostics.ErrContentUnavailable.Detail(a.Name + ": the vendor's signed list names a revoked SHA-256 " + listed)
		}
	}
	var copy *os.File
	if s.PerFile != nil {
		if copy, err = os.CreateTemp("", "bootwright-signed-"); err != nil {
			return err
		}
		defer os.Remove(copy.Name())
		defer copy.Close()
	}
	var download toolpolicy.Fetched
	source := func(w io.Writer) error {
		if copy != nil {
			if err := restart(copy); err != nil {
				return err
			}
			w = io.MultiWriter(w, copy)
		}
		final, err := fetch(ctx, a, f.ca, w)
		if err != nil {
			return err
		}
		download, err = f.landed(final)
		return err
	}
	_, err = store.AdmitArtifact(ctx, a.Name, a.Source, "", workspace.Packaging{}, source, func(artifact workspace.Artifact) (*toolpolicy.Provenance, error) {
		if s.PerFile == nil && artifact.Digest != listed {
			return nil, f.failed("the SHA-256 of the download differs from its line in the checksum list")
		}
		if copy != nil {
			if err := sameBytes(copy, artifact.Digest); err != nil {
				return nil, err
			}
			if err := toolpolicy.VerifyFile(ctx, key, s.Fingerprint, signature, copy.Name()); err != nil {
				return nil, f.named(err)
			}
		}
		if err := admissible(policy, artifact, toolpolicy.Provenance{}); err != nil {
			return nil, err
		}
		provenance := toolpolicy.SignedProvenance(signer, s, file, append([]toolpolicy.Fetched{download}, f.sources...), list, signature)
		return &provenance, nil
	})
	return err
}

// acquireRelease extracts a FIPS installer from the release image that the
// signed release.txt of its version names (CONTROLLER-40 step 3,
// CONTROLLER-53). Nothing is pulled before the list, release.txt and the
// digest pass, and the image is pulled only by that digest.
func (a Acquisition) acquireRelease(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, fetch FetchTool, extract extractFIPS) error {
	if _, explicit := policy.ReleaseImages[a.version]; explicit {
		return diagnostics.ErrContentUnavailable.Detail("a releaseImages entry approves the release image of " + a.version + " since the review, and it decides before a signer; review the preparation again")
	}
	signer, s, covered := policy.ReleaseSigner(a.version)
	installer, located := toolpolicy.VendorURL(toolpolicy.ReleaseFamily, a.version)
	if !covered || !located || signer != a.Signer || s.Fingerprint != a.Fingerprint {
		return signerChanged(a.Name)
	}
	f, err := a.startSigned(ctx, active, policy, signer, s, fetch)
	if err != nil {
		return err
	}
	dir := installer[:strings.LastIndexByte(installer, '/')+1]
	list, signature, err := f.verifiedList(policy.Key(signer), s, dir)
	if err != nil {
		return err
	}
	listed, err := f.listedFor(list, toolpolicy.ReleaseFile)
	if err != nil {
		return err
	}
	if policy.IsRevoked(listed) {
		return diagnostics.ErrContentUnavailable.Detail(a.Name + ": the vendor's signed list names a revoked SHA-256 " + listed + " for release.txt")
	}
	release, err := f.small(dir + toolpolicy.ReleaseFile)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(release); hex.EncodeToString(sum[:]) != listed {
		return f.failed("the SHA-256 of release.txt differs from its line in the checksum list")
	}
	image, err := toolpolicy.ReleaseImage(release, releaseRepository, a.version)
	if err != nil {
		return f.named(err)
	}
	if policy.IsRevoked(image) {
		return diagnostics.ErrContentUnavailable.Detail(a.Name + ": the signed release.txt names a revoked release image " + image)
	}
	a.Source = releaseRepository + "@sha256:" + image
	provenance := toolpolicy.ReleaseProvenance(signer, s, f.sources, list, signature, release, image)
	_, err = store.AdmitArtifact(ctx, a.Name, a.Source, "", workspace.Packaging{}, a.extraction(ctx, store, active, policy, image, extract), func(artifact workspace.Artifact) (*toolpolicy.Provenance, error) {
		if err := admissible(policy, artifact, provenance); err != nil {
			return nil, err
		}
		return &provenance, nil
	})
	return err
}
