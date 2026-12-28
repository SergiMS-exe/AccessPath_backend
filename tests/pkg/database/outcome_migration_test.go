package database_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"accesspath/db"
	"accesspath/pkg/database"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Requiere TEST_ADMIN_DATABASE_URL (base "postgres" de un servidor desechable;
// el test crea y borra su propia base).
func tempDB(t *testing.T) (url string, conn *pgx.Conn) {
	t.Helper()
	admin := os.Getenv("TEST_ADMIN_DATABASE_URL")
	if admin == "" {
		t.Skip("TEST_ADMIN_DATABASE_URL no definida")
	}
	ctx := context.Background()
	a, err := pgx.Connect(ctx, admin)
	require.NoError(t, err)
	name := fmt.Sprintf("ap_mig_%d", time.Now().UnixNano())
	_, err = a.Exec(ctx, "CREATE DATABASE "+name)
	require.NoError(t, err)
	cfg := a.Config().Copy()
	cfg.Database = name
	c, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = c.Close(ctx)
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = a.Close(ctx)
	})
	// Reconstruye la URL con la base nueva.
	url = strings.TrimSuffix(admin, "?sslmode=disable")
	idx := strings.LastIndex(url, "/")
	url = url[:idx+1] + name + "?sslmode=disable"
	return url, c
}

// subFS devuelve solo las migraciones con version <= max.
func subFS(t *testing.T, max int) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	entries, err := fs.ReadDir(db.FS, "migrations")
	require.NoError(t, err)
	for _, e := range entries {
		var v int
		_, _ = fmt.Sscanf(e.Name(), "%d_", &v)
		if v > max {
			continue
		}
		b, err := fs.ReadFile(db.FS, "migrations/"+e.Name())
		require.NoError(t, err)
		m["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	return m
}

// oldSeed es dml.sql sin el bloque de outcome (el que existia antes de la 000020).
func oldSeed(t *testing.T) string {
	b, err := fs.ReadFile(db.FS, "dml.sql")
	require.NoError(t, err)
	s := string(b)
	i := strings.Index(s, "-- Resultado explicito de cada opcion")
	require.Greater(t, i, 0)
	return s[:i]
}

func TestMigration_OutcomeBackfillsExistingContributionsAndCache(t *testing.T) {
	url, c := tempDB(t)
	ctx := context.Background()

	// Estado "antiguo": migraciones hasta la 7 + seed anterior.
	require.NoError(t, database.MigrateUp(ctx, url, subFS(t, 7), "migrations"))
	_, err := c.Exec(ctx, oldSeed(t))
	require.NoError(t, err)

	var uid, pid, sid int64
	require.NoError(t, c.QueryRow(ctx, `INSERT INTO accesspath."user"(username,email,password_hash) VALUES ('a','a@e.com','x') RETURNING id`).Scan(&uid))
	require.NoError(t, c.QueryRow(ctx, `INSERT INTO accesspath.place(name,latitude,longitude,created_by,moderation_status,published) VALUES ('P',43,-5,$1,'verified',true) RETURNING id`, uid).Scan(&pid))
	require.NoError(t, c.QueryRow(ctx, `INSERT INTO accesspath.submission(user_id,place_id) VALUES ($1,$2) RETURNING id`, uid, pid).Scan(&sid))

	add := func(key, label string) {
		var crit, opt int64
		var ex *bool
		var q *int16
		require.NoError(t, c.QueryRow(ctx, `SELECT c.id,o.id,o.exists_value,o.quality_value FROM accesspath.answer_option o
			JOIN accesspath.criterion c ON c.id=o.criterion_id WHERE c.key=$1 AND o.label=$2`, key, label).Scan(&crit, &opt, &ex, &q))
		_, err := c.Exec(ctx, `INSERT INTO accesspath.contribution(submission_id,user_id,place_id,criterion_id,answer_option_id,exists_flag,quality)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, sid, uid, pid, crit, opt, ex, q)
		require.NoError(t, err)
	}
	add("movilidad_interior.desnivel", "Todo a un mismo nivel") // exists=false -> favorable
	add("aseos.existe", "Sí, hay aseo adaptado")                // exists=true, calidad NULL -> favorable
	add("acceso.entrada", "Tiene un escalón")                   // exists=false -> desfavorable
	add("acceso.puerta", "Pasa justa")                          // calidad 2 -> parcial
	add("ceguera.perro_guia", "No lo sé")                       // sin_dato
	// Cache antigua (sin recuentos por resultado).
	_, err = c.Exec(ctx, `INSERT INTO accesspath.place_criterion_cache(place_id,criterion_id,n_yes,n_no)
		SELECT $1, criterion_id, CASE WHEN exists_flag THEN 1 ELSE 0 END, CASE WHEN exists_flag IS FALSE THEN 1 ELSE 0 END
		FROM accesspath.contribution WHERE place_id=$1`, pid)
	require.NoError(t, err)

	// Se aplica la 000020 sobre la base con datos y se vuelve a sembrar (idempotente).
	require.NoError(t, database.MigrateUp(ctx, url, db.FS, "migrations"))
	require.NoError(t, database.Seed(ctx, url, db.FS, "dml.sql"))
	require.NoError(t, database.Seed(ctx, url, db.FS, "dml.sql"))

	got := map[string]string{}
	rows, err := c.Query(ctx, `SELECT cr.key, c.outcome FROM accesspath.contribution c JOIN accesspath.criterion cr ON cr.id=c.criterion_id`)
	require.NoError(t, err)
	for rows.Next() {
		var k, o string
		require.NoError(t, rows.Scan(&k, &o))
		got[k] = o
	}
	rows.Close()
	assert.Equal(t, map[string]string{
		"movilidad_interior.desnivel": "favorable",
		"aseos.existe":                "favorable",
		"acceso.entrada":              "desfavorable",
		"acceso.puerta":               "parcial",
		"ceguera.perro_guia":          "sin_dato",
	}, got)

	var fav, par, des int
	require.NoError(t, c.QueryRow(ctx, `SELECT COALESCE(SUM(n_favorable),0),COALESCE(SUM(n_parcial),0),COALESCE(SUM(n_desfavorable),0)
		FROM accesspath.place_criterion_cache WHERE place_id=$1`, pid).Scan(&fav, &par, &des))
	assert.Equal(t, []int{2, 1, 1}, []int{fav, par, des}, "la cache se recalcula con la migracion")

	// n_yes / n_no conservan su significado.
	var yes, no int
	require.NoError(t, c.QueryRow(ctx, `SELECT SUM(n_yes),SUM(n_no) FROM accesspath.place_criterion_cache WHERE place_id=$1`, pid).Scan(&yes, &no))
	assert.Equal(t, []int{2, 2}, []int{yes, no})

	// Bajar y volver a subir funciona.
	require.NoError(t, database.MigrateDown(ctx, url, db.FS, "migrations", 1))
	require.NoError(t, database.MigrateUp(ctx, url, db.FS, "migrations"))
}

// Tabla esperada del resultado de CADA opcion del catalogo, en orden de sort_order.
var expectedOutcomes = map[string][]string{
	"acceso.entrada":                  {"favorable", "favorable", "parcial", "desfavorable", "sin_dato"},
	"acceso.puerta":                   {"favorable", "parcial", "desfavorable", "sin_dato"},
	"acceso.aparcamiento":             {"favorable", "desfavorable", "sin_dato"},
	"aseos.existe":                    {"favorable", "desfavorable", "sin_dato"},
	"aseos.disponible":                {"favorable", "desfavorable", "sin_dato"},
	"aseos.espacio_giro":              {"favorable", "parcial", "desfavorable", "sin_dato"},
	"aseos.barras":                    {"favorable", "desfavorable", "sin_dato"},
	"sensorial_env.ruido":             {"favorable", "parcial", "desfavorable", "sin_dato"},
	"sensorial_env.luz":               {"favorable", "parcial", "desfavorable", "sin_dato"},
	"sensorial_env.espacio_tranquilo": {"favorable", "desfavorable", "sin_dato"},
	"sensorial_env.aglomeracion":      {"favorable", "parcial", "sin_dato"},
	"personal.ayuda":                  {"favorable", "parcial", "desfavorable", "sin_dato"},
	"personal.formado":                {"favorable", "parcial", "sin_dato"},
	"ceguera.perro_guia":              {"favorable", "desfavorable", "sin_dato"},
	"ceguera.pavimento_tactil":        {"favorable", "desfavorable", "sin_dato"},
	"auditiva.bucle":                  {"favorable", "desfavorable", "sin_dato"},
	"auditiva.avisos_visuales":        {"favorable", "desfavorable", "sin_dato"},
	"movilidad_interior.circulacion":  {"favorable", "parcial", "desfavorable", "sin_dato"},
	"movilidad_interior.desnivel":     {"favorable", "parcial", "desfavorable", "sin_dato"},
	"movilidad_interior.ascensor":     {"favorable", "parcial", "desfavorable", "sin_dato"},
}

func TestSeed_EveryCatalogOptionHasExpectedOutcome(t *testing.T) {
	url, c := tempDB(t)
	ctx := context.Background()
	require.NoError(t, database.MigrateUp(ctx, url, db.FS, "migrations"))
	require.NoError(t, database.Seed(ctx, url, db.FS, "dml.sql"))

	got := map[string][]string{}
	rows, err := c.Query(ctx, `SELECT cr.key, o.outcome FROM accesspath.answer_option o JOIN accesspath.criterion cr ON cr.id=o.criterion_id
		ORDER BY cr.key, o.sort_order, o.id`)
	require.NoError(t, err)
	for rows.Next() {
		var k, o string
		require.NoError(t, rows.Scan(&k, &o))
		got[k] = append(got[k], o)
	}
	rows.Close()
	assert.Equal(t, expectedOutcomes, got, "tabla de resultados por opcion del catalogo")

	// Ningun criterio puede quedar sin ninguna opcion favorable alcanzable.
	for k, outs := range got {
		assert.Contains(t, outs, "favorable", k)
	}
}
