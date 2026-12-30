package handlers

import (
	"accesspath/internal/repositories"
	"accesspath/pkg/limits"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

// SitemapHandler expone los lugares indexables para el sitemap de la web.
type SitemapHandler struct {
	repo repositories.SitemapRepository
}

func NewSitemapHandler(repo repositories.SitemapRepository) *SitemapHandler {
	return &SitemapHandler{repo: repo}
}

// List godoc
// @Summary      Lugares indexables (sitemap)
// @Description  Solo lugares verificados con datos reales de accesibilidad. Pensado para generar sitemap.xml.
// @Tags         places
// @Produce      json
// @Param        limit   query  int  false  "Máximo (por defecto 1000, máx. 5000)"
// @Param        offset  query  int  false  "Desplazamiento (mejor after_id)"
// @Param        after_id  query  int  false  "Id del ultimo lugar recibido"
// @Success      200  {object}  map[string][]repositories.SitemapEntry
// @Router       /places/sitemap [get]
func (h *SitemapHandler) List(c *gin.Context) {
	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), 1000), 1000, 1, 5000)
	offset := parseIntOrDefault(c.Query("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	afterID := int64(max(parseIntOrDefault(c.Query("after_id"), 0), 0))
	out, err := h.repo.List(c.Request.Context(), limit, offset, afterID)
	if Respond(c, err) {
		return
	}
	if out == nil {
		out = []repositories.SitemapEntry{}
	}
	c.Header("Cache-Control", "public, max-age=300")
	response.OK(c, out)
}
