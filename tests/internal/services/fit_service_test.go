package services_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fc(key, level string, fav, par, des int) services.FitCriterion {
	return services.FitCriterion{
		Key: key, Prompt: key, Level: level, Applicable: true,
		Row: models.CriterionAggRow{CriterionKey: key, NFavorable: fav, NParcial: par, NDesfavorable: des},
	}
}

func fitOf(crits ...services.FitCriterion) models.FitResult {
	return services.ComputeFit(services.NewAccessibilityService(defaultThresholds()), crits)
}

const (
	ess  = models.LevelEssential
	pref = models.LevelPreferred
)

func TestComputeFit_RulesInOrder(t *testing.T) {
	cases := []struct {
		name  string
		crits []services.FitCriterion
		want  string
	}{
		{"imprescindible en rojo: No encaja aunque falten otros datos",
			[]services.FitCriterion{fc("a", ess, 0, 0, 3), fc("b", ess, 0, 0, 0)}, models.FitNoEncaja},
		{"imprescindible sin datos: Faltan datos (aunque todo lo demas sea verde)",
			[]services.FitCriterion{fc("a", ess, 3, 0, 0), fc("b", ess, 0, 0, 0), fc("c", pref, 3, 0, 0)}, models.FitFaltanDatos},
		{"imprescindible en amarillo: Con reservas",
			[]services.FitCriterion{fc("a", ess, 0, 3, 0), fc("b", ess, 3, 0, 0)}, models.FitConReservas},
		{"preferible en rojo: Con reservas",
			[]services.FitCriterion{fc("a", ess, 3, 0, 0), fc("b", pref, 0, 0, 3)}, models.FitConReservas},
		{"preferible en amarillo: Con reservas",
			[]services.FitCriterion{fc("a", ess, 3, 0, 0), fc("b", pref, 0, 3, 0)}, models.FitConReservas},
		{"todo verde: Encaja contigo",
			[]services.FitCriterion{fc("a", ess, 3, 0, 0), fc("b", pref, 3, 0, 0)}, models.FitEncaja},
		{"preferible sin datos no cambia el resultado",
			[]services.FitCriterion{fc("a", ess, 3, 0, 0), fc("b", pref, 0, 0, 0)}, models.FitEncaja},
		{"sin imprescindibles y sin ningun dato: Faltan datos (nunca apto)",
			[]services.FitCriterion{fc("b", pref, 0, 0, 0), fc("c", pref, 0, 0, 0)}, models.FitFaltanDatos},
		{"sin criterios: Faltan datos", nil, models.FitFaltanDatos},
		{"sin imprescindibles pero con un preferible verde: Encaja contigo",
			[]services.FitCriterion{fc("b", pref, 3, 0, 0), fc("c", pref, 0, 0, 0)}, models.FitEncaja},
		{"rojo imprescindible gana a amarillo preferible",
			[]services.FitCriterion{fc("a", ess, 0, 0, 2), fc("b", pref, 0, 2, 0)}, models.FitNoEncaja},
		{"desfavorable y favorable sin mayoria (conflicto) en imprescindible: reservas",
			[]services.FitCriterion{fc("a", ess, 2, 0, 2)}, models.FitConReservas},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := fitOf(c.crits...)
			assert.Equal(t, c.want, r.Result)
			assert.NotEmpty(t, r.Label)
			assert.Contains(t, r.Disclaimer, "Según lo que cuenta la comunidad")
			assert.True(t, r.Available)
		})
	}
}

func TestComputeFit_ReasonsAndConfirmations(t *testing.T) {
	last := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	a := fc("a", ess, 4, 0, 0)
	a.Row.LastContributionAt = &last
	older := last.AddDate(0, -3, 0)
	b := fc("b", pref, 0, 0, 3)
	b.Row.LastContributionAt = &older
	c := fc("c", pref, 0, 0, 0)

	r := fitOf(a, b, c)
	assert.Equal(t, models.FitConReservas, r.Result)
	require.Len(t, r.Met, 1)
	require.Len(t, r.Failed, 1)
	require.Len(t, r.Unconfirmed, 1)
	assert.Equal(t, "c", r.Unconfirmed[0].CriterionKey)
	assert.Equal(t, 4, r.Confirmations, "mayor numero de respuestas definidas entre los criterios con datos")
	require.NotNil(t, r.LastDataAt)
	assert.True(t, r.LastDataAt.Equal(last), "fecha del dato mas reciente")
}

func TestComputeFit_NotApplicableDependentIsNotMissingData(t *testing.T) {
	lift := fc("movilidad_interior.ascensor", ess, 0, 0, 0)
	lift.Applicable = false // local sin desniveles
	r := fitOf(fc("acceso.entrada", ess, 3, 0, 0), lift)
	assert.Equal(t, models.FitEncaja, r.Result, "un dependiente que no aplica no cuenta como falta de datos")
	require.Len(t, r.NotApplicable, 1)
	assert.Empty(t, r.Unconfirmed)
}

// --- Con base de datos: perfil, consentimiento, prioridades, privacidad -------

func newFitSvc(t *testing.T) (services.FitService, *repositories.Repositories, services.ProfileService) {
	p := dbPool(t)
	r := repositories.New(p)
	acc := services.NewAccessibilityService(defaultThresholds())
	needs := config.LoadNeedsConfig("/no/existe") // valores por defecto de la propuesta
	svc := services.NewFitService(acc, defaultThresholds(), needs, r.Catalog, r.Place, r.Profile, r.Fit)
	return svc, r, services.NewProfileService(p, r.Profile)
}

func setCache(t *testing.T, key string, placeID int64, fav, par, des, yes, no int) {
	p := dbPool(t)
	var cid int64
	require.NoError(t, p.QueryRow(context.Background(), `SELECT id FROM criterion WHERE key=$1`, key).Scan(&cid))
	_, err := p.Exec(context.Background(),
		`INSERT INTO place_criterion_cache(place_id,criterion_id,n_favorable,n_parcial,n_desfavorable,n_yes,n_no,last_contribution_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
		 ON CONFLICT (place_id,criterion_id) DO UPDATE SET n_favorable=$3,n_parcial=$4,n_desfavorable=$5,n_yes=$6,n_no=$7`,
		placeID, cid, fav, par, des, yes, no)
	require.NoError(t, err)
}

func TestFit_RequiresConsentAndProfile(t *testing.T) {
	svc, _, profile := newFitSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()

	res, err := svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.False(t, res.Available)
	assert.Equal(t, "no_consent", res.Reason)
	assert.Empty(t, res.Result, "sin consentimiento no se calcula nada")

	_, err = profile.Set(ctx, uid, models.ProfileRequest{Needs: []string{"silla"}, Consent: true})
	require.NoError(t, err)
	res, err = svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.True(t, res.Available)
	assert.Equal(t, models.FitFaltanDatos, res.Result, "sin datos nunca es apto")

	// Retirar el consentimiento vuelve a ocultarlo.
	require.NoError(t, profile.Delete(ctx, uid))
	res, err = svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.False(t, res.Available)
}

func TestFit_SillaEndToEndDependenciesAndPriorities(t *testing.T) {
	svc, _, profile := newFitSvc(t)
	uid, other, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	_, err := profile.Set(ctx, uid, models.ProfileRequest{Needs: []string{"silla"}, Consent: true})
	require.NoError(t, err)

	// Imprescindibles de "silla" en verde...
	setCache(t, "acceso.entrada", pid, 3, 0, 0, 3, 0)
	setCache(t, "acceso.puerta", pid, 3, 0, 0, 3, 0)
	setCache(t, "movilidad_interior.circulacion", pid, 3, 0, 0, 3, 0)
	setCache(t, "aseos.existe", pid, 3, 0, 0, 3, 0)
	res, err := svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.Equal(t, models.FitEncaja, res.Result)
	assert.Equal(t, 3, res.Confirmations)

	// ...un aseo que no existe lo cambia a No encaja, y el desnivel/ascensor no
	// aplica en un local a un solo nivel (exists=false, favorable).
	setCache(t, "aseos.existe", pid, 0, 0, 3, 0, 3)
	setCache(t, "movilidad_interior.desnivel", pid, 3, 0, 0, 0, 3)
	res, err = svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.Equal(t, models.FitNoEncaja, res.Result)

	// Marcar el aseo como "no me afecta" lo excluye.
	require.NoError(t, svc.SetPriority(ctx, uid, models.SetPriorityRequest{CriterionKey: "aseos.existe", Level: "no_afecta"}))
	res, err = svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.Equal(t, models.FitEncaja, res.Result)

	// El ascensor como imprescindible no pide datos si no hay desniveles.
	require.NoError(t, svc.SetPriority(ctx, uid, models.SetPriorityRequest{CriterionKey: "movilidad_interior.ascensor", Level: "imprescindible"}))
	res, err = svc.ForPlace(ctx, uid, pid)
	require.NoError(t, err)
	assert.Equal(t, models.FitEncaja, res.Result, "ascensor no aplica en un local sin desniveles")
	found := false
	for _, it := range res.NotApplicable {
		found = found || it.CriterionKey == "movilidad_interior.ascensor"
	}
	assert.True(t, found)

	// Las prioridades son personales: otra persona no las ve ni se ve afectada.
	_, err = svc.Priorities(ctx, other)
	assert.ErrorIs(t, err, services.ErrFitConsentRequired)

	list, err := svc.Priorities(ctx, uid)
	require.NoError(t, err)
	custom := 0
	for _, it := range list.Items {
		if it.Custom {
			custom++
		}
	}
	assert.Equal(t, 2, custom)

	// Restablecer vuelve a las de serie (aseo imprescindible otra vez).
	require.NoError(t, svc.ResetPriorities(ctx, uid))
	res, _ = svc.ForPlace(ctx, uid, pid)
	assert.Equal(t, models.FitNoEncaja, res.Result)

	// Retirar el consentimiento borra las prioridades.
	require.NoError(t, svc.SetPriority(ctx, uid, models.SetPriorityRequest{CriterionKey: "aseos.existe", Level: "no_afecta"}))
	require.NoError(t, profile.Delete(ctx, uid))
	var n int
	require.NoError(t, dbPool(t).QueryRow(ctx, `SELECT COUNT(*) FROM user_need_priority WHERE user_id=$1`, uid).Scan(&n))
	assert.Equal(t, 0, n, "las prioridades se borran al retirar el consentimiento")
	assert.ErrorIs(t, svc.SetPriority(ctx, uid, models.SetPriorityRequest{CriterionKey: "aseos.existe", Level: "preferible"}), services.ErrFitConsentRequired)
}

func TestFit_BatchForListsAndLimit(t *testing.T) {
	svc, _, profile := newFitSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	_, err := profile.Set(ctx, uid, models.ProfileRequest{Needs: []string{"ceguera"}, Consent: true})
	require.NoError(t, err)
	setCache(t, "ceguera.perro_guia", pid, 2, 0, 0, 2, 0)

	got, err := svc.ForPlaces(ctx, uid, []int64{pid, pid + 100000})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, models.FitEncaja, got[0].Result)
	assert.Equal(t, models.FitFaltanDatos, got[1].Result)

	ids := make([]int64, 101)
	_, err = svc.ForPlaces(ctx, uid, ids)
	assert.Error(t, err, fmt.Sprintf("maximo %d lugares", services.MaxFitPlaces))
}

func TestComputeFit_FillsShortLabelAndNewLabel(t *testing.T) {
	c := services.FitCriterion{
		Key: "aseos.espacio_giro", Prompt: "¿Cabe giro?",
		Level: ess, Applicable: true,
		Row: models.CriterionAggRow{CriterionKey: "aseos.espacio_giro", ShortLabel: "Giro con silla", NParcial: 3},
	}
	res := fitOf(c)
	assert.Equal(t, models.FitConReservas, res.Result)
	assert.Equal(t, "Encaja con salvedades", res.Label)
	require.Len(t, res.Reservations, 1)
	assert.Equal(t, "Giro con silla", res.Reservations[0].ShortLabel)
}
