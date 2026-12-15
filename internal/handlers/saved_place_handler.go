package handlers

import (
	"net/http"
	"strconv"

	"accesspath/internal/middleware"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

type SavedPlaceHandler struct {
	service services.SavedPlaceService
}

func NewSavedPlaceHandler(service services.SavedPlaceService) *SavedPlaceHandler {
	return &SavedPlaceHandler{service: service}
}

// List godoc
// @Summary      Sitios guardados del usuario
// @Description  Lista los sitios guardados (favoritos) con su estado de accesibilidad (dimensiones + estado global), igual que GET /places/map.
// @Tags         saved-places
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  map[string][]models.PlaceMapItem
// @Failure      401  {object}  map[string]string
// @Failure      500  {object}  map[string]string
// @Router       /me/saved-places [get]
func (h *SavedPlaceHandler) List(c *gin.Context) {
	userID, ok := middleware.UserID(c)
	if !ok {
		Respond(c, apperr.Unauthorized("saved_places.list", "token requerido"))
		return
	}

	items, err := h.service.List(c.Request.Context(), userID)
	if Respond(c, err) {
		return
	}

	response.OK(c, items)
}

// Save godoc
// @Summary      Guarda un sitio
// @Description  Anade un sitio a la lista de sitios guardados del usuario. Idempotente: guardar dos veces el mismo sitio no es un error.
// @Tags         saved-places
// @Produce      json
// @Security     BearerAuth
// @Param        placeId   path   int  true  "ID del lugar"
// @Success      204  "Sitio guardado"
// @Failure      400  {object}  map[string]string
// @Failure      401  {object}  map[string]string
// @Failure      404  {object}  map[string]string
// @Router       /me/saved-places/{placeId} [put]
func (h *SavedPlaceHandler) Save(c *gin.Context) {
	userID, ok := middleware.UserID(c)
	if !ok {
		Respond(c, apperr.Unauthorized("saved_places.save", "token requerido"))
		return
	}

	placeID, err := strconv.ParseInt(c.Param("placeId"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("saved_places.save", "places.invalid_id",
			"Invalid place ID"))
		return
	}

	if err := h.service.Save(c.Request.Context(), userID, placeID); Respond(c, err) {
		return
	}

	c.Status(http.StatusNoContent)
}

// Remove godoc
// @Summary      Quita un sitio de los guardados
// @Description  Elimina un sitio de la lista de sitios guardados del usuario. Idempotente: quitar un sitio que no estaba guardado no es un error.
// @Tags         saved-places
// @Produce      json
// @Security     BearerAuth
// @Param        placeId   path   int  true  "ID del lugar"
// @Success      204  "Sitio quitado de los guardados"
// @Failure      400  {object}  map[string]string
// @Failure      401  {object}  map[string]string
// @Failure      404  {object}  map[string]string
// @Router       /me/saved-places/{placeId} [delete]
func (h *SavedPlaceHandler) Remove(c *gin.Context) {
	userID, ok := middleware.UserID(c)
	if !ok {
		Respond(c, apperr.Unauthorized("saved_places.remove", "token requerido"))
		return
	}

	placeID, err := strconv.ParseInt(c.Param("placeId"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("saved_places.remove", "places.invalid_id",
			"Invalid place ID"))
		return
	}

	if err := h.service.Remove(c.Request.Context(), userID, placeID); Respond(c, err) {
		return
	}

	c.Status(http.StatusNoContent)
}
