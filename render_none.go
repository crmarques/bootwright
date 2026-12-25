//go:build !render

package bootwright

import "embed"

// Render is empty in a build without the tag `render`, for example that of the tests.
var Render embed.FS
