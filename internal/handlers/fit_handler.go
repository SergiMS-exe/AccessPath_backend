package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

// FitHandler sirve "Apto para mi". Todas las rutas son autenticadas y con
// Cache-Control: no-store; el servidor lee las necesidades del perfil, el
// cliente nunca las envia.
type FitHandler struct{ service services.FitService }

func NewFitHandler(service services.FitService) *FitHandler { return &FitHandler{service: service} }

// ForPlace godoc
// @Summary      Apto para mí: resultado para un lugar
// @Description  Resultado personalizado (Encaja contigo / Con reservas / No encaja / Faltan datos) con motivos. Requiere consentimiento vigente; si no, available=false. Cache-Control: no-store.
// @Tags         fit
// @Produce      json
// @Security     BearerAuth
// @Param        id   path  int  true  "ID del lugar"
// @Success      200  {object}  map[string]models.FitResult
// @Router       /me/places/{id}/fit [get]
func (h *FitHandler) ForPlace(c *gin.Context) {
	userID, ok := RequireUserID(c, "fit.place")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		Respond(c, apperr.BadRequest("fit.place", "places.invalid_id", "Invalid place ID"))
		return
	}
	res, err := h.service.ForPlace(c.Request.Context(), userID, id)
	if Respond(c, err) {
		return
	}
	response.OK(c, res)
}

// ForPlaces godoc
// @Summary      Apto para mí: resultados para varias fichas (listas y mapa)
// @Description  place_ids=1,2,3 (máximo 100). Los identificadores de lugar no revelan necesidades; estas las lee el servidor.
// @Tags         fit
// @Produce      json
// @Security     BearerAuth
// @Param        place_ids  query  string  true  "IDs de lugar separados por coma"
// @Success      200  {object}  map[string][]models.FitResult
// @Router       /me/fit [get]
func (h *FitHandler) ForPlaces(c *gin.Context) {
	userID, ok := RequireUserID(c, "fit.places")
	if !ok {
		return
	}
	var ids []int64
	for _, raw := range strings.Split(c.Query("place_ids"), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			Respond(c, apperr.BadRequest("fit.places", "places.invalid_id", "Invalid place ID"))
			return
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		Respond(c, apperr.BadRequest("fit.places", "fit.no_ids", "Indica al menos un lugar."))
		return
	}
	res, err := h.service.ForPlaces(c.Request.Context(), userID, ids)
	if Respond(c, err) {
		return
	}
	response.OK(c, res)
}

// Priorities godoc
// @Summary      Prioridades por criterio (imprescindible / preferible / no me afecta)
// @Tags         fit
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  map[string]models.PrioritiesResponse
// @Router       /me/profile/priorities [get]
func (h *FitHandler) Priorities(c *gin.Context) {
	userID, ok := RequireUserID(c, "fit.priorities")
	if !ok {
		return
	}
	res, err := h.service.Priorities(c.Request.Context(), userID)
	if Respond(c, err) {
		return
	}
	response.OK(c, res)
}

// SetPriority godoc
// @Summary      Cambiar la prioridad de un criterio
// @Tags         fit
// @Accept       json
// @Security     BearerAuth
// @Param        body  body  models.SetPriorityRequest  true  "Prioridad"
// @Success      204
// @Router       /me/profile/priorities [put]
func (h *FitHandler) SetPriority(c *gin.Context) {
	userID, ok := RequireUserID(c, "fit.set_priority")
	if !ok {
		return
	}
	var req models.SetPriorityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("fit.set_priority", "fit.invalid_body", err.Error()))
		return
	}
	if err := h.service.SetPriority(c.Request.Context(), userID, req); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ResetPriorities godoc
// @Summary      Restablecer las prioridades a las de serie
// @Tags         fit
// @Security     BearerAuth
// @Success      204
// @Router       /me/profile/priorities [delete]
func (h *FitHandler) ResetPriorities(c *gin.Context) {
	userID, ok := RequireUserID(c, "fit.reset_priorities")
	if !ok {
		return
	}
	if err := h.service.ResetPriorities(c.Request.Context(), userID); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}
