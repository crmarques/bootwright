package call

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// OwnerLabelName is the label that shows whose object of a cluster it is (ADDONS-32).
const OwnerLabelName = "bootwright.io/owner"

var (
	labelValue = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,61}[A-Za-z0-9])?$`)
	notInLabel = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// OwnerLabel gives an owner mark as the value of that label. One that is no valid label gets its first characters and a
// digest. `kube.owner` of the runtime gives the same.
func OwnerLabel(mark string) string {
	if labelValue.MatchString(mark) {
		return mark
	}
	start := notInLabel.ReplaceAllString(mark, "-")
	digest := sha256.Sum256([]byte(mark))
	return strings.TrimLeft(start[:min(len(start), 46)]+"-"+hex.EncodeToString(digest[:8]), "-._")
}
