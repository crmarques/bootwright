package packages

import (
	_ "embed"
	"strings"
)

//go:embed registry.digest
var registryDigest string

func RegistryDigest() string { return strings.TrimSpace(registryDigest) }
