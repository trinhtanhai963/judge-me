// Package sqlfiles embeds the SQL migrations so a built binary carries its own
// schema history. The embed lives here rather than in cmd/migrate because
// //go:embed cannot reach outside its own package directory.
package sqlfiles

import "embed"

//go:embed all:migrations
var Migrations embed.FS
