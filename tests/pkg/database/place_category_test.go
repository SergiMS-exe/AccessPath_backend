package database_test

import (
	"context"
	"testing"

	"accesspath/db"
	"accesspath/pkg/catalog"
	"accesspath/pkg/database"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Compara la funcion SQL accesspath.place_category con la implementacion Go
// que usa el servicio como fallback y como filtro en memoria. Requiere
// TEST_ADMIN_DATABASE_URL (igual que el resto de tests de migraciones).
func TestPlaceCategory_SQLMatchesGo(t *testing.T) {
	url, c := tempDB(t)
	ctx := context.Background()
	require.NoError(t, database.MigrateUp(ctx, url, db.FS, "migrations"))

	cases := []string{
		"", "   ", "unknown_category",
		"cafe", "Coffee Shop", "cafeteria", "coffeehouse", "tea_room",
		"bar", "bar_and_grill", "wine_bar", "pub", "fast_food", "restaurante",
		"barber_shop", "public_library",
		"hotel", "guest_house", "museum", "museo", "cinema", "movie_theater",
		"library", "biblioteca", "mall", "shopping_mall", "small_shop",
		"pharmacy", "farmacia", "hospital", "medical_center", "medical",
		"medical_supply_store",
		"train_station", "training_center", "bus_station", "business_center",
		"metro_station", "metropolitan_area", "parking", "parking_lot",
		"park", "theme_park", "parque", "playground", "parkway",
		"bookstore", "clothing_store", "bakery",
	}
	for _, raw := range cases {
		var got string
		require.NoError(t, c.QueryRow(ctx, `SELECT accesspath.place_category($1)`, raw).Scan(&got))
		assert.Equal(t, catalog.PlaceCategory(raw), got, "raw=%q", raw)
	}

	var nullGot string
	require.NoError(t, c.QueryRow(ctx, `SELECT accesspath.place_category(NULL)`).Scan(&nullGot))
	assert.Equal(t, "other", nullGot)
}
