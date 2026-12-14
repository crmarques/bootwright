package providers

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/workspace"
)

// A controller review is local administrator evidence. Never restore it
// with the context or obtain it through the normal blueprint repository.
type ControllerReview struct {
	Owner      string    `json:"ownerId"`
	Point      string    `json:"pointId"`
	Activation string    `json:"activationId"`
	Controller string    `json:"controller"`
	Mode       string    `json:"mode"`
	Evidence   string    `json:"evidenceSHA256"`
	Checked    time.Time `json:"checked"`
	Expires    time.Time `json:"expires"`
}

func ControllerReviewFile(p *workspace.Point) string {
	return filepath.Join("/etc/bootwright/recoveries", p.Owner, p.ID+".controller.json")
}

func (r ControllerReview) valid(p *workspace.Point, host string, now time.Time) bool {
	evidence, err := hex.DecodeString(r.Evidence)
	return err == nil && len(evidence) == 32 && strings.ToLower(r.Evidence) == r.Evidence &&
		r.Owner == p.Owner && r.Point == p.ID && p.Activation != "" && r.Activation == p.Activation &&
		host != "" && r.Controller == host && (r.Mode == "fenced" || r.Mode == "isolated-rehearsal") &&
		!r.Checked.Before(p.Created) && !now.Before(r.Checked) && now.Before(r.Expires) && r.Expires.Sub(r.Checked) <= 15*time.Minute
}

func ReviewController(p *workspace.Point) (ControllerReview, error) {
	var r ControllerReview
	host, err := os.Hostname()
	path := ControllerReviewFile(p)
	if err != nil || protectedDocument(path, &r) != nil || !r.valid(p, host, time.Now()) {
		return ControllerReview{}, fmt.Errorf("state.recovery-incomplete: verify controller isolation for activation %s in %s", p.Activation, path)
	}
	return r, nil
}
