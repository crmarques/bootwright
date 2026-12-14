package renderer

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
)

// Digest disregards document order only. Keep array order, namespace,
// defaults and every value that could affect admission or reconciliation.
func Digest(objects []map[string]any) (string, error) {
	if len(objects) == 0 {
		return "", invalidRender
	}
	sums := make([]string, 0, len(objects))
	for _, obj := range objects {
		data, err := json.Marshal(obj)
		if err != nil {
			return "", invalidRender
		}
		sums = append(sums, fmt.Sprintf("%x", sha256.Sum256(data)))
	}
	slices.Sort(sums)
	data, err := json.Marshal(sums)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
