package services_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// trackingStore simula MinIO: registra subidas y borrados para comprobar que no
// quedan ficheros huerfanos.
type trackingStore struct {
	mu      sync.Mutex
	n       atomic.Int64
	objects map[string]bool
	deleted []string
}

func newTrackingStore() *trackingStore { return &trackingStore{objects: map[string]bool{}} }

func (t *trackingStore) Upload(context.Context, []byte) (string, string, error) {
	k := fmt.Sprintf("submissions/t-%d.jpg", t.n.Add(1))
	t.mu.Lock()
	t.objects[k] = true
	t.mu.Unlock()
	return "http://x/" + k, k, nil
}

func (t *trackingStore) Delete(_ context.Context, key string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.objects, key)
	t.deleted = append(t.deleted, key)
	return nil
}

func (t *trackingStore) live() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.objects)
}

func str(s string) *string { return &s }

func newExperienceSvc(t *testing.T) (services.SubmissionService, *trackingStore, *repositories.Repositories, services.ContributionService) {
	p := dbPool(t)
	r := repositories.New(p)
	store := newTrackingStore()
	svc := services.NewSubmissionService(p, r.Submission, r.Photo, store,
		services.WithAnswers(r.Contribution, r.Catalog, r.Place))
	contrib := services.NewContributionService(p, r.Contribution, r.Submission, r.Catalog, r.Place,
		services.NewAccessibilityService(defaultThresholds()))
	return svc, store, r, contrib
}

func TestExperience_OneOperationAnswersCommentPhotos(t *testing.T) {
	svc, store, r, _ := newExperienceSvc(t)
	p := dbPool(t)
	uid, _, pid := seedUserAndPlace(t, p)
	ctx := context.Background()
	img := tinyPNG(t)
	crit, opt := optionID(t, r, "acceso.entrada", "Entra sin escalón")

	got, err := svc.Save(ctx, uid, models.SubmissionRequest{
		PlaceID: pid,
		Comment: str("Muy buena entrada"),
		Answers: []models.AnswerInput{{CriterionID: crit, AnswerOptionID: opt}},
		Photos: []models.PhotoInput{
			{Data: img, ClientID: "c1", Label: str("entrada"), Description: str("Puerta principal")},
			{Data: img, ClientID: "c2", Label: str("aseo")},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, got.Comment)
	assert.Equal(t, "Muy buena entrada", *got.Comment)
	require.Len(t, got.Answers, 1)
	assert.Equal(t, "favorable", got.Answers[0].Outcome)
	require.Len(t, got.Photos, 2)

	// La foto de entrada se vincula a acceso.entrada; la de aseo queda sin vincular.
	var linked, unlinked int
	for _, ph := range got.Photos {
		if ph.ContributionID != nil {
			linked++
			assert.Equal(t, "entrada", *ph.SuggestedSlot)
			assert.Equal(t, "Puerta principal", *ph.Description)
		} else {
			unlinked++
		}
	}
	assert.Equal(t, []int{1, 1}, []int{linked, unlinked})

	// photo_ratio: n_photos del criterio ya cuenta la foto.
	var nPhotos int
	require.NoError(t, p.QueryRow(ctx, `SELECT n_photos FROM place_criterion_cache WHERE place_id=$1 AND criterion_id=$2`, pid, crit).Scan(&nPhotos))
	assert.Equal(t, 1, nPhotos)

	// Responder DESPUES al aseo vincula la foto que esperaba.
	critA, optA := optionID(t, r, "aseos.existe", "Sí, hay aseo adaptado")
	got, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Answers: []models.AnswerInput{{CriterionID: critA, AnswerOptionID: optA}}})
	require.NoError(t, err)
	for _, ph := range got.Photos {
		assert.NotNil(t, ph.ContributionID, "todas las fotos quedan vinculadas")
	}
	assert.Equal(t, 2, store.live())
}

func TestExperience_CommentSemantics(t *testing.T) {
	svc, _, _, _ := newExperienceSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()

	got, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Comment: str("Hola")})
	require.NoError(t, err)
	require.NotNil(t, got.Comment)

	// Comentario ausente: no cambia (p. ej. una peticion antigua solo con fotos).
	got, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{{Data: tinyPNG(t)}}})
	require.NoError(t, err)
	require.NotNil(t, got.Comment)
	assert.Equal(t, "Hola", *got.Comment)

	// Comentario vacio: se borra.
	got, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Comment: str("   ")})
	require.NoError(t, err)
	assert.Nil(t, got.Comment)
	assert.Len(t, got.Photos, 1, "borrar el comentario no toca las fotos")

	// Nada que publicar.
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid})
	assert.ErrorIs(t, err, services.ErrEmptySubmission)
}

func TestExperience_RetryWithSameClientIDDoesNotDuplicate(t *testing.T) {
	svc, store, _, _ := newExperienceSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	req := models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{{Data: tinyPNG(t), ClientID: "abc"}}}

	_, err := svc.Save(ctx, uid, req)
	require.NoError(t, err)
	got, err := svc.Save(ctx, uid, req) // reintento tras un fallo de red
	require.NoError(t, err)
	assert.Len(t, got.Photos, 1)
	assert.Equal(t, 1, store.live(), "el reintento no sube otro fichero")
}

func TestExperience_OnlyAuthorCanEditOrDeletePhotos(t *testing.T) {
	svc, store, _, _ := newExperienceSvc(t)
	uid, other, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	got, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{{Data: tinyPNG(t)}}})
	require.NoError(t, err)
	photoID := got.Photos[0].ID

	// Otro usuario intenta borrar y editar la foto ajena.
	_, err = svc.Save(ctx, other, models.SubmissionRequest{PlaceID: pid, DeletePhotoIDs: []int64{photoID}})
	assert.ErrorIs(t, err, services.ErrNotOwner)
	_, err = svc.Save(ctx, other, models.SubmissionRequest{PlaceID: pid, PhotoUpdates: []models.PhotoUpdate{{ID: photoID, Description: str("hack")}}})
	assert.ErrorIs(t, err, services.ErrNotOwner)

	still, err := svc.GetMine(ctx, uid, pid)
	require.NoError(t, err)
	require.Len(t, still.Photos, 1)
	assert.Equal(t, 1, store.live())

	// El autor si puede editar y borrar.
	got, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid,
		PhotoUpdates: []models.PhotoUpdate{{ID: photoID, Label: str("rampa"), Description: str("Rampa lateral")}}})
	require.NoError(t, err)
	assert.Equal(t, "rampa", *got.Photos[0].SuggestedSlot)
	assert.Equal(t, "Rampa lateral", *got.Photos[0].Description)

	got, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, DeletePhotoIDs: []int64{photoID}})
	require.NoError(t, err)
	assert.Empty(t, got.Photos)
	assert.Equal(t, 0, store.live(), "los ficheros de fotos borradas se eliminan tras el commit")

	// Un usuario sin valoracion no ve la ajena.
	mine, err := svc.GetMine(ctx, other, pid)
	require.NoError(t, err)
	assert.Nil(t, mine)
}

func TestExperience_ValidatesLabelsAndLimit(t *testing.T) {
	svc, _, _, _ := newExperienceSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	img := tinyPNG(t)

	_, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{{Data: img, Label: str("cocina")}}})
	require.Error(t, err, "etiqueta fuera de la lista")

	// Compatibilidad: el antiguo suggested_slot se acepta como etiqueta.
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{{Data: img, SuggestedSlot: str("interior")}}})
	require.NoError(t, err)

	var ph []models.PhotoInput
	for i := 0; i < 6; i++ {
		ph = append(ph, models.PhotoInput{Data: img, ClientID: fmt.Sprintf("n%d", i)})
	}
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: ph})
	require.Error(t, err, "1 + 6 supera el maximo de 6")

	// Borrar y anadir en la misma peticion respeta el tope sobre el resultado final.
	got, err := svc.GetMine(ctx, uid, pid)
	require.NoError(t, err)
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, DeletePhotoIDs: []int64{got.Photos[0].ID}, Photos: ph})
	require.NoError(t, err)
}

func TestExperience_RollbackLeavesNoOrphanFiles(t *testing.T) {
	svc, store, _, _ := newExperienceSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	img := tinyPNG(t)

	// Una foto valida (se sube) y una contribution_id ajena que hace fallar la TX
	// despues de la subida de las anteriores.
	bad := int64(999999999)
	_, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{
		{Data: img, ClientID: "ok"},
		{Data: img, ClientID: "bad", ContributionID: &bad},
	}})
	require.Error(t, err)
	assert.Equal(t, 0, store.live(), "no quedan ficheros huerfanos tras el rollback")

	mine, err := svc.GetMine(ctx, uid, pid)
	require.NoError(t, err)
	if mine != nil {
		assert.Empty(t, mine.Photos)
	}
}

func TestExperience_ConcurrentSavesRespectLimit(t *testing.T) {
	svc, store, _, _ := newExperienceSvc(t)
	uid, _, pid := seedUserAndPlace(t, dbPool(t))
	ctx := context.Background()
	img := tinyPNG(t)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: []models.PhotoInput{
				{Data: img, ClientID: fmt.Sprintf("a%d", i)}, {Data: img, ClientID: fmt.Sprintf("b%d", i)}}})
		}(i)
	}
	wg.Wait()
	mine, err := svc.GetMine(ctx, uid, pid)
	require.NoError(t, err)
	assert.Len(t, mine.Photos, 6)
	assert.Equal(t, 6, store.live(), "fotos rechazadas no dejan ficheros")
}
