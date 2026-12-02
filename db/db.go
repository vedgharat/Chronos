// Package db contains the application database migrations.
package db

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS
