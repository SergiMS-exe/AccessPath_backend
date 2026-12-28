package catalog_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"accesspath/pkg/catalog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Requiere TEST_DATABASE_URL con las migraciones aplicadas.
func TestPostgresProvider_SearchWithCategoriesFiltersBeforeLimit(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL no definida")
	}
	pool, err := pgxpool.New(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	tag := fmt.Sprintf("zzcat%d", time.Now().UnixNano())

	insert := func(id, name, category string, confidence float64) {
		_, err := pool.Exec(ctx,
			`INSERT INTO geo.place_catalog (id, source, name, latitude, longitude, category, confidence, operating_status)
			 VALUES ($1, 'overture', $2, 43.4, -5.8, $3, $4, 'open')`,
			id, name, category, confidence)
		require.NoError(t, err)
	}
	insert(tag+"-bar", tag+" Bar", "bar", 0.99)
	insert(tag+"-cafe", tag+" Cafe", "coffee_shop", 0.10)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM geo.place_catalog WHERE id LIKE $1`, tag+"-%")
	})

	provider := catalog.NewPostgresProvider(pool, catalog.SourceOverture)
	categorySearcher, ok := provider.(catalog.CategorySearcher)
	require.True(t, ok, "el proveedor PostgreSQL implementa CategorySearcher")

	all, err := provider.Search(ctx, tag, 10)
	require.NoError(t, err)
	require.Len(t, all, 2)

	filtered, err := categorySearcher.SearchWithCategories(ctx, tag, 1, []string{"cafe"})
	require.NoError(t, err)
	require.Len(t, filtered, 1, "la categoria se filtra antes del LIMIT")
	assert.Equal(t, tag+"-cafe", filtered[0].ExternalID)

	none, err := categorySearcher.SearchWithCategories(ctx, tag, 10, []string{"hotel"})
	require.NoError(t, err)
	assert.Empty(t, none)
}
