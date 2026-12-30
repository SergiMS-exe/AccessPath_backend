package repositories_test

import (
	"context"
	"os"
	"testing"
	"time"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/catalog"
	"accesspath/pkg/database"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apiPool abre la conexion como la API (umbrales de similitud y plazos).
func apiPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	testPool(t) // se omite sin TEST_DATABASE_URL
	pool, err := database.NewPostgresConnection(os.Getenv("TEST_DATABASE_URL"),
		database.PoolOptions{MaxConns: 4, StatementTimeout: 2 * time.Second})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func TestPool_CancelsQueriesOnServer(t *testing.T) {
	pool := apiPool(t)
	running := func() (n int) {
		require.NoError(t, pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM pg_stat_activity
			WHERE state = 'active' AND pid <> pg_backend_pid() AND query LIKE '%cancel_probe%'`).Scan(&n))
		return n
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := pool.Exec(ctx, `SELECT pg_sleep(1.5) /* cancel_probe */`)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "57014", pgErr.Code)
	assert.Eventually(t, func() bool { return running() == 0 }, 700*time.Millisecond, 20*time.Millisecond,
		"la consulta debe cancelarse tambien en PostgreSQL")

	_, err = pool.Exec(context.Background(), `SELECT pg_sleep(5)`)
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "57014", pgErr.Code, "statement_timeout")
}

// El sitio buscado debe salir aunque existan muchas mas coincidencias que el
// tope de candidatos del buscador.
func TestSearch_FindsExpectedPlaceAmongManyMatches(t *testing.T) {
	pool := apiPool(t)
	ctx := context.Background()
	uid := newUser(t, pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM geo.place_catalog WHERE source = 'test-search'`)
		_, _ = pool.Exec(ctx, `DELETE FROM accesspath.place WHERE created_by = $1`, uid)
	}
	t.Cleanup(clean)

	const noise = `SELECT 'Qafeteria Zrialto ' || md5(g::text) FROM generate_series(1, 1500) g`
	targets := []string{"Qafetería", "Qafetería Zrialto Bombón", "Xeactiva Lugones", "100% Qafé_Raro"}
	_, err := pool.Exec(ctx, `INSERT INTO geo.place_catalog(id, source, name, address, latitude, longitude)
		SELECT md5(n), 'test-search', n, 'Calle Zsan Francisco 12, Oviedo', 43, -5 FROM (`+noise+`) z(n)
		UNION ALL SELECT md5(n), 'test-search', n, 'Calle Otra 1', 43, -5 FROM unnest($1::text[]) n`, targets)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO accesspath.place(name, address, latitude, longitude, created_by, moderation_status)
		SELECT n, 'Calle Otra 1', 43, -5, $2, 'verified' FROM (`+noise+` UNION ALL SELECT unnest($1::text[])) z(n)`, targets, uid)
	require.NoError(t, err)

	provider := catalog.NewPostgresProvider(pool, "test-search")
	places := repositories.NewPlaceRepository(pool)
	for _, tc := range []struct{ name, query, want string }{
		{"nombre exacto entre muchos", "qafeteria", "Qafetería"},
		{"nombre completo sin tildes", "qafeteria zrialto bombon", "Qafetería Zrialto Bombón"},
		{"palabras en otro orden", "bombon zrialto qafeteria", "Qafetería Zrialto Bombón"},
		{"errata", "xeacteva", "Xeactiva Lugones"},
		{"comodines literales", "100% qafé_raro", "100% Qafé_Raro"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, err := provider.Search(ctx, tc.query, 10)
			require.NoError(t, err)
			require.NotEmpty(t, items)
			assert.Equal(t, tc.want, items[0].Name)

			local, err := places.SearchVerified(ctx, tc.query, 10, nil)
			require.NoError(t, err)
			require.NotEmpty(t, local)
			assert.Equal(t, tc.want, local[0].Name)
		})
	}

	t.Run("por direccion", func(t *testing.T) {
		items, err := provider.Search(ctx, "zsan francisco 12", 10)
		require.NoError(t, err)
		assert.Len(t, items, 10)
	})
	t.Run("sin coincidencias", func(t *testing.T) {
		items, err := provider.Search(ctx, "wwkkqqjj", 10)
		require.NoError(t, err)
		assert.Empty(t, items)
	})
	t.Run("la categoria se aplica a los candidatos", func(t *testing.T) {
		got, err := places.SearchVerified(ctx, "qafeteria", 10, &models.CriteriaFilter{Categories: []string{"museum"}})
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

func TestSubmissions_PagesCoverEverythingOnce(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	author := newUser(t, pool)
	var place int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO place(name, latitude, longitude, created_by, moderation_status)
		VALUES ('paginas', 43, -5, $1, 'verified') RETURNING id`, author).Scan(&place))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM submission WHERE place_id = $1`, place)
		_, _ = pool.Exec(ctx, `DELETE FROM place WHERE id = $1`, place)
	})
	// Misma fecha en todas: el desempate por id no debe repetir ni saltar filas.
	for i := range 7 {
		comment := "hola"
		if i == 3 {
			comment = "  " // vacia: no se lista ni se cuenta
		}
		_, err := pool.Exec(ctx, `INSERT INTO submission(user_id, place_id, comment, created_at)
			VALUES ($1, $2, $3, '2026-01-01')`, newUser(t, pool), place, comment)
		require.NoError(t, err)
	}

	repo := repositories.NewSubmissionRepository(pool)
	seen := map[int64]bool{}
	page := models.SubmissionPage{Limit: 4}
	for _, want := range []int{4, 2, 0} {
		got, err := repo.FindByPlace(ctx, place, 0, page)
		require.NoError(t, err)
		require.Len(t, got, want)
		for _, s := range got {
			assert.False(t, seen[s.ID], "repetida")
			seen[s.ID] = true
			page.BeforeID = s.ID
		}
	}
	n, err := repo.CountByPlace(ctx, place, 0)
	require.NoError(t, err)
	assert.Equal(t, 6, n)
	assert.Len(t, seen, n)
}
