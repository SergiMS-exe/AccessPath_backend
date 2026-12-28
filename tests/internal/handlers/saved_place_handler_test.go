package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"accesspath/internal/handlers"
	"accesspath/internal/models"
	"accesspath/pkg/apperr"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"accesspath/tests/internal/fakes"
)

// savedRouter monta el router de sitios guardados. useAuth injecta el
// user_id en el contexto igual que hace el middleware Auth.
func savedRouter(method, path string, useAuth bool, h gin.HandlerFunc) *gin.Engine {
	r := gin.New()
	if useAuth {
		r.Use(withUserID(42))
	}
	switch method {
	case http.MethodGet:
		r.GET(path, h)
	case http.MethodPut:
		r.PUT(path, h)
	case http.MethodDelete:
		r.DELETE(path, h)
	default:
		panic("metodo no soportado: " + method)
	}
	return r
}

// --- List ------------------------------------------------------------------

func TestSavedPlaceHandler_List_MissingUserIDReturns401(t *testing.T) {
	h := handlers.NewSavedPlaceHandler(&fakes.SvcSavedPlace{})
	r := savedRouter(http.MethodGet, "/me/saved-places", false, h.List)
	w := do(r, http.MethodGet, "/me/saved-places", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSavedPlaceHandler_List_HappyPathReturns200(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.ListFn = func(_ context.Context, userID int64) ([]models.PlaceMapItem, error) {
		assert.Equal(t, int64(42), userID)
		return []models.PlaceMapItem{{
			Place:        models.Place{ID: 1, Name: "Reactiva Lugones"},
			Dimensions:   []models.DimensionScore{},
			OverallState: models.StateGreen,
		}}, nil
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodGet, "/me/saved-places", true, h.List)
	w := do(r, http.MethodGet, "/me/saved-places", "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"data":[{"id":1,"code":"","name":"Reactiva Lugones","latitude":0,"longitude":0,"source":"","category":"","published":false,"moderation_status":"","created_by":0,"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z","dimensions":[],"overall_state":"green"}]}`, w.Body.String())
}

func TestSavedPlaceHandler_List_ServiceErrorMapsToInternal(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.ListFn = func(_ context.Context, _ int64) ([]models.PlaceMapItem, error) {
		return nil, errors.New("db down")
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodGet, "/me/saved-places", true, h.List)
	w := do(r, http.MethodGet, "/me/saved-places", "")

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// --- Save ------------------------------------------------------------------

func TestSavedPlaceHandler_Save_MissingUserIDReturns401(t *testing.T) {
	h := handlers.NewSavedPlaceHandler(&fakes.SvcSavedPlace{})
	r := savedRouter(http.MethodPut, "/me/saved-places/:placeId", false, h.Save)
	w := do(r, http.MethodPut, "/me/saved-places/1", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSavedPlaceHandler_Save_InvalidPlaceIDReturns400(t *testing.T) {
	h := handlers.NewSavedPlaceHandler(&fakes.SvcSavedPlace{})
	r := savedRouter(http.MethodPut, "/me/saved-places/:placeId", true, h.Save)
	w := do(r, http.MethodPut, "/me/saved-places/abc", "")

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestSavedPlaceHandler_Save_HappyPathReturns204(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.SaveFn = func(_ context.Context, userID, placeID int64) error {
		assert.Equal(t, int64(42), userID)
		assert.Equal(t, int64(7), placeID)
		return nil
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodPut, "/me/saved-places/:placeId", true, h.Save)
	w := do(r, http.MethodPut, "/me/saved-places/7", "")

	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestSavedPlaceHandler_Save_NotFoundMapsTo404(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.SaveFn = func(_ context.Context, _, _ int64) error {
		return apperr.NotFound("saved_places.save", "Place")
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodPut, "/me/saved-places/:placeId", true, h.Save)
	w := do(r, http.MethodPut, "/me/saved-places/7", "")

	assert.Equal(t, http.StatusNotFound, w.Code)
}

// --- Remove ----------------------------------------------------------------

func TestSavedPlaceHandler_Remove_MissingUserIDReturns401(t *testing.T) {
	h := handlers.NewSavedPlaceHandler(&fakes.SvcSavedPlace{})
	r := savedRouter(http.MethodDelete, "/me/saved-places/:placeId", false, h.Remove)
	w := do(r, http.MethodDelete, "/me/saved-places/1", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSavedPlaceHandler_Remove_InvalidPlaceIDReturns400(t *testing.T) {
	h := handlers.NewSavedPlaceHandler(&fakes.SvcSavedPlace{})
	r := savedRouter(http.MethodDelete, "/me/saved-places/:placeId", true, h.Remove)
	w := do(r, http.MethodDelete, "/me/saved-places/abc", "")

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestSavedPlaceHandler_Remove_HappyPathReturns204(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.RemoveFn = func(_ context.Context, userID, placeID int64) error {
		assert.Equal(t, int64(42), userID)
		assert.Equal(t, int64(7), placeID)
		return nil
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodDelete, "/me/saved-places/:placeId", true, h.Remove)
	w := do(r, http.MethodDelete, "/me/saved-places/7", "")

	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestSavedPlaceHandler_Remove_NotFoundMapsTo404(t *testing.T) {
	svc := &fakes.SvcSavedPlace{}
	svc.RemoveFn = func(_ context.Context, _, _ int64) error {
		return apperr.NotFound("saved_places.remove", "Place")
	}
	h := handlers.NewSavedPlaceHandler(svc)
	r := savedRouter(http.MethodDelete, "/me/saved-places/:placeId", true, h.Remove)
	w := do(r, http.MethodDelete, "/me/saved-places/7", "")

	assert.Equal(t, http.StatusNotFound, w.Code)
}
