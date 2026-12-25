// Package migrations embeds the versioned SQL migrations into the binary so a
// deployed server never depends on files being present on disk.
package migrations

import "embed"

// FS holds the golang-migrate formatted up/down files.
//
//go:embed *.sql
var FS embed.FS
