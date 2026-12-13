package desiredstate

import "strconv"

func LimitMessage(resource string, ceiling int) string {
	return resource + " exceeds its inclusive ceiling of " + strconv.Itoa(ceiling)
}

// Git metadata is outside the blueprint tree. Directory names such as
// secrets, manifests, roles and vendor do not change YAML admission.
func SkippedDirectory(name string) bool { return name == ".git" }
