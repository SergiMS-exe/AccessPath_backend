package services_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/catalog"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"accesspath/tests/internal/fakes"
)

// placeSvcDeps agrupa todos los colaboradores de PlaceService para tests.
type placeSvcDeps struct {
	repo          *fakes.RepoPlace
	accSvc        services.AccessibilityService
	submissionSvc *fakes.SvcSubmission
	catalog       *fakes.CatalogProvider
	links         *fakes.LinkResolver
}

func newPlaceDeps() placeSvcDeps {
	return placeSvcDeps{
		repo:          &fakes.RepoPlace{},
		accSvc:        services.NewAccessibilityService(defaultThresholds()),
		submissionSvc: &fakes.SvcSubmission{},
	}
}

func newPlaceService(d placeSvcDeps, monthlyLimit int) services.PlaceService {
	// Un puntero nil pasado directamente a una interfaz no es una interfaz
	// nil: convertimos explicitamente para poder probar el modo legacy.
	var provider catalog.Provider
	if d.catalog != nil {
		provider = d.catalog
	}
	var links services.LinkResolver
	if d.links != nil {
		links = d.links
	}
	return services.NewPlaceService(
		d.repo, d.accSvc, d.submissionSvc, provider, links,
	)
}

// --- GetAll ----------------------------------------------------------------

func TestPlaceService_GetAll_HappyPath(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindAllFn = func(_ context.Context, f models.PlaceFilters) ([]models.Place, int, error) {
		assert.Equal(t, 10, f.Limit, "filtros del handler llegan al repo")
		return []models.Place{{ID: 1, Name: "x"}}, 1, nil
	}
	d.repo.GetAggRowsByPlaceIDsFn = func(_ context.Context, _ []int64) ([]models.CriterionAggRow, error) {
		return nil, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetAll(context.Background(), models.PlaceFilters{Limit: 10})
	require.NoError(t, err)
	assert.Len(t, got.Places, 1)
	assert.Equal(t, 1, got.Total)
}

func TestPlaceService_GetAll_RepoErrorWrapped(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindAllFn = func(_ context.Context, _ models.PlaceFilters) ([]models.Place, int, error) {
		return nil, 0, errors.New("db down")
	}
	svc := newPlaceService(d, 0)

	_, err := svc.GetAll(context.Background(), models.PlaceFilters{})
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae), "errores del repo se envuelven en AppError")
	assert.Equal(t, "places.list", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}

// --- GetByBounds -----------------------------------------------------------

func TestPlaceService_GetByBounds_EmptyReturnsEmptySlice(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByBoundsFn = func(_ context.Context, _ models.BoundsFilter) ([]models.Place, error) {
		return nil, nil
	}
	svc := newPlaceService(d, 0)

	items, err := svc.GetByBounds(context.Background(), models.BoundsFilter{})
	require.NoError(t, err)
	assert.NotNil(t, items, "siempre devuelve slice, nunca nil")
	assert.Len(t, items, 0)
}

func TestPlaceService_GetByBounds_BuildsDimensionsPerPlace(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByBoundsFn = func(_ context.Context, _ models.BoundsFilter) ([]models.Place, error) {
		return []models.Place{{ID: 1}, {ID: 2}}, nil
	}
	d.repo.GetAggRowsByPlaceIDsFn = func(_ context.Context, ids []int64) ([]models.CriterionAggRow, error) {
		require.Len(t, ids, 2)
		// place 1: crit con muchos yes -> green; place 2: crit con muchos no -> red.
		rows := []models.CriterionAggRow{
			{PlaceID: 1, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", Prompt: "rampa?", IsBlocking: true,
				NYes: 5, NNo: 0, QualityP50: floatPtr(4.5), NFavorable: 5},
			{PlaceID: 2, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", Prompt: "rampa?", IsBlocking: true,
				NYes: 0, NNo: 5, NDesfavorable: 5},
		}
		return rows, nil
	}
	svc := newPlaceService(d, 0)

	items, err := svc.GetByBounds(context.Background(), models.BoundsFilter{})
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, models.StateGreen, items[0].OverallState)
	assert.Equal(t, models.StateRed, items[1].OverallState)

	// Criterios se omiten en el mapa (no aparece criterio a criterio).
	for _, item := range items {
		for _, dim := range item.Dimensions {
			assert.Empty(t, dim.Criteria, "mapa no arrastra desglose criterio a criterio")
		}
	}
}

// --- GetNearby ------------------------------------------------------------

func TestPlaceService_GetNearby_EmptyReturnsEmptySlice(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindNearbyFn = func(_ context.Context, _ models.NearbyFilter) ([]models.PlaceWithDistance, error) {
		return nil, nil
	}
	svc := newPlaceService(d, 0)

	items, err := svc.GetNearby(context.Background(), models.NearbyFilter{})
	require.NoError(t, err)
	assert.NotNil(t, items, "siempre devuelve slice, nunca nil")
	assert.Len(t, items, 0)
}

func TestPlaceService_GetNearby_BuildsDimensionsPerPlace(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindNearbyFn = func(_ context.Context, _ models.NearbyFilter) ([]models.PlaceWithDistance, error) {
		return []models.PlaceWithDistance{
			{Place: models.Place{ID: 1}, Distance: 0.5},
			{Place: models.Place{ID: 2}, Distance: 1.2},
		}, nil
	}
	d.repo.GetAggRowsByPlaceIDsFn = func(_ context.Context, ids []int64) ([]models.CriterionAggRow, error) {
		require.Len(t, ids, 2)
		// place 1: crit con muchos yes -> green; place 2: crit con muchos no -> red.
		return []models.CriterionAggRow{
			{PlaceID: 1, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", Prompt: "rampa?", IsBlocking: true,
				NYes: 5, NNo: 0, QualityP50: floatPtr(4.5), NFavorable: 5},
			{PlaceID: 2, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", Prompt: "rampa?", IsBlocking: true,
				NYes: 0, NNo: 5, NDesfavorable: 5},
		}, nil
	}
	svc := newPlaceService(d, 0)

	items, err := svc.GetNearby(context.Background(), models.NearbyFilter{})
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, models.StateGreen, items[0].OverallState)
	assert.Equal(t, models.StateRed, items[1].OverallState)
	// La distancia sigue intacta (no se rompe el JSON existente).
	assert.InDelta(t, 0.5, items[0].Distance, 0.001)
	assert.InDelta(t, 1.2, items[1].Distance, 0.001)

	// El listado no arrastra el desglose criterio a criterio.
	for _, item := range items {
		for _, dim := range item.Dimensions {
			assert.Empty(t, dim.Criteria)
		}
	}
}

func TestPlaceService_GetNearby_RepoErrorWrapped(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindNearbyFn = func(_ context.Context, _ models.NearbyFilter) ([]models.PlaceWithDistance, error) {
		return nil, errors.New("db down")
	}
	svc := newPlaceService(d, 0)

	_, err := svc.GetNearby(context.Background(), models.NearbyFilter{})
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, "places.nearby", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}

// --- GetByID ----------------------------------------------------------------

func TestPlaceService_GetByID_NotFoundReturns404AppError(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return nil, pgx.ErrNoRows
	}
	svc := newPlaceService(d, 0)

	_, err := svc.GetByID(context.Background(), 99, 0, 200)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusNotFound, ae.HTTPStatus)
}

func TestPlaceService_GetByID_RepoErrorWrapped(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return nil, errors.New("connection refused")
	}
	svc := newPlaceService(d, 0)

	_, err := svc.GetByID(context.Background(), 1, 0, 200)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, "places.detail", ae.Op)
}

func TestPlaceService_GetByID_AssemblesPlaceAccessibilityAndSubmissions(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, Name: "x", ModerationStatus: "verified"}, nil
	}
	d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) {
		return []models.CriterionAggRow{
			{PlaceID: 1, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", Prompt: "?", IsBlocking: true,
				NYes: 5, NNo: 0, QualityP50: floatPtr(4.5), NFavorable: 5},
		}, nil
	}
	d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) { return nil, nil }
	d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) {
		return []models.SubmissionWithDetails{{Submission: models.Submission{ID: 99, PlaceID: 1}}}, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetByID(context.Background(), 1, 0, 200)
	require.NoError(t, err)
	assert.Equal(t, int64(1), got.ID)
	assert.NotEmpty(t, got.Accessibility.Dimensions)
	assert.Equal(t, models.StateGreen, got.Accessibility.OverallState)
	assert.Len(t, got.Submissions, 1)
}

func TestPlaceService_GetByID_NilSubmissionsReplacedByEmptySlice(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, ModerationStatus: "verified"}, nil
	}
	d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) {
		return nil, nil
	}
	d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) { return nil, nil }
	d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) {
		return nil, nil // explicit nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetByID(context.Background(), 1, 0, 200)
	require.NoError(t, err)
	assert.NotNil(t, got.Submissions, "nil del servicio se traduce a [] vacio")
	assert.Len(t, got.Submissions, 0)
}

// --- Update ---------------------------------------------------------------

func TestPlaceService_Update_NotOwnerReturnsSentinel(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return &models.Place{ID: 1, CreatedBy: 99}, nil // creado por otro
	}
	svc := newPlaceService(d, 0)

	_, err := svc.Update(context.Background(), 1, 42, models.UpdatePlaceRequest{})
	require.Error(t, err)
	assert.ErrorIs(t, err, services.ErrNotOwner)
}

func TestPlaceService_Update_NotFoundReturns404(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return nil, pgx.ErrNoRows
	}
	svc := newPlaceService(d, 0)

	_, err := svc.Update(context.Background(), 99, 42, models.UpdatePlaceRequest{})
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusNotFound, ae.HTTPStatus)
}

func TestPlaceService_Update_HappyPath(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, CreatedBy: 42}, nil
	}
	d.repo.UpdateFn = func(_ context.Context, id int64, req models.UpdatePlaceRequest) (*models.Place, error) {
		return &models.Place{ID: id, Name: req.Name}, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.Update(context.Background(), 1, 42,
		models.UpdatePlaceRequest{Name: "new", Latitude: 1, Longitude: 2})
	require.NoError(t, err)
	assert.Equal(t, "new", got.Name)
}

// --- Delete ---------------------------------------------------------------

func TestPlaceService_Delete_NotOwnerReturnsSentinel(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return &models.Place{ID: 1, CreatedBy: 99}, nil
	}
	svc := newPlaceService(d, 0)

	err := svc.Delete(context.Background(), 1, 42)
	require.Error(t, err)
	assert.ErrorIs(t, err, services.ErrNotOwner)
}

func TestPlaceService_Delete_NotFoundReturns404(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return nil, pgx.ErrNoRows
	}
	svc := newPlaceService(d, 0)

	err := svc.Delete(context.Background(), 99, 42)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusNotFound, ae.HTTPStatus)
}

func TestPlaceService_Delete_HappyPath(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, CreatedBy: 42}, nil
	}
	d.repo.DeleteFn = func(_ context.Context, id int64) error {
		assert.Equal(t, int64(1), id)
		return nil
	}
	svc := newPlaceService(d, 0)

	err := svc.Delete(context.Background(), 1, 42)
	require.NoError(t, err)
}

// --- helpers --------------------------------------------------------------

func floatPtr(v float64) *float64 { return &v }

func TestPlaceService_GetByID_PendingAndRejectedOnlyVisibleToAuthor(t *testing.T) {
	for _, status := range []string{"pending", "rejected"} {
		d := newPlaceDeps()
		d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
			return &models.Place{ID: id, Name: "x", ModerationStatus: status, CreatedBy: 7}, nil
		}
		d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) { return nil, nil }
		d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) { return nil, nil }
		d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) { return nil, nil }
		svc := newPlaceService(d, 0)

		for _, viewer := range []int64{0, 8} { // anonimo y otra persona
			_, err := svc.GetByID(context.Background(), 1, viewer, 200)
			var ae *apperr.AppError
			require.True(t, errors.As(err, &ae), status)
			assert.Equal(t, http.StatusNotFound, ae.HTTPStatus, "%s no debe verse (viewer %d)", status, viewer)
		}
		got, err := svc.GetByID(context.Background(), 1, 7, 200)
		require.NoError(t, err, "el autor si lo ve (%s)", status)
		assert.Equal(t, int64(1), got.ID)
	}
}

func TestPlaceService_GetByID_RedactsAuthorOnlyFieldsForOthers(t *testing.T) {
	url := "https://maps.example/x"
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, ModerationStatus: "verified", CreatedBy: 7, SourceURL: &url}, nil
	}
	d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) { return nil, nil }
	d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) { return nil, nil }
	d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) { return nil, nil }
	svc := newPlaceService(d, 0)

	other, err := svc.GetByID(context.Background(), 1, 8, 200)
	require.NoError(t, err)
	assert.Zero(t, other.CreatedBy, "created_by no se publica")
	assert.Nil(t, other.SourceURL)

	author, err := svc.GetByID(context.Background(), 1, 7, 200)
	require.NoError(t, err)
	assert.Equal(t, int64(7), author.CreatedBy)
	assert.NotNil(t, author.SourceURL)
}

// --- Sugerencias de filtros -------------------------------------------------

func TestSuggestFilterRelaxations_Table(t *testing.T) {
	tests := []struct {
		name   string
		filter *models.CriteriaFilter
		want   []models.FilterSuggestion
	}{
		{
			name:   "sin filtros no sugiere nada",
			filter: nil,
			want:   []models.FilterSuggestion{},
		},
		{
			name:   "solo flags sin criterios ni categorias no es un filtro activo",
			filter: &models.CriteriaFilter{IncludePartial: true, ConfirmedOnly: true},
			want:   []models.FilterSuggestion{},
		},
		{
			name:   "un criterio propone parciales y quitarlo",
			filter: &models.CriteriaFilter{Groups: [][]string{{"acceso.entrada"}}},
			want: []models.FilterSuggestion{
				{Action: models.FilterSuggestionIncludePartial, Label: "Incluir también los resultados parciales (amarillo)"},
				{Action: models.FilterSuggestionRemoveCriterion, Label: "Quitar el filtro «acceso.entrada»", CriterionKey: "acceso.entrada"},
			},
		},
		{
			name: "con parciales ya activos y confirmados propone quitar confirmados y el criterio",
			filter: &models.CriteriaFilter{
				Groups:         [][]string{{"acceso.entrada"}},
				IncludePartial: true,
				ConfirmedOnly:  true,
			},
			want: []models.FilterSuggestion{
				{Action: models.FilterSuggestionRemoveConfirmed, Label: "Incluir datos sin confirmar"},
				{Action: models.FilterSuggestionRemoveCriterion, Label: "Quitar el filtro «acceso.entrada»", CriterionKey: "acceso.entrada"},
			},
		},
		{
			name: "grupo OR conserva las claves unidas",
			filter: &models.CriteriaFilter{
				Groups:         [][]string{{"movilidad_interior.ascensor", "movilidad_interior.desnivel"}},
				IncludePartial: true,
			},
			want: []models.FilterSuggestion{
				{Action: models.FilterSuggestionRemoveCriterion, Label: "Quitar el filtro «movilidad_interior.ascensor o movilidad_interior.desnivel»", CriterionKey: "movilidad_interior.ascensor|movilidad_interior.desnivel"},
			},
		},
		{
			name: "categorias y criterios combinan sugerencias y limpiar todo",
			filter: &models.CriteriaFilter{
				Groups:     [][]string{{"acceso.entrada"}, {"aseos.existe"}},
				Categories: []string{"cafe", "hotel"},
			},
			want: []models.FilterSuggestion{
				{Action: models.FilterSuggestionIncludePartial, Label: "Incluir también los resultados parciales (amarillo)"},
				{Action: models.FilterSuggestionRemoveCriterion, Label: "Quitar el filtro «acceso.entrada»", CriterionKey: "acceso.entrada"},
				{Action: models.FilterSuggestionRemoveCriterion, Label: "Quitar el filtro «aseos.existe»", CriterionKey: "aseos.existe"},
				{Action: models.FilterSuggestionRemoveCategory, Label: "Quitar la categoría «cafe»", Category: "cafe"},
				{Action: models.FilterSuggestionRemoveCategory, Label: "Quitar la categoría «hotel»", Category: "hotel"},
				{Action: models.FilterSuggestionClearFilters, Label: "Quitar todos los filtros"},
			},
		},
		{
			name:   "solo una categoria propone quitarla sin duplicar limpiar todo",
			filter: &models.CriteriaFilter{Categories: []string{"park"}},
			want: []models.FilterSuggestion{
				{Action: models.FilterSuggestionRemoveCategory, Label: "Quitar la categoría «park»", Category: "park"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, services.SuggestFilterRelaxations(tt.filter))
		})
	}
}

func TestPlaceService_GetAll_EmptyFilteredResultIncludesSuggestions(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindAllFn = func(_ context.Context, f models.PlaceFilters) ([]models.Place, int, error) {
		assert.NotNil(t, f.Criteria)
		return []models.Place{}, 0, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetAll(context.Background(), models.PlaceFilters{
		Limit: 20,
		Criteria: &models.CriteriaFilter{
			Groups:         [][]string{{"acceso.entrada"}},
			IncludePartial: false,
			Categories:     []string{"cafe"},
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, got.Suggestions)
	assert.Equal(t, models.FilterSuggestionIncludePartial, got.Suggestions[0].Action)
	assert.Equal(t, models.FilterSuggestionRemoveCriterion, got.Suggestions[1].Action)
	assert.Equal(t, models.FilterSuggestionRemoveCategory, got.Suggestions[2].Action)
	assert.Equal(t, models.FilterSuggestionClearFilters, got.Suggestions[3].Action)
}

func TestPlaceService_GetAll_NonEmptyOrUnfilteredHasNoSuggestions(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindAllFn = func(_ context.Context, _ models.PlaceFilters) ([]models.Place, int, error) {
		return []models.Place{{ID: 1, Name: "x"}}, 1, nil
	}
	d.repo.GetAggRowsByPlaceIDsFn = func(_ context.Context, _ []int64) ([]models.CriterionAggRow, error) {
		return nil, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetAll(context.Background(), models.PlaceFilters{
		Limit:    20,
		Criteria: &models.CriteriaFilter{Categories: []string{"cafe"}},
	})
	require.NoError(t, err)
	assert.Empty(t, got.Suggestions, "si hay resultados no se sugiere relajar")

	d.repo.FindAllFn = func(_ context.Context, _ models.PlaceFilters) ([]models.Place, int, error) {
		return []models.Place{}, 0, nil
	}
	got, err = svc.GetAll(context.Background(), models.PlaceFilters{Limit: 20})
	require.NoError(t, err)
	assert.Empty(t, got.Suggestions, "sin filtros activos no hay nada que relajar")
}

func TestPlaceService_SuggestFilters_ValidatesAndRelaxes(t *testing.T) {
	d := newPlaceDeps()
	svc := newPlaceService(d, 0)

	got, err := svc.SuggestFilters(context.Background(), &models.CriteriaFilter{
		Groups:     [][]string{{"acceso.entrada"}},
		Categories: []string{"cafe"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, got)
	assert.Equal(t, models.FilterSuggestionIncludePartial, got[0].Action)

	_, err = svc.SuggestFilters(context.Background(), &models.CriteriaFilter{
		Categories: []string{"nave_espacial"},
	})
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusBadRequest, ae.HTTPStatus)
	assert.Equal(t, "places.invalid_filter", ae.Code)

	empty, err := svc.SuggestFilters(context.Background(), nil)
	require.NoError(t, err)
	assert.NotNil(t, empty, "siempre devuelve slice no nil")
	assert.Empty(t, empty)
}

func TestPlaceService_GetByID_IncludesMySubmissionOnlyForViewer(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id, ModerationStatus: "verified"}, nil
	}
	d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) { return nil, nil }
	d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) { return nil, nil }
	d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) {
		// El autor aparece con otro username: la identificacion es por user_id.
		return []models.SubmissionWithDetails{{Submission: models.Submission{UserID: 9}, Username: "ana"}}, nil
	}
	comment := "ok"
	d.submissionSvc.GetMineFn = func(_ context.Context, userID, _ int64) (*models.MySubmission, error) {
		if userID != 9 {
			return nil, nil
		}
		return &models.MySubmission{Submission: models.Submission{UserID: 9, Comment: &comment}}, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetByID(context.Background(), 1, 9, 200)
	require.NoError(t, err)
	assert.True(t, got.HasMySubmission)
	require.NotNil(t, got.MySubmission)

	got, err = svc.GetByID(context.Background(), 1, 0, 200)
	require.NoError(t, err)
	assert.False(t, got.HasMySubmission)
	assert.Nil(t, got.MySubmission)

	got, err = svc.GetByID(context.Background(), 1, 10, 200) // otra persona
	require.NoError(t, err)
	assert.Nil(t, got.MySubmission)
}

func TestPlaceService_GetAll_IncludesOverallState(t *testing.T) {
	d := newPlaceDeps()
	d.repo.FindAllFn = func(_ context.Context, _ models.PlaceFilters) ([]models.Place, int, error) {
		return []models.Place{{ID: 1, Name: "x"}, {ID: 2, Name: "y"}}, 2, nil
	}
	d.repo.GetAggRowsByPlaceIDsFn = func(_ context.Context, ids []int64) ([]models.CriterionAggRow, error) {
		assert.Equal(t, []int64{1, 2}, ids)
		return []models.CriterionAggRow{
			{PlaceID: 1, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", IsBlocking: true, NFavorable: 3, NYes: 3},
			{PlaceID: 2, DimensionID: 10, DimensionKey: "mov", DimensionName: "Mov",
				CriterionID: 100, CriterionKey: "ramp", IsBlocking: true, NDesfavorable: 3, NNo: 3},
		}, nil
	}
	svc := newPlaceService(d, 0)

	got, err := svc.GetAll(context.Background(), models.PlaceFilters{Limit: 20})
	require.NoError(t, err)
	require.Len(t, got.Places, 2)
	assert.Equal(t, models.StateGreen, got.Places[0].OverallState)
	assert.Equal(t, models.StateRed, got.Places[1].OverallState)
	assert.Nil(t, got.Places[0].Dimensions[0].Criteria, "la lista no lleva desglose por criterio")
}

func TestPlaceService_GetByID_PicksMostVotedAnswer(t *testing.T) {
	cases := []struct {
		name  string
		row   models.CriterionAggRow
		count []models.AnswerCountRow
		want  *models.CriterionAnswer
	}{
		{
			name: "verde repartido entre dos favorables: primera favorable",
			row:  models.CriterionAggRow{CriterionID: 100, NFavorable: 4, NYes: 4},
			count: []models.AnswerCountRow{
				{CriterionID: 100, Label: "Rampa cómoda", ShortLabel: "Rampa cómoda", Outcome: "favorable", N: 2},
				{CriterionID: 100, Label: "Sin escalón", ShortLabel: "Sin escalón", Outcome: "favorable", N: 2},
			},
			want: &models.CriterionAnswer{Label: "Rampa cómoda", ShortLabel: "Rampa cómoda"},
		},
		{
			name: "rojo: primera desfavorable",
			row:  models.CriterionAggRow{CriterionID: 100, NDesfavorable: 3, NNo: 3},
			count: []models.AnswerCountRow{
				{CriterionID: 100, Label: "No pasa", ShortLabel: "No pasa", Outcome: "desfavorable", N: 3},
				{CriterionID: 100, Label: "Pasa justa", ShortLabel: "Pasa justa", Outcome: "parcial", N: 1},
			},
			want: &models.CriterionAnswer{Label: "No pasa", ShortLabel: "No pasa"},
		},
		{
			name: "amarillo: primera parcial aunque no sea la mas votada",
			row:  models.CriterionAggRow{CriterionID: 100, NFavorable: 2, NParcial: 2, NDesfavorable: 1, NYes: 2, NNo: 1},
			count: []models.AnswerCountRow{
				{CriterionID: 100, Label: "Sin escalón", ShortLabel: "Sin escalón", Outcome: "favorable", N: 2},
				{CriterionID: 100, Label: "Rampa difícil", ShortLabel: "Rampa difícil", Outcome: "parcial", N: 2},
				{CriterionID: 100, Label: "Tiene un escalón", ShortLabel: "Tiene un escalón", Outcome: "desfavorable", N: 1},
			},
			want: &models.CriterionAnswer{Label: "Rampa difícil", ShortLabel: "Rampa difícil"},
		},
		{
			name: "amarillo por conflicto sin parcial: primera de la lista",
			row:  models.CriterionAggRow{CriterionID: 100, NFavorable: 2, NDesfavorable: 2, NYes: 2, NNo: 2},
			count: []models.AnswerCountRow{
				{CriterionID: 100, Label: "Sin escalón", ShortLabel: "Sin escalón", Outcome: "favorable", N: 2},
				{CriterionID: 100, Label: "Tiene un escalón", ShortLabel: "Tiene un escalón", Outcome: "desfavorable", N: 2},
			},
			want: &models.CriterionAnswer{Label: "Sin escalón", ShortLabel: "Sin escalón"},
		},
		{
			name: "sin datos: nil",
			row:  models.CriterionAggRow{CriterionID: 100},
			count: []models.AnswerCountRow{
				{CriterionID: 100, Label: "Sin escalón", ShortLabel: "Sin escalón", Outcome: "favorable", N: 1},
			},
			want: nil,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			d := newPlaceDeps()
			d.repo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
				return &models.Place{ID: id, ModerationStatus: "verified"}, nil
			}
			row := tt.row
			row.PlaceID = 1
			row.DimensionID = 10
			row.DimensionKey = "acceso"
			row.DimensionName = "Acceso"
			row.CriterionKey = "acceso.entrada"
			row.ShortLabel = "Entrada"
			d.repo.GetAccessibilityRowsFn = func(_ context.Context, _ int64) ([]models.CriterionAggRow, error) {
				return []models.CriterionAggRow{row}, nil
			}
			d.repo.GetAnswerCountsFn = func(_ context.Context, _ int64) ([]models.AnswerCountRow, error) {
				return tt.count, nil
			}
			d.submissionSvc.GetByPlaceFn = func(_ context.Context, _, _ int64) ([]models.SubmissionWithDetails, error) {
				return nil, nil
			}
			svc := newPlaceService(d, 0)

			got, err := svc.GetByID(context.Background(), 1, 0, 200)
			require.NoError(t, err)
			require.Len(t, got.Accessibility.Dimensions, 1)
			require.Len(t, got.Accessibility.Dimensions[0].Criteria, 1)
			assert.Equal(t, tt.want, got.Accessibility.Dimensions[0].Criteria[0].Answer)
		})
	}
}
