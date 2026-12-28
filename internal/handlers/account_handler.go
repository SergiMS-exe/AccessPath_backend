package handlers

import (
	"net/http"
	"strconv"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/limits"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

// AccountHandler: borrado de cuenta, exportacion, alias, denuncias, bloqueos.
type AccountHandler struct {
	account services.AccountService
	mod     services.ModerationService
}

func NewAccountHandler(account services.AccountService, mod services.ModerationService) *AccountHandler {
	return &AccountHandler{account: account, mod: mod}
}

// DeleteAccount godoc
// @Summary      Eliminar mi cuenta
// @Description  Exige la contraseña. Elimina o anonimiza email, perfil, sesiones, guardados, comentarios y fotos (incluidos los ficheros de MinIO). Las respuestas de accesibilidad se conservan anonimizadas.
// @Tags         me
// @Security     BearerAuth
// @Accept       json
// @Param        body  body  models.DeleteAccountRequest  true  "Contraseña"
// @Success      204
// @Failure      401  {object}  map[string]string
// @Router       /me/account [delete]
func (h *AccountHandler) DeleteAccount(c *gin.Context) {
	userID, ok := RequireUserID(c, "account.delete")
	if !ok {
		return
	}
	var req models.DeleteAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("account.delete", "account.invalid_body", err.Error()))
		return
	}
	if err := h.account.Delete(c.Request.Context(), userID, req.Password); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// Export godoc
// @Summary      Exportar mis datos (JSON)
// @Tags         me
// @Security     BearerAuth
// @Produce      json
// @Success      200  {object}  repositories.AccountExport
// @Router       /me/export [get]
func (h *AccountHandler) Export(c *gin.Context) {
	userID, ok := RequireUserID(c, "account.export")
	if !ok {
		return
	}
	exp, err := h.account.Export(c.Request.Context(), userID)
	if Respond(c, err) {
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", `attachment; filename="accesspath-mis-datos.json"`)
	c.JSON(http.StatusOK, exp)
}

// SetAlias godoc
// @Summary      Cambiar mi alias
// @Tags         me
// @Security     BearerAuth
// @Accept       json
// @Param        body  body  models.AliasRequest  true  "Alias"
// @Success      204
// @Router       /me/alias [put]
func (h *AccountHandler) SetAlias(c *gin.Context) {
	userID, ok := RequireUserID(c, "account.alias")
	if !ok {
		return
	}
	var req models.AliasRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("account.alias", "account.invalid_body", err.Error()))
		return
	}
	if err := h.account.SetAlias(c.Request.Context(), userID, req.Alias); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// CreateReport godoc
// @Summary      Denunciar un comentario, foto o lugar
// @Tags         reports
// @Security     BearerAuth
// @Accept       json
// @Param        body  body  models.ReportRequest  true  "Denuncia"
// @Success      202
// @Router       /reports [post]
func (h *AccountHandler) CreateReport(c *gin.Context) {
	userID, ok := RequireUserID(c, "reports.create")
	if !ok {
		return
	}
	var req models.ReportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("reports.create", "reports.invalid_body", err.Error()))
		return
	}
	if err := h.mod.Report(c.Request.Context(), userID, req); Respond(c, err) {
		return
	}
	c.Status(http.StatusAccepted)
}

// Block godoc
// @Summary      Bloquear al autor de una valoración
// @Description  No se revela el identificador del usuario: se indica la valoración.
// @Tags         me
// @Security     BearerAuth
// @Accept       json
// @Param        body  body  models.BlockRequest  true  "Valoración"
// @Success      204
// @Router       /me/blocks [post]
func (h *AccountHandler) Block(c *gin.Context) {
	userID, ok := RequireUserID(c, "blocks.create")
	if !ok {
		return
	}
	var req models.BlockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("blocks.create", "blocks.invalid_body", err.Error()))
		return
	}
	if err := h.mod.Block(c.Request.Context(), userID, req.SubmissionID); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// Unblock godoc
// @Summary      Desbloquear a un usuario
// @Tags         me
// @Security     BearerAuth
// @Param        userId  path  int  true  "ID del usuario bloqueado (de GET /me/blocks)"
// @Success      204
// @Router       /me/blocks/{userId} [delete]
func (h *AccountHandler) Unblock(c *gin.Context) {
	userID, ok := RequireUserID(c, "blocks.delete")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("userId"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("blocks.delete", "blocks.invalid_id", "ID no válido"))
		return
	}
	if err := h.mod.Unblock(c.Request.Context(), userID, id); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ListBlocks godoc
// @Summary      Mis usuarios bloqueados
// @Tags         me
// @Security     BearerAuth
// @Produce      json
// @Success      200  {object}  map[string][]models.BlockedUser
// @Router       /me/blocks [get]
func (h *AccountHandler) ListBlocks(c *gin.Context) {
	userID, ok := RequireUserID(c, "blocks.list")
	if !ok {
		return
	}
	out, err := h.mod.ListBlocks(c.Request.Context(), userID)
	if Respond(c, err) {
		return
	}
	response.OK(c, out)
}

// --- Moderacion (solo rol moderador, comprobado en servidor) ---------------

func pageParams(c *gin.Context) (int, int) {
	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), 25), 25, 1, 100)
	offset := parseIntOrDefault(c.Query("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// ListReports godoc
// @Summary      Cola de denuncias
// @Tags         moderation
// @Security     BearerAuth
// @Produce      json
// @Param        status  query  string  false  "open|resolved|dismissed"  default(open)
// @Success      200  {object}  map[string][]models.ReportView
// @Router       /moderation/reports [get]
func (h *AccountHandler) ListReports(c *gin.Context) {
	limit, offset := pageParams(c)
	out, err := h.mod.ListReports(c.Request.Context(), c.Query("status"), limit, offset)
	if Respond(c, err) {
		return
	}
	response.OK(c, out)
}

// ResolveReport godoc
// @Summary      Resolver una denuncia (ocultar o descartar)
// @Tags         moderation
// @Security     BearerAuth
// @Accept       json
// @Param        id    path  int  true  "ID de la denuncia"
// @Param        body  body  models.ResolveReportRequest  true  "Acción"
// @Success      204
// @Router       /moderation/reports/{id}/resolve [post]
func (h *AccountHandler) ResolveReport(c *gin.Context) {
	modID, ok := RequireUserID(c, "moderation.resolve")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("moderation.resolve", "moderation.invalid_id", "ID no válido"))
		return
	}
	var req models.ResolveReportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("moderation.resolve", "moderation.invalid_body", err.Error()))
		return
	}
	if err := h.mod.ResolveReport(c.Request.Context(), modID, id, req); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// PendingPlaces godoc
// @Summary      Lugares pendientes de verificar
// @Tags         moderation
// @Security     BearerAuth
// @Produce      json
// @Success      200  {object}  map[string][]models.PendingPlace
// @Router       /moderation/places [get]
func (h *AccountHandler) PendingPlaces(c *gin.Context) {
	limit, offset := pageParams(c)
	out, err := h.mod.ListPendingPlaces(c.Request.Context(), limit, offset)
	if Respond(c, err) {
		return
	}
	response.OK(c, out)
}

// DecidePlace godoc
// @Summary      Verificar o rechazar un lugar pendiente
// @Tags         moderation
// @Security     BearerAuth
// @Accept       json
// @Param        id    path  int  true  "ID del lugar"
// @Param        body  body  models.PlaceDecisionRequest  true  "Decisión"
// @Success      204
// @Router       /moderation/places/{id}/decision [post]
func (h *AccountHandler) DecidePlace(c *gin.Context) {
	modID, ok := RequireUserID(c, "moderation.place")
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("moderation.place", "moderation.invalid_id", "ID no válido"))
		return
	}
	var req models.PlaceDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("moderation.place", "moderation.invalid_body", err.Error()))
		return
	}
	if err := h.mod.DecidePlace(c.Request.Context(), modID, id, req); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ModerationLog godoc
// @Summary      Registro de decisiones de moderación
// @Tags         moderation
// @Security     BearerAuth
// @Produce      json
// @Success      200  {object}  map[string][]models.ModerationActionView
// @Router       /moderation/log [get]
func (h *AccountHandler) ModerationLog(c *gin.Context) {
	limit, offset := pageParams(c)
	out, err := h.mod.ListActions(c.Request.Context(), limit, offset)
	if Respond(c, err) {
		return
	}
	response.OK(c, out)
}
