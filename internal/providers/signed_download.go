package providers

import (
	"context"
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

// acquireSigned admits a download that a signer approves (CONTROLLER-47,
// TRUST-47, TRUST-48). The layout files come from the download's own
// directory over the same route, and the signer is the one the review
// showed: a changed scope or key never falls through to another signer.
func (a Acquisition) acquireSigned(ctx context.Context, store workspace.Store, active workspace.Context, policy toolpolicy.Policy, fetch FetchTool) error {
	signer, s, covered := policy.SignerFor(a.family, toolpolicy.Host(a.Source))
	if !covered || signer != a.Signer || s.Fingerprint != a.Fingerprint {
		return diagnostics.ErrContentUnavailable.Detail("the signer that approved " + a.Name + " in the review changed; review the preparation again")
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
	small := func(raw string) ([]byte, error) {
		var buf layoutBuffer
		layout := a
		layout.Source = raw
		if err := fetch(ctx, layout, access.CA, &buf); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if buf.over {
				return nil, failed(raw[slash+1:] + " is larger than 1 MiB")
			}
			return nil, failed(raw[slash+1:] + " could not be fetched from " + toolpolicy.Host(raw))
		}
		return buf.data, nil
	}
	key := policy.Key(signer)
	sources := []toolpolicy.Fetched{fetched(a.Source)}
	var list, signature []byte
	var listed string
	dir := a.Source[:slash+1]
	switch {
	case s.SignedList != nil:
		if signature, err = small(dir + s.SignedList.File); err != nil {
			return err
		}
		sources = append(sources, fetched(dir+s.SignedList.File))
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
		sources = append(sources, fetched(dir+s.ChecksumList.File), fetched(dir+s.ChecksumList.Signature))
		if err = toolpolicy.VerifyBytes(ctx, key, s.Fingerprint, signature, list); err != nil {
			return named(err)
		}
	default:
		if signature, err = small(a.Source + s.PerFile.Suffix); err != nil {
			return err
		}
		sources = append(sources, fetched(a.Source+s.PerFile.Suffix))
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
	provenance := toolpolicy.SignedProvenance(signer, s, file, sources, list, signature)
	var copy *os.File
	if s.PerFile != nil {
		if copy, err = os.CreateTemp("", "bootwright-signed-"); err != nil {
			return err
		}
		defer os.Remove(copy.Name())
		defer copy.Close()
	}
	source := func(w io.Writer) error {
		if copy != nil {
			w = io.MultiWriter(w, copy)
		}
		return fetch(ctx, a, access.CA, w)
	}
	_, err = store.AdmitArtifact(ctx, a.Name, a.Source, "", workspace.Packaging{}, source, func(artifact workspace.Artifact) (*toolpolicy.Provenance, error) {
		if s.PerFile == nil && artifact.Digest != listed {
			return nil, failed("the SHA-256 of the download differs from its line in the checksum list")
		}
		if copy != nil {
			if err := copy.Sync(); err != nil {
				return nil, err
			}
			if err := toolpolicy.VerifyFile(ctx, key, s.Fingerprint, signature, copy.Name()); err != nil {
				return nil, named(err)
			}
		}
		if err := admissible(policy, artifact); err != nil {
			return nil, err
		}
		return &provenance, nil
	})
	return err
}
