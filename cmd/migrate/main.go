// Command migrate aplica o revierte las migraciones embebidas con el mismo
// codigo que usa la API al arrancar.
//
//	go run ./cmd/migrate up
//	go run ./cmd/migrate down [N]
//	go run ./cmd/migrate version
//	go run ./cmd/migrate seed
package main

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"accesspath/db"
	"accesspath/internal/config"
	"accesspath/pkg/database"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "uso: migrate up|down [N]|version|seed")
		os.Exit(2)
	}
	cfg := config.Load()
	ctx := context.Background()
	var err error
	switch os.Args[1] {
	case "up":
		err = database.MigrateUp(ctx, cfg.DatabaseURL, db.FS, "migrations")
	case "down":
		n := 1
		if len(os.Args) > 2 {
			if n, err = strconv.Atoi(os.Args[2]); err != nil || n < 1 {
				fmt.Fprintln(os.Stderr, "N invalido")
				os.Exit(2)
			}
		}
		err = database.MigrateDown(ctx, cfg.DatabaseURL, db.FS, "migrations", n)
	case "version":
		var v uint
		var dirty bool
		if v, dirty, err = database.MigrateVersion(ctx, cfg.DatabaseURL, db.FS, "migrations"); err == nil {
			fmt.Printf("version=%d dirty=%v\n", v, dirty)
		}
	case "seed":
		err = database.Seed(ctx, cfg.DatabaseURL, db.FS, "dml.sql")
	default:
		fmt.Fprintln(os.Stderr, "comando desconocido")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
