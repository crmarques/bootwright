// Package bootwright holds the data files that are part of the program.
package bootwright

import "embed"

// Files holds the definitions, the extensions, the add-ons, the Python runtime, and the specs for `explain`.
//
//go:embed all:apis all:extensions all:addons all:runtime all:specs
var Files embed.FS
