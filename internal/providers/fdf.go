package providers

import "strings"

const (
	fdfRegistry        = "icr.io/"
	fdfCatalogPrefix   = fdfRegistry + "cpopen/isf-data-foundation-catalog@sha256:"
	fdfOperatorCSVName = "odf-operator.v"
)

func fdfCatalogImage(image string) bool { return strings.HasPrefix(image, fdfCatalogPrefix) }

func fdfRegistryImage(image string) bool { return strings.HasPrefix(image, fdfRegistry) }
