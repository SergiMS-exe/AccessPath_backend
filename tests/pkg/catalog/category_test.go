package catalog_test

import (
	"testing"

	"accesspath/pkg/catalog"

	"github.com/stretchr/testify/assert"
)

// Los mismos casos se comprueban contra accesspath.place_category en
// tests/pkg/database/place_category_test.go cuando hay Postgres de pruebas.
func TestPlaceCategory_Table(t *testing.T) {
	cases := []struct {
		raw, want string
	}{
		{"", "other"},
		{"   ", "other"},
		{"unknown_category", "other"},

		{"cafe", "cafe"},
		{"Coffee Shop", "cafe"},
		{"cafeteria", "cafe"},
		{"coffeehouse", "cafe"},
		{"tea_room", "cafe"},

		{"bar", "restaurant"},
		{"bar_and_grill", "restaurant"},
		{"wine_bar", "restaurant"},
		{"pub", "restaurant"},
		{"fast_food", "restaurant"},
		{"restaurante", "restaurant"},
		{"barber_shop", "shop"},
		{"public_library", "library"},

		{"hotel", "hotel"},
		{"guest_house", "hotel"},
		{"museum", "museum"},
		{"museo", "museum"},
		{"cinema", "theater"},
		{"movie_theater", "theater"},

		{"library", "library"},
		{"biblioteca", "library"},
		{"mall", "mall"},
		{"shopping_mall", "mall"},
		{"small_shop", "shop"},

		{"pharmacy", "pharmacy"},
		{"farmacia", "pharmacy"},
		{"hospital", "hospital"},
		{"medical_center", "hospital"},
		{"medical", "hospital"},
		{"medical_supply_store", "shop"},

		{"train_station", "transport"},
		{"training_center", "other"},
		{"bus_station", "transport"},
		{"business_center", "other"},
		{"metro_station", "transport"},
		{"metropolitan_area", "other"},
		{"parking", "transport"},
		{"parking_lot", "transport"},

		{"park", "park"},
		{"theme_park", "park"},
		{"parque", "park"},
		{"playground", "park"},
		{"parkway", "other"},

		{"bookstore", "shop"},
		{"clothing_store", "shop"},
		{"bakery", "shop"},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			assert.Equal(t, tc.want, catalog.PlaceCategory(tc.raw))
		})
	}
}

func TestMatchesCategory(t *testing.T) {
	assert.True(t, catalog.MatchesCategory("coffee_shop", []string{"cafe", "hotel"}))
	assert.True(t, catalog.MatchesCategory("coffee_shop", nil), "sin categorias no restringe")
	assert.False(t, catalog.MatchesCategory("bar", []string{"cafe"}))
}
