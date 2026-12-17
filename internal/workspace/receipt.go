package workspace

import "strings"

// PublicationReceiptName is the name of a GitBranch or GitStage receipt. The
// project URL never contains a "#", so the first one separates the branch.
func PublicationReceiptName(url, branch string) string { return url + "#" + branch }

// SplitPublicationReceiptName returns the project URL and the branch.
func SplitPublicationReceiptName(name string) (url, branch string, ok bool) {
	return strings.Cut(name, "#")
}
