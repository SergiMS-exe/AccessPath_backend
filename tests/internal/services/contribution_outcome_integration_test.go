package services_test

import (
	"context"
	"testing"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func optionID(t *testing.T, r *repositories.Repositories, ctxKey, label string) (crit, opt int64) {
	t.Helper()
	cat, err := r.Catalog.GetCatalog(context.Background())
	require.NoError(t, err)
	for _, d := range cat {
		for _, c := range d.Criteria {
			if c.Key != ctxKey {
				continue
			}
			for _, o := range c.Options {
				if o.Label == label {
					return c.ID, o.ID
				}
			}
		}
	}
	t.Fatalf("opcion no encontrada: %s / %s", ctxKey, label)
	return
}

func TestContribution_OutcomeCopiedAndCacheCountsAndEditing(t *testing.T) {
	p := dbPool(t)
	uid, other, pid := seedUserAndPlace(t, p)
	r := repositories.New(p)
	acc := services.NewAccessibilityService(defaultThresholds())
	svc := services.NewContributionService(p, r.Contribution, r.Submission, r.Catalog, r.Place, acc)
	ctx := context.Background()

	crit, same := optionID(t, r, "movilidad_interior.desnivel", "Todo a un mismo nivel")
	_, steps := optionID(t, r, "movilidad_interior.desnivel", "Hay escalones que no se pueden salvar")

	res, err := svc.Create(ctx, uid, models.ContributionRequest{PlaceID: pid, CriterionID: crit, AnswerOptionID: same})
	require.NoError(t, err)
	assert.Equal(t, models.StateGreen, res.Criterion.State, "exists=false pero favorable => verde, no rojo")
	assert.Equal(t, 1, res.Criterion.NFavorable)
	assert.Equal(t, 1, res.Criterion.NNo, "n_no conserva su significado")

	res, err = svc.Create(ctx, other, models.ContributionRequest{PlaceID: pid, CriterionID: crit, AnswerOptionID: steps})
	require.NoError(t, err)
	assert.Equal(t, models.StateYellow, res.Criterion.State, "1 favorable + 1 desfavorable: conflicto")
	assert.True(t, res.Criterion.Conflict)

	// Editar la propia respuesta actualiza el resultado copiado.
	res, err = svc.Create(ctx, other, models.ContributionRequest{PlaceID: pid, CriterionID: crit, AnswerOptionID: same})
	require.NoError(t, err)
	assert.Equal(t, models.StateGreen, res.Criterion.State)
	assert.Equal(t, 2, res.Criterion.NFavorable)
	assert.Equal(t, 0, res.Criterion.NDesfavorable)

	// Borrar recalcula.
	_, err = svc.Delete(ctx, other, *res.ContributionID)
	require.NoError(t, err)
	var fav int
	require.NoError(t, p.QueryRow(ctx, `SELECT n_favorable FROM place_criterion_cache WHERE place_id=$1 AND criterion_id=$2`, pid, crit).Scan(&fav))
	assert.Equal(t, 1, fav)
}
