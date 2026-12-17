package providers

import (
	"encoding/hex"
	"os"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A controller review is local administrator evidence. Never restore it
// with the context or obtain it through the normal blueprint repository.
type ControllerReview struct {
	Owner      string    `json:"context"`
	Point      string    `json:"pointId"`
	Activation string    `json:"activationId"`
	Controller string    `json:"controller"`
	Mode       string    `json:"mode"`
	Evidence   string    `json:"evidenceSHA256"`
	Checked    time.Time `json:"checked"`
	Expires    time.Time `json:"expires"`
	sha256     string
}

func ControllerReviewFile(p *workspace.Point) string {
	return protected.Recoveries.Path(p.Owner, p.ID+".controller")
}

func (r ControllerReview) valid(p *workspace.Point, host string, now time.Time) bool {
	evidence, err := hex.DecodeString(r.Evidence)
	return err == nil && len(evidence) == 32 && strings.ToLower(r.Evidence) == r.Evidence &&
		r.Owner == p.Owner && r.Point == p.ID && p.Activation != "" && r.Activation == p.Activation &&
		host != "" && r.Controller == host && (r.Mode == "fenced" || r.Mode == "isolated-rehearsal") &&
		!r.Checked.Before(p.Created) && fresh(r.Checked, r.Expires, now)
}

// ReviewController admits the review, or with an admitted one finds the
// same bytes again: expiry ends admission only (SAFETY-51, STATE-74).
func ReviewController(p *workspace.Point, admitted *ControllerReview) (ControllerReview, error) {
	path := ControllerReviewFile(p)
	refused := diagnostics.ErrRecoveryIncomplete.Detailf("verify controller isolation for activation %s in %s", p.Activation, path)
	if admitted != nil {
		if (protected.Admission{File: path, SHA256: admitted.sha256}).Recheck() != nil {
			return ControllerReview{}, refused
		}
		return *admitted, nil
	}
	var r ControllerReview
	host, err := os.Hostname()
	a, err2 := protected.Recoveries.Admit(path, p.Owner, time.Now(), &r, func() bool { return err == nil && r.valid(p, host, time.Now()) })
	if err2 != nil {
		return ControllerReview{}, refused
	}
	r.sha256 = a.SHA256
	return r, nil
}
