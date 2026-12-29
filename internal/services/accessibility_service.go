package services

import (
	"accesspath/internal/config"
	"accesspath/internal/models"
)

// AccessibilityService deriva estado (semaforo) y confianza a partir de los
// conteos del cache. Logica pura; umbrales desde config externo (nunca inline).
type AccessibilityService interface {
	DeriveCriterion(row models.CriterionAggRow) models.CriterionScore
	BuildDimensions(rows []models.CriterionAggRow) []models.DimensionScore
	OverallState(dims []models.DimensionScore) models.AccessibilityState
	BuildPlaceAccessibility(rows []models.CriterionAggRow) models.PlaceAccessibility
}

type pgAccessibilityService struct {
	cfg *config.AccessibilityThresholds
}

func NewAccessibilityService(cfg *config.AccessibilityThresholds) AccessibilityService {
	return &pgAccessibilityService{cfg: cfg}
}

var _ AccessibilityService = (*pgAccessibilityService)(nil)

// severity ordena estados para el rollup (peor = mayor). NoData no participa.
func severity(s models.AccessibilityState) int {
	switch s {
	case models.StateRed:
		return 3
	case models.StateYellow:
		return 2
	case models.StateGreen:
		return 1
	default:
		return 0
	}
}

// DeriveCriterion calcula el semaforo de un criterio sobre las respuestas
// DEFINIDAS (favorable + parcial + desfavorable; "no lo se" no cuenta):
//   - verde    si >= umbral_favorable (60 %) son favorables;
//   - rojo     si >= umbral_desfavorable (60 %) son desfavorables;
//   - amarillo en el resto;
//   - gris     si no hay datos definidos.
//
// Conflict se marca cuando hay favorables y desfavorables y ninguno llega al
// umbral. El resultado de cada respuesta lo fija el catalogo (answer_option.
// outcome); aqui ya no se supone que "si" sea bueno.
func (s *pgAccessibilityService) DeriveCriterion(row models.CriterionAggRow) models.CriterionScore {
	t := s.cfg
	defined := row.NFavorable + row.NParcial + row.NDesfavorable

	cs := models.CriterionScore{
		CriterionID:          row.CriterionID,
		Key:                  row.CriterionKey,
		Prompt:               row.Prompt,
		ShortLabel:           row.ShortLabel,
		DependsOnCriterionID: row.DependsOnCriterionID,
		IsBlocking:           row.IsBlocking,
		ProfileTags:          row.ProfileTags,
		NYes:                 row.NYes,
		NNo:                  row.NNo,
		NUnsure:              row.NUnsure,
		QualityP50:           row.QualityP50,
		NFavorable:           row.NFavorable,
		NParcial:             row.NParcial,
		NDesfavorable:        row.NDesfavorable,
		Confidence:           s.confidence(row, defined),
	}

	if defined == 0 || defined < t.ConfidenceMin {
		cs.State = models.StateNoData
		return cs
	}

	fav := float64(row.NFavorable) / float64(defined)
	des := float64(row.NDesfavorable) / float64(defined)
	switch {
	case fav >= t.UmbralFavorable:
		cs.State = models.StateGreen
	case des >= t.UmbralDesfavorable:
		cs.State = models.StateRed
	default:
		cs.State = models.StateYellow
		cs.Conflict = row.NFavorable > 0 && row.NDesfavorable > 0
	}
	return cs
}

// confidence calcula el eje de confianza (no altera el color). La recencia
// (last_contribution_at) se expone como dato informativo, nunca como penalizacion.
func (s *pgAccessibilityService) confidence(row models.CriterionAggRow, defined int) models.Confidence {
	c := models.Confidence{
		NDefined:           defined,
		NUnsure:            row.NUnsure,
		LastContributionAt: row.LastContributionAt,
	}

	total := defined + row.NUnsure
	if total > 0 {
		c.PhotoRatio = float64(row.NPhotos) / float64(total)
	}

	switch {
	case defined == 0:
		c.Level = "none"
	case defined >= 5:
		c.Level = "high"
	case defined >= 2:
		c.Level = "medium"
	default:
		c.Level = "low"
	}
	// Una foto sube la confianza (no el estado).
	if c.PhotoRatio > 0 && c.Level == "low" {
		c.Level = "medium"
	}
	return c
}

// BuildDimensions agrupa las filas por dimension (ya vienen ordenadas), deriva
// cada criterio y hace el rollup por dimension.
func (s *pgAccessibilityService) BuildDimensions(rows []models.CriterionAggRow) []models.DimensionScore {
	dims := []models.DimensionScore{}
	index := map[int64]int{}

	for _, row := range rows {
		pos, ok := index[row.DimensionID]
		if !ok {
			pos = len(dims)
			index[row.DimensionID] = pos
			dims = append(dims, models.DimensionScore{
				DimensionID: row.DimensionID,
				Key:         row.DimensionKey,
				Name:        row.DimensionName,
				State:       models.StateNoData,
			})
		}
		dims[pos].Criteria = append(dims[pos].Criteria, s.DeriveCriterion(row))
	}

	for i := range dims {
		s.rollup(&dims[i])
	}
	return dims
}

// rollup fija el estado de la dimension: peor estado confirmado entre los
// criterios bloqueantes con datos; si no hay bloqueantes con datos, entre todos
// los criterios con datos. Los criterios sin datos no arrastran a rojo.
func (s *pgAccessibilityService) rollup(dim *models.DimensionScore) {
	var withData, blocking []models.CriterionScore
	for _, cr := range dim.Criteria {
		if cr.State == models.StateNoData {
			continue
		}
		withData = append(withData, cr)
		if cr.IsBlocking {
			blocking = append(blocking, cr)
		}
	}
	if len(withData) == 0 {
		dim.State = models.StateNoData
		return
	}
	candidates := withData
	if len(blocking) > 0 {
		candidates = blocking
	}

	worst := models.StateGreen
	conflict := false
	for _, cr := range candidates {
		if severity(cr.State) > severity(worst) {
			worst = cr.State
		}
		if cr.Conflict {
			conflict = true
		}
	}
	dim.State = worst
	dim.Conflict = conflict
}

// OverallState es el estado global del lugar (peor dimension con datos), para el
// color del marcador en el mapa.
func (s *pgAccessibilityService) OverallState(dims []models.DimensionScore) models.AccessibilityState {
	worst := models.StateNoData
	for _, d := range dims {
		if d.State == models.StateNoData {
			continue
		}
		if severity(d.State) > severity(worst) {
			worst = d.State
		}
	}
	return worst
}

// BuildPlaceAccessibility ensambla el bloque completo para el detalle.
func (s *pgAccessibilityService) BuildPlaceAccessibility(rows []models.CriterionAggRow) models.PlaceAccessibility {
	dims := s.BuildDimensions(rows)
	return models.PlaceAccessibility{
		Dimensions:   dims,
		OverallState: s.OverallState(dims),
	}
}

// Thresholds expone los umbrales cargados (los usan los filtros SQL para que
// coincidan con DeriveCriterion).
func (s *pgAccessibilityService) Thresholds() *config.AccessibilityThresholds { return s.cfg }
