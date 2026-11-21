// Package dbfiles embeds the SQL migrations (goose) so the binary migrates itself at start.
package dbfiles

import "embed"

// Migrations holds db/migrations/*.sql.
//
//go:embed migrations/*.sql
var Migrations embed.FS
