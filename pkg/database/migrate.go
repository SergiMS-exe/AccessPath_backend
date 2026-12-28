package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // driver pgx
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
)

// Sondas para reconocer el nivel de esquema de bases creadas antes de existir
// la tabla schema_migrations (p. ej. con docker-entrypoint-initdb.d). La
// version detectada es la mayor N cuya sonda existe.
var legacyProbes = []string{
	`accesspath."user"`,               // 1
	`geo.place_catalog`,               // 2
	`geo.idx_catalog_name_gist`,       // 3 (puede haberse reemplazado en la 4)
	`accesspath.normalize_text(text)`, // 4 (funcion)
	`accesspath.saved_place`,          // 5
}

// migrateURL convierte una URL postgres:// en la URL pgx5:// que usa
// golang-migrate, fijando search_path=public para que schema_migrations viva
// siempre en el mismo sitio (las migraciones fijan su propio search_path).
func migrateURL(databaseURL string) (string, error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return "", fmt.Errorf("database url: %w", err)
	}
	switch u.Scheme {
	case "postgres", "postgresql", "pgx5":
		u.Scheme = "pgx5"
	default:
		return "", fmt.Errorf("database url: esquema no soportado %q", u.Scheme)
	}
	q := u.Query()
	q.Set("search_path", "public")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func newMigrator(databaseURL string, fsys fs.FS, dir string) (*migrate.Migrate, error) {
	src, err := iofs.New(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("migrate source: %w", err)
	}
	mu, err := migrateURL(databaseURL)
	if err != nil {
		return nil, err
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, mu)
	if err != nil {
		return nil, fmt.Errorf("migrate init: %w", err)
	}
	return m, nil
}

// reconcile (llamar antes de newMigrator) deja schema_migrations en public con
// la version correcta para bases existentes: mueve la tabla si estaba en el esquema accesspath y, si no
// existe, detecta el nivel por sondas y fuerza esa version.
func reconcile(ctx context.Context, databaseURL string) error {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("migrate reconcile connect: %w", err)
	}
	defer conn.Close(ctx) //nolint:errcheck

	var inPublic, inApp bool
	if err := conn.QueryRow(ctx,
		`SELECT to_regclass('public.schema_migrations') IS NOT NULL,
		        to_regclass('accesspath.schema_migrations') IS NOT NULL`).Scan(&inPublic, &inApp); err != nil {
		return err
	}
	if inPublic {
		return nil
	}
	if inApp {
		slog.Info("migrate: moviendo schema_migrations a public")
		_, err := conn.Exec(ctx, `ALTER TABLE accesspath.schema_migrations SET SCHEMA public`)
		return err
	}

	// Se toma la mayor version cuya sonda existe: cada migracion implica las
	// anteriores (y la 3 deja indices que la 4 reemplaza, por eso no se exige
	// que su sonda siga presente).
	level := 0
	for i := len(legacyProbes) - 1; i >= 0; i-- {
		probe := legacyProbes[i]
		var ok bool
		q := `SELECT to_regclass($1) IS NOT NULL`
		if strings.HasSuffix(probe, "(text)") {
			q = `SELECT to_regprocedure($1) IS NOT NULL`
		}
		if err := conn.QueryRow(ctx, q, probe).Scan(&ok); err != nil {
			return err
		}
		if ok {
			level = i + 1
			break
		}
	}
	if level == 0 {
		return nil // base vacia: se aplica todo desde 1
	}
	slog.Info("migrate: base existente sin schema_migrations", slog.Int("version_detectada", level))
	// Se escribe la tabla a mano: golang-migrate la crea al abrir el driver, asi
	// que esto debe ocurrir ANTES de crear el migrador.
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.schema_migrations
		(version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)`); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, `INSERT INTO public.schema_migrations (version, dirty) VALUES ($1, false)`, level)
	return err
}

// MigrateUp aplica las migraciones pendientes embebidas (o de cualquier fs.FS)
// y es idempotente. Sirve igual en bases nuevas, existentes sin control de
// versiones y ya migradas.
func MigrateUp(ctx context.Context, databaseURL string, fsys fs.FS, dir string) error {
	if err := reconcile(ctx, databaseURL); err != nil {
		return err
	}
	m, err := newMigrator(databaseURL, fsys, dir)
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate up: %w", err)
	}
	version, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return fmt.Errorf("migrate version: %w", err)
	}
	slog.Info("migrate up", slog.Uint64("version", uint64(version)), slog.Bool("dirty", dirty))
	return nil
}

// MigrateDown revierte `steps` migraciones.
func MigrateDown(ctx context.Context, databaseURL string, fsys fs.FS, dir string, steps int) error {
	if err := reconcile(ctx, databaseURL); err != nil {
		return err
	}
	m, err := newMigrator(databaseURL, fsys, dir)
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.Steps(-steps); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate down: %w", err)
	}
	return nil
}

// MigrateVersion devuelve la version actual y si esta "dirty".
func MigrateVersion(ctx context.Context, databaseURL string, fsys fs.FS, dir string) (uint, bool, error) {
	if err := reconcile(ctx, databaseURL); err != nil {
		return 0, false, err
	}
	m, err := newMigrator(databaseURL, fsys, dir)
	if err != nil {
		return 0, false, err
	}
	defer m.Close()
	v, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	return v, dirty, err
}

// Seed ejecuta el SQL idempotente del catalogo de preguntas.
func Seed(ctx context.Context, databaseURL string, fsys fs.FS, file string) error {
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return fmt.Errorf("seed read: %w", err)
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("seed connect: %w", err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	// Un bloqueo asesor evita carreras entre instancias que arrancan a la vez.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(727274)`); err != nil {
		return err
	}
	defer conn.Exec(ctx, `SELECT pg_advisory_unlock(727274)`) //nolint:errcheck
	if _, err := conn.Exec(ctx, string(b)); err != nil {
		return fmt.Errorf("seed exec: %w", err)
	}
	return nil
}
