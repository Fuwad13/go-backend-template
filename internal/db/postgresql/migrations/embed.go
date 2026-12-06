// Package migrations embeds the Goose SQL migrations so the binary can run
// them without the source tree (see the `migrate` subcommand).
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
