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

// acquireSigned admits a download that a signer approves (CONTROLLER-47,
// TRUST-47, TRUST-48). The layout files come from the download's own
// directory over the same route, and the signer is the one the review
// showed: a changed scope or key never falls through to another signer.
func (a Acquisition) acquireSigned(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, fetch FetchTool) error {
	signer, s, covered := policy.SignerFor(a.family, toolpolicy.Host(a.Source))
	if !covered || signer != a.Signer || s.Fingerprint != a.Fingerprint {
		return diagnostics.ErrContentUnavailable.Detail("the signer that approved " + a.Name + " in the review changed; review the preparation again")
	}
	if _, listed := policy.Downloads[a.Name]; listed {
		return diagnostics.ErrContentUnavailable.Detail("a downloads entry approves " + a.Name + " since the review, and a digest decides before a signer; review the preparation again")
	}
	failed := func(check string) error {
		return diagnostics.ErrSignatureFailed.Detailf("%s, signer %s: %s", a.Name, signer, check)
	}
	if problem := policy.KeyProblem(signer); problem != "" {
		return failed("the signer is unusable because " + problem)
	}
	named := func(err error) error {
		if check := toolpolicy.FailedCheck(err); check != "" {
			return failed(check)
		}
		return err
	}
	access, err := a.access(active)
	if err != nil {
		return err
	}
	slash := strings.LastIndexByte(a.Source, '/')
	file, err := url.PathUnescape(a.Source[slash+1:])
	if slash < 0 || err != nil || file == "" {
		return unavailableTool
	}
	if s.PerFile != nil && !toolpolicy.CarriesVersion(file, a.version) {
		return failed("the file name carries no version, so its signature cannot bind version " + a.version)
	}
	a.origins = strings.Join(s.Origins, ",")
	// landed holds a fetch to the signer's origins after redirects, even
	// when the fetch tool did not, and records where the bytes came from.
	landed := func(final string) (toolpolicy.Fetched, error) {
		u, err := url.Parse(final)
		if err != nil || u.Hostname() == "" {
			return toolpolicy.Fetched{}, failed("the fetch reported no final URL")
		}
		if err = a.Reached(u); err != nil {
			return toolpolicy.Fetched{}, err
		}
		return fetched(final), nil
	}
	var sources []toolpolicy.Fetched
	small := func(raw string) ([]byte, error) {
		var buf layoutBuffer
		layout := a
		layout.Source = raw
		final, err := fetch(ctx, layout, access.CA, &buf)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case errors.Is(err, diagnostics.ErrSignatureFailed):
				return nil, err
			case buf.over:
				return nil, failed(raw[slash+1:] + " is larger than 1 MiB")
			}
			return nil, failed(raw[slash+1:] + " could not be fetched from " + toolpolicy.Host(raw))
		}
		where, err := landed(final)
		if err != nil {
			return nil, err
		}
		sources = append(sources, where)
		return buf.data, nil
	}
	key := policy.Key(signer)
	var list, signature []byte
	var listed string
	dir := a.Source[:slash+1]
	switch {
	case s.SignedList != nil:
		if signature, err = small(dir + s.SignedList.File); err != nil {
			return err
		}
		if list, err = toolpolicy.VerifySigned(ctx, key, s.Fingerprint, signature); err != nil {
			return named(err)
		}
	case s.ChecksumList != nil:
		if list, err = small(dir + s.ChecksumList.File); err != nil {
			return err
		}
		if signature, err = small(dir + s.ChecksumList.Signature); err != nil {
			return err
		}
		if err = toolpolicy.VerifyBytes(ctx, key, s.Fingerprint, signature, list); err != nil {
			return named(err)
		}
	default:
		if signature, err = small(a.Source + s.PerFile.Suffix); err != nil {
			return err
		}
	}
	if s.PerFile == nil {
		if listed, err = toolpolicy.ListedDigest(list, file); err != nil {
			return named(err)
		}
		if !toolpolicy.ListCarriesVersion(list, a.version) {
			return failed("the signed checksum list names no file of version " + a.version)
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
		final, err := fetch(ctx, a, access.CA, w)
		if err != nil {
			return err
		}
		download, err = landed(final)
		return err
	}
	_, err = store.AdmitArtifact(ctx, a.Name, a.Source, "", workspace.Packaging{}, source, func(artifact workspace.Artifact) (*toolpolicy.Provenance, error) {
		if s.PerFile == nil && artifact.Digest != listed {
			return nil, failed("the SHA-256 of the download differs from its line in the checksum list")
		}
		if copy != nil {
			if err := sameBytes(copy, artifact.Digest); err != nil {
				return nil, err
			}
			if err := toolpolicy.VerifyFile(ctx, key, s.Fingerprint, signature, copy.Name()); err != nil {
				return nil, named(err)
			}
		}
		if err := admissible(policy, artifact); err != nil {
			return nil, err
		}
		provenance := toolpolicy.SignedProvenance(signer, s, file, append([]toolpolicy.Fetched{download}, sources...), list, signature)
		return &provenance, nil
	})
	return err
}
