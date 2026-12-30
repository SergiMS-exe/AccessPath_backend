package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"accesspath/internal/middleware"
	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/limits"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

type SubmissionHandler struct {
	service services.SubmissionService
}

func NewSubmissionHandler(service services.SubmissionService) *SubmissionHandler {
	return &SubmissionHandler{service: service}
}

// GetByPlace godoc
// @Summary      Comentarios y fotos de un lugar
// @Description  "Que cuenta la gente": submissions (comentario + fotos), de la mas reciente a la mas antigua. Hay mas paginas mientras lleguen `limit` elementos.
// @Tags         submissions
// @Produce      json
// @Param        id         path   int  true   "ID del lugar"
// @Param        limit      query  int  false  "Tamano de pagina (max. 50). Sin el, hasta 200 (apps antiguas)"
// @Param        before_id  query  int  false  "Id de la ultima valoracion recibida, para pedir las siguientes"
// @Success      200  {object}  map[string][]models.SubmissionWithDetails
// @Router       /places/{id}/submissions [get]
func (h *SubmissionHandler) GetByPlace(c *gin.Context) {
	placeID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("submissions.get", "places.invalid_id",
			"Invalid place ID"))
		return
	}
	viewerID, _ := middleware.UserID(c)
	page := models.SubmissionPage{Limit: limits.MaxSubmissionsLegacy}
	if raw := c.Query("before_id"); raw != "" {
		page.BeforeID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || page.BeforeID <= 0 {
			Respond(c, apperr.Validation("submissions.get", "before_id", "debe ser un id valido"))
			return
		}
	}
	if page.BeforeID > 0 || c.Query("limit") != "" {
		page.Limit = parseSubmissionsLimit(c, "limit")
	}
	submissions, err := h.service.GetPage(c.Request.Context(), placeID, viewerID, page)
	if Respond(c, err) {
		return
	}
	response.OK(c, submissions)
}

// parseSubmissionsLimit lee el tamano de pagina de valoraciones de la query.
func parseSubmissionsLimit(c *gin.Context, param string) int {
	return limits.ClampInt(parseIntOrDefault(c.Query(param), limits.DefaultSubmissionsLimit),
		limits.DefaultSubmissionsLimit, 1, limits.MaxSubmissionsLimit)
}

// Save godoc
// @Summary      Guardar valoracion (comentario/fotos)
// @Description  get-or-create de la valoracion viva del usuario para el lugar; fija comentario y/o adjunta fotos. user_id del token.
// @Tags         submissions
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        body  body  models.SubmissionRequest  true  "Submission"
// @Success      200  {object}  map[string]models.Submission
// @Router       /submissions [put]
func (h *SubmissionHandler) Save(c *gin.Context) {
	userID, ok := RequireUserID(c, "submissions.save")
	if !ok {
		return
	}
	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limits.MaxSubmissionBodyBytes)
	}
	var req models.SubmissionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			Respond(c, apperr.New("submissions.save", "submissions.too_large",
				http.StatusRequestEntityTooLarge, "el cuerpo de la peticion es demasiado grande", err))
			return
		}
		Respond(c, apperr.BadRequest("submissions.save", "submissions.invalid_body", err.Error()))
		return
	}

	submission, err := h.service.Save(c.Request.Context(), userID, req)
	if Respond(c, err) {
		return
	}
	response.OK(c, submission)
}
