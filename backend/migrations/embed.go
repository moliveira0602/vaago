// Package migrations embute os ficheiros SQL para serem aplicados pelo comando cmd/migrate.
package migrations

import "embed"

//go:embed *.up.sql
var Files embed.FS
