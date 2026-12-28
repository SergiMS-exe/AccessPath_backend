package repositories

import (
	"fmt"
	"strings"

	"accesspath/internal/models"
)

// criteriaConditions devuelve condiciones SQL (cada una empieza por " AND ")
// para filtrar lugares (alias p) por categoria y por estado de criterios, y los
// argumentos que usan, numerados a partir de len(args)+1. Todo va parametrizado:
// las claves de criterio y categorias nunca se concatenan en el SQL.
//
// Un criterio "cumple" si su estado es VERDE (con "incluir parciales", verde o
// amarillo). El estado se calcula con las MISMAS reglas que
// AccessibilityService.DeriveCriterion, sobre respuestas definidas
// (favorable + parcial + desfavorable):
//
//	verde    : favorables*100 >= umbral_favorable*definidas
//	rojo     : no verde y desfavorables*100 >= umbral_desfavorable*definidas
//	amarillo : el resto con datos
//	gris     : sin definidas -> nunca cumple
//
// "Solo datos confirmados" exige ademas un minimo de respuestas definidas y que
// la ultima sea reciente.
func criteriaConditions(f *models.CriteriaFilter, args []any) (string, []any) {
	if f == nil {
		return "", args
	}
	var b strings.Builder
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if len(f.Categories) > 0 {
		fmt.Fprintf(&b, " AND p.category = ANY(%s::text[])", add(f.Categories))
	}

	if len(f.Groups) > 0 {
		fav := add(f.FavorablePct) + "::int"
		var des string
		if f.IncludePartial {
			des = add(f.DesfavorablePct) + "::int" // solo se numera si el SQL lo usa
		}
		var minDef, maxAge string
		if f.ConfirmedOnly {
			minDef = add(f.MinDefined) + "::int"
			maxAge = add(f.MaxAgeDays) + "::int"
		}
		for _, group := range f.Groups {
			var ors []string
			for _, key := range group {
				cond := fmt.Sprintf(`EXISTS (
		   SELECT 1 FROM place_criterion_cache pcc
		   JOIN criterion c ON c.id = pcc.criterion_id
		   WHERE pcc.place_id = p.id AND c.key = %s::text AND c.active = TRUE
		     AND (pcc.n_favorable + pcc.n_parcial + pcc.n_desfavorable) > 0`, add(key))
				if f.IncludePartial {
					// verde o amarillo = todo menos rojo.
					cond += fmt.Sprintf(`
		     AND NOT (pcc.n_favorable * 100 < %[1]s * (pcc.n_favorable + pcc.n_parcial + pcc.n_desfavorable)
		              AND pcc.n_desfavorable * 100 >= %[2]s * (pcc.n_favorable + pcc.n_parcial + pcc.n_desfavorable))`, fav, des)
				} else {
					cond += fmt.Sprintf(`
		     AND pcc.n_favorable * 100 >= %s * (pcc.n_favorable + pcc.n_parcial + pcc.n_desfavorable)`, fav)
				}
				if f.ConfirmedOnly {
					cond += fmt.Sprintf(`
		     AND (pcc.n_favorable + pcc.n_parcial + pcc.n_desfavorable) >= %s
		     AND pcc.last_contribution_at >= NOW() - make_interval(days => %s)`, minDef, maxAge)
				}
				cond += ")"
				ors = append(ors, cond)
			}
			fmt.Fprintf(&b, "\n		   AND (%s)", strings.Join(ors, " OR "))
		}
	}
	return b.String(), args
}
