package repositories_test

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/middleware"
	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func filterThresholds() *config.AccessibilityThresholds {
	return &config.AccessibilityThresholds{
		ConfidenceMin: 1, ConsensoSi: 0.6, ConsensoNo: 0.4, CalBuena: 4, CalRegular: 2.5,
		UmbralFavorable: 0.6, UmbralDesfavorable: 0.6, ConfirmedMinDefined: 2, ConfirmedMaxAgeDays: 365,
	}
}

func baseFilter(groups ...[]string) *models.CriteriaFilter {
	return &models.CriteriaFilter{Groups: groups, FavorablePct: 60, DesfavorablePct: 60, MinDefined: 2, MaxAgeDays: 365}
}

type fixture struct {
	pool *pgxpool.Pool
	repo repositories.PlaceRepository
	uid  int64
	tag  string
}

func newFixture(t *testing.T) *fixture {
	pool := testPool(t)
	f := &fixture{pool: pool, repo: repositories.NewPlaceRepository(pool), tag: fmt.Sprintf("flt%d", time.Now().UnixNano())}
	f.uid = newUser(t, pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM place WHERE name LIKE $1`, f.tag+"%")
	})
	return f
}

func (f *fixture) criterion(t *testing.T, key string) int64 {
	var id int64
	require.NoError(t, f.pool.QueryRow(context.Background(), `SELECT id FROM criterion WHERE key=$1`, key).Scan(&id))
	return id
}

// place crea un lugar verificado/publicado en una zona aislada (lat/lng unicos).
func (f *fixture) place(t *testing.T, name, category string, lat float64) int64 {
	var id int64
	require.NoError(t, f.pool.QueryRow(context.Background(),
		`INSERT INTO place(name,latitude,longitude,created_by,moderation_status,published,category)
		 VALUES ($1,$2,-5.5,$3,'verified',true,$4) RETURNING id`, f.tag+"-"+name, lat, f.uid, category).Scan(&id))
	return id
}

func (f *fixture) cache(t *testing.T, placeID, criterionID int64, fav, par, des int, last time.Time) {
	_, err := f.pool.Exec(context.Background(),
		`INSERT INTO place_criterion_cache(place_id,criterion_id,n_favorable,n_parcial,n_desfavorable,last_contribution_at)
		 VALUES ($1,$2,$3,$4,$5,$6)`, placeID, criterionID, fav, par, des, last)
	require.NoError(t, err)
}

func names(places []models.Place, tag string) map[string]bool {
	out := map[string]bool{}
	for _, p := range places {
		out[p.Name[len(tag)+1:]] = true
	}
	return out
}

// El filtro SQL y el estado calculado en Go (DeriveCriterion) NUNCA divergen.
func TestFilters_SQLMatchesGoStateForEveryCountCombination(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	crit := f.criterion(t, "acceso.entrada")
	acc := services.NewAccessibilityService(filterThresholds())
	now := time.Now()

	expectGreen, expectGreenOrYellow := map[string]bool{}, map[string]bool{}
	i := 0
	for fav := 0; fav <= 4; fav++ {
		for par := 0; par <= 4; par++ {
			for des := 0; des <= 4; des++ {
				name := fmt.Sprintf("c-%d-%d-%d", fav, par, des)
				pid := f.place(t, name, "other", 40.0+float64(i)*0.0001)
				i++
				f.cache(t, pid, crit, fav, par, des, now)
				state := acc.DeriveCriterion(models.CriterionAggRow{CriterionID: crit, NFavorable: fav, NParcial: par, NDesfavorable: des}).State
				if state == models.StateGreen {
					expectGreen[name] = true
				}
				if state == models.StateGreen || state == models.StateYellow {
					expectGreenOrYellow[name] = true
				}
			}
		}
	}
	bounds := func(fl *models.CriteriaFilter) map[string]bool {
		got, err := f.repo.FindByBounds(ctx, models.BoundsFilter{MinLat: 39.9, MaxLat: 40.1, MinLng: -6, MaxLng: -5, Limit: 500, Criteria: fl})
		require.NoError(t, err)
		return names(got, f.tag)
	}
	assert.Equal(t, expectGreen, bounds(baseFilter([]string{"acceso.entrada"})), "solo verde")
	partial := baseFilter([]string{"acceso.entrada"})
	partial.IncludePartial = true
	assert.Equal(t, expectGreenOrYellow, bounds(partial), "verde o amarillo con 'incluir parciales'")
	assert.NotContains(t, bounds(baseFilter([]string{"acceso.entrada"})), "c-0-0-0", "sin datos nunca cumple")
}

func TestFilters_AndOrCategoryConfirmedAndNoData(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entrada, aseo := f.criterion(t, "acceso.entrada"), f.criterion(t, "aseos.existe")
	asc, des := f.criterion(t, "movilidad_interior.ascensor"), f.criterion(t, "movilidad_interior.desnivel")
	now, old := time.Now(), time.Now().AddDate(-2, 0, 0)

	both := f.place(t, "ambos", "cafe", 41.0)
	f.cache(t, both, entrada, 3, 0, 0, now)
	f.cache(t, both, aseo, 3, 0, 0, now)
	onlyEntrada := f.place(t, "solo-entrada", "cafe", 41.001)
	f.cache(t, onlyEntrada, entrada, 3, 0, 0, now)
	viaLift := f.place(t, "ascensor", "hotel", 41.002)
	f.cache(t, viaLift, asc, 2, 0, 0, now)
	viaLevel := f.place(t, "sin-desnivel", "hotel", 41.003)
	f.cache(t, viaLevel, des, 2, 0, 0, now)
	bad := f.place(t, "malo", "hotel", 41.004)
	f.cache(t, bad, asc, 0, 0, 3, now)
	f.cache(t, bad, des, 0, 0, 3, now)
	stale := f.place(t, "antiguo", "park", 41.005)
	f.cache(t, stale, entrada, 5, 0, 0, old)
	single := f.place(t, "una-respuesta", "park", 41.006)
	f.cache(t, single, entrada, 1, 0, 0, now)
	_ = f.place(t, "sin-datos", "park", 41.007)

	bounds := func(fl *models.CriteriaFilter) map[string]bool {
		got, err := f.repo.FindByBounds(ctx, models.BoundsFilter{MinLat: 40.99, MaxLat: 41.01, MinLng: -6, MaxLng: -5, Limit: 100, Criteria: fl})
		require.NoError(t, err)
		return names(got, f.tag)
	}

	// Varios filtros se combinan con Y.
	assert.Equal(t, map[string]bool{"ambos": true}, bounds(baseFilter([]string{"acceso.entrada"}, []string{"aseos.existe"})))

	// Grupo O: ascensor O sin desniveles (verde).
	assert.Equal(t, map[string]bool{"ascensor": true, "sin-desnivel": true},
		bounds(baseFilter([]string{"movilidad_interior.ascensor", "movilidad_interior.desnivel"})))

	// Categoria + criterio.
	fl := baseFilter([]string{"acceso.entrada"})
	fl.Categories = []string{"cafe"}
	assert.Equal(t, map[string]bool{"ambos": true, "solo-entrada": true}, bounds(fl))
	assert.Equal(t, map[string]bool{"ascensor": true, "sin-desnivel": true, "malo": true},
		bounds(&models.CriteriaFilter{Categories: []string{"hotel"}}), "categoria sola, sin criterios")

	// Solo datos confirmados: >= 2 respuestas definidas y ultima < 12 meses.
	conf := baseFilter([]string{"acceso.entrada"})
	conf.ConfirmedOnly = true
	got := bounds(conf)
	assert.True(t, got["ambos"] && got["solo-entrada"])
	assert.False(t, got["antiguo"], "dato de hace 2 anos no esta confirmado")
	assert.False(t, got["una-respuesta"], "una sola respuesta no esta confirmada")
	// Sin "solo confirmados" si cumplen.
	got = bounds(baseFilter([]string{"acceso.entrada"}))
	assert.True(t, got["antiguo"] && got["una-respuesta"])
}

func TestFilters_TotalLimitOffsetAreCorrectAfterFiltering(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entrada := f.criterion(t, "acceso.entrada")
	now := time.Now()
	for i := 0; i < 7; i++ {
		pid := f.place(t, fmt.Sprintf("pag-%02d", i), "shop", 42.0+float64(i)*0.001)
		f.cache(t, pid, entrada, 3, 0, 0, now)
	}
	for i := 0; i < 5; i++ { // ruido que NO cumple, creado despues (mas recientes)
		pid := f.place(t, fmt.Sprintf("pag-no-%02d", i), "shop", 42.1+float64(i)*0.001)
		f.cache(t, pid, entrada, 0, 0, 3, now)
	}
	flt := baseFilter([]string{"acceso.entrada"})
	flt.Categories = []string{"shop"}

	seen := map[string]bool{}
	for offset := 0; offset < 9; offset += 3 {
		places, total, err := f.repo.FindAll(ctx, models.PlaceFilters{Search: f.tag, Limit: 3, Offset: offset, Criteria: flt})
		require.NoError(t, err)
		assert.Equal(t, 7, total, "total cuenta solo los que cumplen")
		for _, p := range places {
			assert.False(t, seen[p.Name], "sin duplicados entre paginas")
			seen[p.Name] = true
			assert.NotContains(t, p.Name, "pag-no")
		}
		if offset == 6 {
			assert.Len(t, places, 1, "la ultima pagina trae el resto")
		}
	}
	assert.Len(t, seen, 7)

	// Cercanos aplica el mismo filtro antes de paginar.
	near, err := f.repo.FindNearby(ctx, models.NearbyFilter{Lat: 42.0, Lng: -5.5, Radius: 100, Limit: 4, Offset: 0, Criteria: flt})
	require.NoError(t, err)
	assert.Len(t, near, 4)
	for _, p := range near {
		assert.NotContains(t, p.Name, "pag-no")
	}
	near2, err := f.repo.FindNearby(ctx, models.NearbyFilter{Lat: 42.0, Lng: -5.5, Radius: 100, Limit: 4, Offset: 4, Criteria: flt})
	require.NoError(t, err)
	assert.Len(t, near2, 3)
}

func TestFilters_ParametersAreNotInjectable(t *testing.T) {
	f := newFixture(t)
	evil := baseFilter([]string{"x'); DROP TABLE place;--"})
	evil.Categories = []string{"cafe'; DELETE FROM place;--"}
	_, err := f.repo.FindByBounds(context.Background(), models.BoundsFilter{MinLat: 0, MaxLat: 1, MinLng: 0, MaxLng: 1, Limit: 5, Criteria: evil})
	assert.NoError(t, err, "va parametrizado: no rompe la consulta ni ejecuta nada")
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM place`).Scan(&n))
}

func TestFilters_ServiceRejectsUnknownKeysAndCategories(t *testing.T) {
	f := newFixture(t)
	r := repositories.New(f.pool)
	svc := services.NewPlaceService(r.Place, services.NewAccessibilityService(filterThresholds()),
		services.NewSubmissionService(f.pool, r.Submission, r.Photo, nil), nil, nil)
	ctx := context.Background()

	_, err := svc.GetAll(ctx, models.PlaceFilters{Limit: 5, Criteria: baseFilter([]string{"no.existe"})})
	assert.Error(t, err)
	_, err = svc.GetAll(ctx, models.PlaceFilters{Limit: 5, Criteria: &models.CriteriaFilter{Categories: []string{"nave_espacial"}}})
	assert.Error(t, err)
	res, err := svc.GetAll(ctx, models.PlaceFilters{Limit: 5, Criteria: &models.CriteriaFilter{Groups: [][]string{{"acceso.entrada"}}}})
	require.NoError(t, err)
	assert.NotNil(t, res, "con una clave valida el servicio rellena los umbrales y consulta")
}

func TestCacheKey_IsCanonicalForEquivalentFilters(t *testing.T) {
	a, _ := url.Parse("/api/v1/places/nearby?lat=1&lng=2&criteria=b.x,a.y&category=hotel,cafe&include_partial=true")
	b, _ := url.Parse("/api/v1/places/nearby?include_partial=true&category=cafe,hotel&lng=2&criteria=a.y,b.x&lat=1")
	c, _ := url.Parse("/api/v1/places/nearby?lat=1&lng=2&criteria=a.y,b.x&category=cafe,hotel")
	assert.Equal(t, middleware.CanonicalRequestURI(a), middleware.CanonicalRequestURI(b))
	assert.NotEqual(t, middleware.CanonicalRequestURI(a), middleware.CanonicalRequestURI(c), "include_partial forma parte de la clave")
}

func TestFilters_SearchVerifiedAppliesSameFiltersAsListAndMap(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entrada := f.criterion(t, "acceso.entrada")
	now, old := time.Now(), time.Now().AddDate(-2, 0, 0)

	cafe := f.place(t, "search-cafe", "cafe", 43.0)
	f.cache(t, cafe, entrada, 3, 0, 0, now)
	hotel := f.place(t, "search-hotel", "hotel", 43.001)
	f.cache(t, hotel, entrada, 2, 0, 0, now)
	yellow := f.place(t, "search-yellow", "cafe", 43.002)
	f.cache(t, yellow, entrada, 1, 2, 0, now)
	red := f.place(t, "search-red", "cafe", 43.003)
	f.cache(t, red, entrada, 0, 0, 2, now)
	stale := f.place(t, "search-old", "cafe", 43.004)
	f.cache(t, stale, entrada, 5, 0, 0, old)
	single := f.place(t, "search-single", "cafe", 43.005)
	f.cache(t, single, entrada, 1, 0, 0, now)

	// Un lugar pendiente con el mismo texto de busqueda nunca aparece.
	_, err := f.pool.Exec(ctx,
		`INSERT INTO place(name,latitude,longitude,created_by,moderation_status,published,category)
		 VALUES ($1,43.006,-5.5,$2,'pending',true,'cafe')`,
		f.tag+"-search-pending", f.uid)
	require.NoError(t, err)

	search := func(flt *models.CriteriaFilter) map[string]bool {
		got, err := f.repo.SearchVerified(ctx, f.tag, 100, flt)
		require.NoError(t, err)
		return names(got, f.tag)
	}

	all := search(nil)
	assert.True(t, all["search-cafe"] && all["search-hotel"] && all["search-yellow"] &&
		all["search-red"] && all["search-old"] && all["search-single"])
	assert.False(t, all["search-pending"], "solo lugares verificados")

	green := search(baseFilter([]string{"acceso.entrada"}))
	assert.Equal(t, map[string]bool{
		"search-cafe": true, "search-hotel": true, "search-old": true, "search-single": true,
	}, green, "verde; sin datos/amarillo/rojo no cumplen")

	partial := baseFilter([]string{"acceso.entrada"})
	partial.IncludePartial = true
	assert.Equal(t, map[string]bool{
		"search-cafe": true, "search-hotel": true, "search-old": true,
		"search-single": true, "search-yellow": true,
	}, search(partial), "con parciales entra el amarillo")

	withCategory := baseFilter([]string{"acceso.entrada"})
	withCategory.Categories = []string{"cafe"}
	assert.Equal(t, map[string]bool{
		"search-cafe": true, "search-old": true, "search-single": true,
	}, search(withCategory), "categoria y criterio se combinan con Y")

	onlyHotel := &models.CriteriaFilter{Categories: []string{"hotel"}}
	assert.Equal(t, map[string]bool{"search-hotel": true}, search(onlyHotel))

	confirmed := baseFilter([]string{"acceso.entrada"})
	confirmed.ConfirmedOnly = true
	assert.Equal(t, map[string]bool{"search-cafe": true, "search-hotel": true}, search(confirmed),
		"confirmado exige >=2 respuestas y ultima reciente")

	confirmedPartial := baseFilter([]string{"acceso.entrada"})
	confirmedPartial.IncludePartial = true
	confirmedPartial.ConfirmedOnly = true
	assert.Equal(t, map[string]bool{
		"search-cafe": true, "search-hotel": true, "search-yellow": true,
	}, search(confirmedPartial))
}

func TestFilters_ParametersAreNotInjectableInSearch(t *testing.T) {
	f := newFixture(t)
	evil := baseFilter([]string{"x'); DROP TABLE place;--"})
	evil.Categories = []string{"cafe'; DELETE FROM place;--"}
	_, err := f.repo.SearchVerified(context.Background(), f.tag, 5, evil)
	assert.NoError(t, err, "va parametrizado")
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM place`).Scan(&n))
}

func TestPlaceCategory_RepositoryCreateNormalizes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	cases := []struct {
		name, raw, want string
	}{
		{"coffee", "coffee_shop", "cafe"},
		{"barber", "barber_shop", "shop"},
		{"parking", "parking_lot", "transport"},
		{"training", "training_center", "other"},
	}
	for i, tc := range cases {
		raw := tc.raw
		p, err := f.repo.Create(ctx, models.CreatePlaceRequest{
			Name:      fmt.Sprintf("%s-cat-%d", f.tag, i),
			Latitude:  43.5 + float64(i)*0.001,
			Longitude: -5.5,
			CreatedBy: f.uid,
			Category:  &raw,
		})
		require.NoError(t, err)
		assert.Equal(t, tc.want, p.Category, tc.raw)
	}
	// NULL/ausente queda en other.
	other, err := f.repo.Create(ctx, models.CreatePlaceRequest{
		Name: f.tag + "-cat-nil", Latitude: 43.6, Longitude: -5.5, CreatedBy: f.uid,
	})
	require.NoError(t, err)
	assert.Equal(t, "other", other.Category)
}
