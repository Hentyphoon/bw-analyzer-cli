// Package migrations embeds the SQL migrations, so the bwa binary carries
// its schema with it. It lives beside the .sql files because go:embed can
// only reach files in its own directory or below.
//
// Files are named NNNN_description.sql and applied in name order by
// internal/store. They are up-only: never edit a file that has shipped,
// add a new one instead.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
