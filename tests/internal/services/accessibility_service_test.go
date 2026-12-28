package services_test

import (
	"testing"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/models"
	"accesspath/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// defaultThresholds usa los valores por defecto del paquete config, que es lo
// que la app carga si no hay archivo JSON externo. Asi los tests son
// deterministas y reproducen exactamente el comportamiento en runtime.
func defaultThresholds() *config.AccessibilityThresholds {
	return &config.AccessibilityThresholds{
		ConfidenceMin: 1,
		ConsensoSi:    0.60,
		ConsensoNo:    0.40,
		CalBuena:      4.0,
		CalRegular:    2.5,

		UmbralFavorable:    0.60,
		UmbralDesfavorable: 0.60,
		Selection: config.AccessibilitySelection{
			RelevanceMatch:   1.0,
			RelevanceNoMatch: 0.4,
			ConflictBonus:    0.5,
			TopK:             3,
		},
	}
}

func ptrFloat(v float64) *float64 { return &v }

func newSvc(t *testing.T) services.AccessibilityService {
	t.Helper()
	return services.NewAccessibilityService(defaultThresholds())
}

// baseRow devuelve una fila neutra: counts=0, sin quality, sin fecha. Los tests
// modifican solo los campos que les interesan.
func baseRow() models.CriterionAggRow {
	return models.CriterionAggRow{
		PlaceID:       1,
		DimensionID:   10,
		DimensionKey:  "mobility",
		DimensionName: "Movilidad",
		CriterionID:   100,
		CriterionKey:  "ramp",
		Prompt:        "Tiene rampa?",
		IsBlocking:    true,
		ProfileTags:   []string{"silla"},
	}
}

// rowOf crea una fila con recuentos por resultado.
func rowOf(fav, par, des int) models.CriterionAggRow {
	r := baseRow()
	r.NFavorable, r.NParcial, r.NDesfavorable = fav, par, des
	return r
}

// --- DeriveCriterion -------------------------------------------------------

func TestDeriveCriterion_NoDataWhenNothingDefined(t *testing.T) {
	r := rowOf(0, 0, 0)
	r.NUnsure = 7 // "no lo se" no cuenta como dato
	cs := newSvc(t).DeriveCriterion(r)
	assert.Equal(t, models.StateNoData, cs.State)
	assert.False(t, cs.Conflict)
}

func TestDeriveCriterion_Thresholds(t *testing.T) {
	cases := []struct {
		name         string
		fav, par, de int
		state        models.AccessibilityState
		conflict     bool
	}{
		{"una favorable es verde", 1, 0, 0, models.StateGreen, false},
		{"una desfavorable es rojo", 0, 0, 1, models.StateRed, false},
		{"una parcial es amarillo", 0, 1, 0, models.StateYellow, false},
		{"60 % favorables es verde (limite)", 3, 1, 1, models.StateGreen, false},
		{"59 % favorables no llega (hay desfavorables: conflicto)", 10, 4, 3, models.StateYellow, true}, // 10/17 = 58,8 %
		{"60 % desfavorables es rojo (limite)", 1, 1, 3, models.StateRed, false},
		{"mayoria parcial con favorables y desfavorables: conflicto", 1, 5, 1, models.StateYellow, true},
		{"empate favorable/desfavorable: conflicto", 2, 0, 2, models.StateYellow, true},
		{"favorables y desfavorables sin mayoria: conflicto", 4, 2, 4, models.StateYellow, true},
		{"parciales sin desfavorables: amarillo sin conflicto", 2, 4, 0, models.StateYellow, false},
		{"favorable gana aunque haya desfavorables", 6, 0, 4, models.StateGreen, false},
		{"verde prevalece si ambos umbrales se cumplieran (no puede)", 6, 0, 4, models.StateGreen, false},
	}
	svc := newSvc(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs := svc.DeriveCriterion(rowOf(c.fav, c.par, c.de))
			assert.Equal(t, c.state, cs.State)
			assert.Equal(t, c.conflict, cs.Conflict)
		})
	}
}

func TestDeriveCriterion_PositiveAnswersWithoutQualityCanBeGreen(t *testing.T) {
	// aseos.existe "Si, hay aseo adaptado": exists=true, calidad NULL => favorable.
	r := rowOf(3, 0, 0)
	r.NYes = 3
	r.QualityP50 = nil
	assert.Equal(t, models.StateGreen, newSvc(t).DeriveCriterion(r).State)
}

func TestDeriveCriterion_ExistsFalseCanBeFavorable(t *testing.T) {
	// movilidad_interior.desnivel "Todo a un mismo nivel": exists=false pero
	// favorable => verde, no rojo.
	r := rowOf(4, 0, 0)
	r.NNo = 4
	cs := newSvc(t).DeriveCriterion(r)
	assert.Equal(t, models.StateGreen, cs.State)
	assert.Equal(t, 4, cs.NNo, "n_no conserva su significado para clientes antiguos")
}

func TestDeriveCriterion_KeepsLegacyCountsAndQuality(t *testing.T) {
	r := rowOf(2, 1, 0)
	r.NYes, r.NNo, r.NUnsure = 3, 0, 2
	r.QualityP50 = ptrFloat(4.5)
	cs := newSvc(t).DeriveCriterion(r)
	assert.Equal(t, 3, cs.NYes)
	assert.Equal(t, 2, cs.NUnsure)
	require.NotNil(t, cs.QualityP50)
	assert.Equal(t, 4.5, *cs.QualityP50)
	assert.Equal(t, 2, cs.NFavorable)
	assert.Equal(t, 1, cs.NParcial)
}

func TestDeriveCriterion_ConfidenceCounts(t *testing.T) {
	r := rowOf(3, 1, 1)
	r.NUnsure = 2
	cs := newSvc(t).DeriveCriterion(r)
	assert.Equal(t, 5, cs.Confidence.NDefined)
	assert.Equal(t, 2, cs.Confidence.NUnsure)
	assert.Equal(t, "high", cs.Confidence.Level)
}

func TestConfidence_Levels(t *testing.T) {
	svc := newSvc(t)
	assert.Equal(t, "none", svc.DeriveCriterion(rowOf(0, 0, 0)).Confidence.Level)
	assert.Equal(t, "low", svc.DeriveCriterion(rowOf(1, 0, 0)).Confidence.Level)
	assert.Equal(t, "medium", svc.DeriveCriterion(rowOf(1, 1, 0)).Confidence.Level)
	assert.Equal(t, "high", svc.DeriveCriterion(rowOf(5, 0, 0)).Confidence.Level)
	r := rowOf(1, 0, 0)
	r.NPhotos = 1
	cs := svc.DeriveCriterion(r)
	assert.Equal(t, "medium", cs.Confidence.Level, "una foto sube la confianza")
	assert.InDelta(t, 1.0, cs.Confidence.PhotoRatio, 0.001)
}

func TestConfidence_PreservesLastContributionAt(t *testing.T) {
	now := time.Now()
	r := rowOf(5, 0, 0)
	r.LastContributionAt = &now
	cs := newSvc(t).DeriveCriterion(r)
	require.NotNil(t, cs.Confidence.LastContributionAt)
	assert.True(t, cs.Confidence.LastContributionAt.Equal(now))
}

// --- BuildDimensions / rollup ---------------------------------------------

func rowFor(dim, crit int64, blocking bool, fav, par, des int) models.CriterionAggRow {
	r := rowOf(fav, par, des)
	r.DimensionID = dim
	r.CriterionID = crit
	r.IsBlocking = blocking
	return r
}

func TestBuildDimensions_GroupsByDimension(t *testing.T) {
	dims := newSvc(t).BuildDimensions([]models.CriterionAggRow{
		rowFor(10, 100, true, 0, 0, 0), rowFor(10, 101, true, 1, 0, 0), rowFor(20, 200, true, 1, 0, 0),
	})
	require.Len(t, dims, 2)
	assert.Len(t, dims[0].Criteria, 2)
	assert.Len(t, dims[1].Criteria, 1)
}

func TestBuildDimensions_RollupIsWorstBlocking(t *testing.T) {
	dims := newSvc(t).BuildDimensions([]models.CriterionAggRow{
		rowFor(10, 100, true, 0, 0, 9), // rojo
		rowFor(10, 101, true, 10, 0, 0),
		rowFor(10, 102, false, 1, 0, 0),
	})
	assert.Equal(t, models.StateRed, dims[0].State)
}

func TestBuildDimensions_RollupFallsBackToAllWhenNoBlockingWithData(t *testing.T) {
	dims := newSvc(t).BuildDimensions([]models.CriterionAggRow{
		rowFor(10, 100, true, 0, 0, 0),  // bloqueante sin datos
		rowFor(10, 101, false, 0, 1, 0), // amarillo
		rowFor(10, 102, false, 10, 0, 0),
	})
	assert.Equal(t, models.StateYellow, dims[0].State)
}

func TestBuildDimensions_NoDataAndConflictPropagation(t *testing.T) {
	svc := newSvc(t)
	assert.Equal(t, models.StateNoData, svc.BuildDimensions([]models.CriterionAggRow{rowFor(10, 100, true, 0, 0, 0)})[0].State)
	dims := svc.BuildDimensions([]models.CriterionAggRow{rowFor(10, 100, true, 2, 0, 2)})
	assert.True(t, dims[0].Conflict)
	assert.Empty(t, svc.BuildDimensions(nil))
}

func TestOverallState(t *testing.T) {
	svc := newSvc(t)
	assert.Equal(t, models.StateNoData, svc.OverallState(nil))
	dims := []models.DimensionScore{{State: models.StateGreen}, {State: models.StateNoData}, {State: models.StateYellow}}
	assert.Equal(t, models.StateYellow, svc.OverallState(dims))
	dims = append(dims, models.DimensionScore{State: models.StateRed})
	assert.Equal(t, models.StateRed, svc.OverallState(dims))
}

func TestBuildPlaceAccessibility_PopulatesOverallState(t *testing.T) {
	pa := newSvc(t).BuildPlaceAccessibility([]models.CriterionAggRow{
		rowFor(10, 100, true, 8, 0, 0), rowFor(20, 200, true, 0, 0, 1),
	})
	assert.Equal(t, models.StateRed, pa.OverallState)
	assert.Len(t, pa.Dimensions, 2)
}
