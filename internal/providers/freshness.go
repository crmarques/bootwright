package providers

import (
	"time"

	"github.com/crmarques/bootwright/internal/protected"
)

// Reviewed evidence lasts at most reviewWindow. A root inspection and a
// cluster clearance keep their own 30-minute limit.
const (
	reviewWindow     = 15 * time.Minute
	inspectionWindow = 30 * time.Minute
)

// current reports whether now lies in [checked, expires).
func current(checked, expires, now time.Time) bool {
	return !now.Before(checked) && now.Before(expires)
}

func freshWithin(checked, expires, now time.Time, window time.Duration) bool {
	return current(checked, expires, now) && expires.Sub(checked) <= window
}

func fresh(checked, expires, now time.Time) bool {
	return freshWithin(checked, expires, now, reviewWindow)
}

func admitted(k protected.Kind, owner, name string, out any, subject func() bool) bool {
	_, err := k.Admit(k.Path(owner, name), owner, time.Now(), out, subject)
	return err == nil
}
