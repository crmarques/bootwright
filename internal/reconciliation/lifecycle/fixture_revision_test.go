package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// fixtureRevision gives a symbolic fixture revision the content-address shape
// every operation record and invocation receipt requires.
func fixtureRevision(name string) string {
	if reconciliation.ValidInputRevision(name) {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return "rev-" + hex.EncodeToString(sum[:])
}
