package desiredstate

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

type RevisionFileDigest struct {
	Path   string
	SHA256 string
}

func RevisionDigest(environment string, files []RevisionFileDigest) string {
	parts := make([]string, 0, len(files))
	for _, file := range files {
		parts = append(parts, file.Path+"\x00"+file.SHA256)
	}
	slices.Sort(parts)
	value := sha256.Sum256([]byte("bootwright.workspace.revision-v2\x00" + environment + "\x00\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(value[:])
}
