package handlers_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"accesspath/internal/handlers"
	"accesspath/internal/models"
	"accesspath/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"accesspath/tests/internal/fakes"
)

func colDo(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func colRouter(method, path string, useAuth bool, h gin.HandlerFunc) *gin.Engine {
	r := gin.New()
	if useAuth {
		r.Use(withUserID(42))
	}
	switch method {
	case http.MethodGet:
		r.GET(path, h)
	case http.MethodPost:
		r.POST(path, h)
	case http.MethodDelete:
		r.DELETE(path, h)
	default:
		panic("metodo no soportado: " + method)
	}
	return r
}

// --- GetByUser ------------------------------------------------------------

func TestCollectionHandler_GetByUser_InvalidIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodGet, "/users/:id/collections", true, h.GetByUser)

	w := colDo(r, http.MethodGet, "/users/abc/collections", "")

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_GetByUser_MissingAuthReturns401(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodGet, "/users/:id/collections", false, h.GetByUser)

	w := colDo(r, http.MethodGet, "/users/42/collections", "")

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestCollectionHandler_GetByUser_OtherUserReturns403(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodGet, "/users/:id/collections", true, h.GetByUser)

	w := colDo(r, http.MethodGet, "/users/7/collections", "")

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCollectionHandler_GetByUser_HappyPathReturns200(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.GetByUserFn = func(_ context.Context, userID int64) ([]models.Collection, error) {
		assert.Equal(t, int64(42), userID)
		return []models.Collection{}, nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodGet, "/users/:id/collections", true, h.GetByUser)

	w := colDo(r, http.MethodGet, "/users/42/collections", "")
	assert.Equal(t, http.StatusOK, w.Code)
}

// --- Create ---------------------------------------------------------------

func TestCollectionHandler_Create_InvalidJSONReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodPost, "/collections", true, h.Create)

	w := colDo(r, http.MethodPost, "/collections", `{`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_Create_MissingAuthReturns401(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodPost, "/collections", false, h.Create)

	w := colDo(r, http.MethodPost, "/collections", `{"name":"favoritos"}`)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestCollectionHandler_Create_UsesTokenUserIDAndIgnoresBody(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.CreateFn = func(_ context.Context, req models.CreateCollectionRequest) (*models.Collection, error) {
		assert.Equal(t, int64(42), req.UserID, "el propietario sale del token")
		return &models.Collection{ID: 1, UserID: req.UserID, Name: req.Name}, nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodPost, "/collections", true, h.Create)

	w := colDo(r, http.MethodPost, "/collections",
		`{"user_id":999,"name":"favoritos"}`)
	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestCollectionHandler_Create_ServiceErrorMapsToInternal(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.CreateFn = func(_ context.Context, _ models.CreateCollectionRequest) (*models.Collection, error) {
		return nil, errors.New("db boom")
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodPost, "/collections", true, h.Create)

	w := colDo(r, http.MethodPost, "/collections",
		`{"name":"favoritos"}`)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// --- Delete ---------------------------------------------------------------

func TestCollectionHandler_Delete_InvalidIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodDelete, "/collections/:id", true, h.Delete)

	w := colDo(r, http.MethodDelete, "/collections/abc", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_Delete_HappyPathReturns204(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.DeleteFn = func(_ context.Context, id, userID int64) error {
		assert.Equal(t, int64(1), id)
		assert.Equal(t, int64(42), userID)
		return nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodDelete, "/collections/:id", true, h.Delete)

	w := colDo(r, http.MethodDelete, "/collections/1", "")
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestCollectionHandler_Delete_NotOwnerMapsTo403(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.DeleteFn = func(_ context.Context, _, _ int64) error { return services.ErrNotOwner }
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodDelete, "/collections/:id", true, h.Delete)

	w := colDo(r, http.MethodDelete, "/collections/1", "")
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// --- GetPlaces ------------------------------------------------------------

func TestCollectionHandler_GetPlaces_InvalidIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodGet, "/collections/:id/places", true, h.GetPlaces)

	w := colDo(r, http.MethodGet, "/collections/abc/places", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_GetPlaces_HappyPathReturns200(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.GetPlacesFn = func(_ context.Context, _, userID int64) ([]models.PlaceMapItem, error) {
		assert.Equal(t, int64(42), userID)
		return []models.PlaceMapItem{}, nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodGet, "/collections/:id/places", true, h.GetPlaces)

	w := colDo(r, http.MethodGet, "/collections/1/places", "")
	assert.Equal(t, http.StatusOK, w.Code)
}

// --- AddPlace / RemovePlace ----------------------------------------------

func TestCollectionHandler_AddPlace_InvalidCollectionIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodPost, "/collections/:id/places/:placeId", true, h.AddPlace)

	w := colDo(r, http.MethodPost, "/collections/abc/places/1", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_AddPlace_InvalidPlaceIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodPost, "/collections/:id/places/:placeId", true, h.AddPlace)

	w := colDo(r, http.MethodPost, "/collections/1/places/abc", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_AddPlace_HappyPathReturns201(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.AddPlaceFn = func(_ context.Context, _, _, userID int64) error {
		assert.Equal(t, int64(42), userID)
		return nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodPost, "/collections/:id/places/:placeId", true, h.AddPlace)

	w := colDo(r, http.MethodPost, "/collections/1/places/2", "")
	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestCollectionHandler_RemovePlace_InvalidCollectionIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodDelete, "/collections/:id/places/:placeId", true, h.RemovePlace)

	w := colDo(r, http.MethodDelete, "/collections/abc/places/1", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_RemovePlace_InvalidPlaceIDReturns400(t *testing.T) {
	h := handlers.NewCollectionHandler(&fakes.SvcCollection{})
	r := colRouter(http.MethodDelete, "/collections/:id/places/:placeId", true, h.RemovePlace)

	w := colDo(r, http.MethodDelete, "/collections/1/places/abc", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCollectionHandler_RemovePlace_HappyPathReturns204(t *testing.T) {
	svc := &fakes.SvcCollection{}
	svc.RemovePlaceFn = func(_ context.Context, _, _, userID int64) error {
		assert.Equal(t, int64(42), userID)
		return nil
	}
	h := handlers.NewCollectionHandler(svc)
	r := colRouter(http.MethodDelete, "/collections/:id/places/:placeId", true, h.RemovePlace)

	w := colDo(r, http.MethodDelete, "/collections/1/places/2", "")
	assert.Equal(t, http.StatusNoContent, w.Code)
}
