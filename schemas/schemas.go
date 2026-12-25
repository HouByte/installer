// Package schemas embeds the machine-readable contracts shipped with the installer.
package schemas

import "embed"

// FS contains the product, release, and update-feed JSON Schemas.
//
//go:embed *.json
var FS embed.FS
