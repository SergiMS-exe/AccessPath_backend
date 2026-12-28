package services_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"accesspath/tests/internal/fakes"
)

// savedPlaceDeps agrupa los colaboradores de SavedPlaceService para tests.
type savedPlaceDeps struct {
	repo      *fakes.RepoSavedPlace
	placeRepo *fakes.RepoPlace
}

func newSavedPlaceDeps() savedPlaceDeps {
	return savedPlaceDeps{
		repo:      &fakes.RepoSavedPlace{},
		placeRepo: &fakes.RepoPlace{},
	}
}

func newSavedPlaceService(d savedPlaceDeps) services.SavedPlaceService {
	return services.NewSavedPlaceService(
		d.repo, d.placeRepo, services.NewAccessibilityService(defaultThresholds()),
	)
}

// --- List ------------------------------------------------------------------

func TestSavedPlaceService_List_EmptyReturnsEmptySlice(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.ListFn = func(_ context.Context, _ int64) ([]models.Place, error) {
		return nil, nil
	}
	svc := newSavedPlaceService(d)

	items, err := svc.List(context.Background(), 42)
	require.NoError(t, err)
	assert.NotNil(t, items, "siempre devuelve slice, nunca nil")
	assert.Len(t, items, 0)
}

func TestSavedPlaceService_List_DelegatesUserID(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.ListFn = func(_ context.Context, userID int64) ([]models.Place, error) {
		assert.Equal(t, int64(42), userID)
		return []models.Place{}, nil
	}
	svc := newSavedPlaceService(d)

	_, err := svc.List(context.Background(), 42)
	require.NoError(t, err)
}

func TestSavedPlaceService_List_BuildsDimensionsAndOverallState(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.ListFn = func(_ context.Context, _ int64) ([]models.Place, error) {
		return []models.Place{{ID: 1, Name: "Reactiva"}, {ID: 2, Name: "Lata"}}, nil
	}
	d.placeRepo.GetAggRowsByPlaceIDsFn = func(_ context.Context, ids []int64) ([]models.CriterionAggRow, error) {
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
	svc := newSavedPlaceService(d)

	items, err := svc.List(context.Background(), 42)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "Reactiva", items[0].Name)
	assert.Equal(t, models.StateGreen, items[0].OverallState)
	assert.Equal(t, models.StateRed, items[1].OverallState)

	// El listado no arrastra el desglose criterio a criterio.
	for _, item := range items {
		for _, dim := range item.Dimensions {
			assert.Empty(t, dim.Criteria)
		}
	}
}

func TestSavedPlaceService_List_RepoErrorWrapped(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.ListFn = func(_ context.Context, _ int64) ([]models.Place, error) {
		return nil, errors.New("db down")
	}
	svc := newSavedPlaceService(d)

	_, err := svc.List(context.Background(), 42)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae), "errores del repo se envuelven en AppError")
	assert.Equal(t, "saved_places.list", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}

func TestSavedPlaceService_List_AggRowsErrorWrapped(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.ListFn = func(_ context.Context, _ int64) ([]models.Place, error) {
		return []models.Place{{ID: 1}}, nil
	}
	d.placeRepo.GetAggRowsByPlaceIDsFn = func(_ context.Context, _ []int64) ([]models.CriterionAggRow, error) {
		return nil, errors.New("cache down")
	}
	svc := newSavedPlaceService(d)

	_, err := svc.List(context.Background(), 42)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, "saved_places.list", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}

func TestSavedPlaceService_List_InvalidUserReturns400(t *testing.T) {
	d := newSavedPlaceDeps()
	svc := newSavedPlaceService(d)

	_, err := svc.List(context.Background(), 0)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusBadRequest, ae.HTTPStatus)
}

// --- Save ------------------------------------------------------------------

func TestSavedPlaceService_Save_HappyPath(t *testing.T) {
	d := newSavedPlaceDeps()
	var gotUser, gotPlace int64
	d.repo.SaveFn = func(_ context.Context, userID, placeID int64) error {
		gotUser, gotPlace = userID, placeID
		return nil
	}
	svc := newSavedPlaceService(d)

	require.NoError(t, svc.Save(context.Background(), 42, 7))
	assert.Equal(t, int64(42), gotUser)
	assert.Equal(t, int64(7), gotPlace)
}

func TestSavedPlaceService_Save_UnknownPlaceReturns404(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.SaveFn = func(_ context.Context, _, _ int64) error {
		return pgx.ErrNoRows
	}
	svc := newSavedPlaceService(d)

	err := svc.Save(context.Background(), 42, 99)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusNotFound, ae.HTTPStatus)
	assert.Equal(t, "saved_places.save", ae.Op)
}

func TestSavedPlaceService_Save_RepoErrorWrapped(t *testing.T) {
	d := newSavedPlaceDeps()
	d.repo.SaveFn = func(_ context.Context, _, _ int64) error {
		return errors.New("db down")
	}
	svc := newSavedPlaceService(d)

	err := svc.Save(context.Background(), 42, 7)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, "saved_places.save", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}

func TestSavedPlaceService_Save_InvalidPlaceIDReturns400(t *testing.T) {
	d := newSavedPlaceDeps()
	svc := newSavedPlaceService(d)

	err := svc.Save(context.Background(), 42, 0)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusBadRequest, ae.HTTPStatus)
}

// --- Remove ----------------------------------------------------------------

func TestSavedPlaceService_Remove_HappyPath(t *testing.T) {
	d := newSavedPlaceDeps()
	d.placeRepo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id}, nil
	}
	var gotUser, gotPlace int64
	d.repo.RemoveFn = func(_ context.Context, userID, placeID int64) error {
		gotUser, gotPlace = userID, placeID
		return nil
	}
	svc := newSavedPlaceService(d)

	require.NoError(t, svc.Remove(context.Background(), 42, 7))
	assert.Equal(t, int64(42), gotUser)
	assert.Equal(t, int64(7), gotPlace)
}

func TestSavedPlaceService_Remove_UnknownPlaceReturns404(t *testing.T) {
	d := newSavedPlaceDeps()
	d.placeRepo.FindByIDFn = func(_ context.Context, _ int64) (*models.Place, error) {
		return nil, pgx.ErrNoRows
	}
	svc := newSavedPlaceService(d)

	err := svc.Remove(context.Background(), 42, 99)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, http.StatusNotFound, ae.HTTPStatus)
	assert.Equal(t, "saved_places.remove", ae.Op)
}

func TestSavedPlaceService_Remove_RepoErrorWrapped(t *testing.T) {
	d := newSavedPlaceDeps()
	d.placeRepo.FindByIDFn = func(_ context.Context, id int64) (*models.Place, error) {
		return &models.Place{ID: id}, nil
	}
	d.repo.RemoveFn = func(_ context.Context, _, _ int64) error {
		return errors.New("db down")
	}
	svc := newSavedPlaceService(d)

	err := svc.Remove(context.Background(), 42, 7)
	require.Error(t, err)
	var ae *apperr.AppError
	require.True(t, errors.As(err, &ae))
	assert.Equal(t, "saved_places.remove", ae.Op)
	assert.Equal(t, http.StatusInternalServerError, ae.HTTPStatus)
}
