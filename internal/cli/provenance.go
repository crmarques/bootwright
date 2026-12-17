package cli

import (
	"context"
	"errors"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/toolpolicy"
	"github.com/crmarques/bootwright/internal/workspace"
)

func summaries(artifacts []workspace.Artifact) []workspace.Artifact {
	shown := make([]workspace.Artifact, len(artifacts))
	for i, a := range artifacts {
		shown[i] = a.Summary()
	}
	return shown
}

// recheckProvenance verifies each signer approval again for catalog verify
// (TRUST-49). A changed record fails the command; a signature that can no
// longer be checked is a note and the entry stays usable. The result shows
// provenance without its recorded bytes (TRUST-48).
func (c *command) recheckProvenance(ctx context.Context, artifacts []workspace.Artifact) ([]workspace.Artifact, error) {
	policy, err := toolpolicy.Read()
	if err != nil {
		return nil, err
	}
	var changed, revoked []string
	shown := make([]workspace.Artifact, 0, len(artifacts))
	for _, a := range artifacts {
		if a.Provenance != nil {
			if image := a.Provenance.ApprovedDigest(a.Digest); image != "" {
				if policy.IsRevoked(image) {
					revoked = append(revoked, a.Name+": the release image "+image+" it was extracted from is revoked")
				}
				c.notes = append(c.notes, diagnostic{Code: "trust.provenance-extracted", Class: "note", Message: a.Name + ": extracted from release image " + image + "; its bytes are attested by that extraction, not by a signature over them"})
			}
			note, err := a.Provenance.Recheck(ctx, policy, a.Name, a.Origin, a.Digest, c.Store.ContentPath(a.Name))
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case errors.Is(err, diagnostics.ErrProvenanceChanged):
				changed = append(changed, a.Name+": "+strings.TrimPrefix(err.Error(), string(diagnostics.ErrProvenanceChanged)+": "))
			case err != nil:
				return nil, err
			case note != "":
				c.notes = append(c.notes, diagnostic{Code: "trust.provenance-unchecked", Class: "note", Message: a.Name + ": " + note})
			}
		}
		shown = append(shown, a.Summary())
	}
	if len(changed) > 0 {
		return shown, diagnostics.ErrProvenanceChanged.Detail(strings.Join(changed, "; "))
	}
	if len(revoked) > 0 {
		return shown, diagnostics.ErrContentUnavailable.Detail(strings.Join(revoked, "; "))
	}
	return shown, nil
}
