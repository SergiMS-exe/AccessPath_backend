// Package db embebe las migraciones y el seed idempotente en el binario, de
// modo que el mismo mecanismo funciona en bases nuevas y existentes.
package db

import "embed"

// FS contiene migrations/*.sql y dml.sql.
//
//go:embed migrations/*.sql dml.sql
var FS embed.FS
