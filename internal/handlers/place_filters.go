package handlers

import (
	"regexp"
	"strings"

	"accesspath/internal/models"
	"accesspath/pkg/apperr"

	"github.com/gin-gonic/gin"
)

var criterionKeyRe = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)
var categoryRe = regexp.MustCompile(`^[a-z_]+$`)

// maxFilterTokens acota la longitud de las listas de filtros de la URL.
const maxFilterTokens = 12

// parseCriteriaFilter lee los filtros publicos de una busqueda:
//
//	criteria=a.b,c.d|e.f   claves de criterio; "," = Y, "|" = O dentro de un grupo
//	include_partial=true   admite amarillo ademas de verde
//	confirmed_only=true    solo datos confirmados
//	category=cafe,hotel    categorias (O)
//
// Devuelve nil si no hay ningun filtro. Los valores se validan (formato) aqui y
// su existencia en el servicio. NUNCA se leen necesidades del usuario de la URL.
func parseCriteriaFilter(c *gin.Context, op string) (*models.CriteriaFilter, error) {
	f := &models.CriteriaFilter{
		IncludePartial: c.Query("include_partial") == "true",
		ConfirmedOnly:  c.Query("confirmed_only") == "true",
	}
	if raw := strings.TrimSpace(c.Query("criteria")); raw != "" {
		tokens := strings.Split(raw, ",")
		if len(tokens) > maxFilterTokens {
			return nil, apperr.BadRequest(op, "places.invalid_filter", "Demasiados filtros combinados.")
		}
		seen := map[string]bool{}
		for _, tok := range tokens {
			var group []string
			for _, key := range strings.Split(tok, "|") {
				key = strings.TrimSpace(key)
				if !criterionKeyRe.MatchString(key) {
					return nil, apperr.BadRequest(op, "places.invalid_filter", "Criterio no válido.")
				}
				group = append(group, key)
			}
			id := strings.Join(group, "|")
			if len(group) == 0 || seen[id] {
				continue
			}
			seen[id] = true
			f.Groups = append(f.Groups, group)
		}
	}
	if raw := strings.TrimSpace(c.Query("category")); raw != "" {
		for _, cat := range strings.Split(raw, ",") {
			cat = strings.ToLower(strings.TrimSpace(cat))
			if !categoryRe.MatchString(cat) {
				return nil, apperr.BadRequest(op, "places.invalid_filter", "Categoría no válida.")
			}
			f.Categories = append(f.Categories, cat)
		}
	}
	if !f.Active() {
		return nil, nil
	}
	return f, nil
}
