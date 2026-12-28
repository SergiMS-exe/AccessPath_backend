package services_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Requiere TEST_DATABASE_URL apuntando a una base migrada y desechable.

type fakeUploader struct{ n atomic.Int64 }

func (f *fakeUploader) Upload(context.Context, []byte) (string, string, error) {
	k := fmt.Sprintf("submissions/test-%d.jpg", f.n.Add(1))
	return "http://x/" + k, k, nil
}

func dbPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	u := os.Getenv("TEST_DATABASE_URL")
	if u == "" {
		t.Skip("TEST_DATABASE_URL no definida")
	}
	p, err := pgxpool.New(context.Background(), u)
	require.NoError(t, err)
	t.Cleanup(p.Close)
	return p
}

func seedUserAndPlace(t *testing.T, p *pgxpool.Pool) (userID, otherUserID, placeID int64) {
	t.Helper()
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO "user"(username,email,password_hash) VALUES ('a',$1,'x') RETURNING id`,
		fmt.Sprintf("a%d@e.com", suffix)).Scan(&userID))
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO "user"(username,email,password_hash) VALUES ('b',$1,'x') RETURNING id`,
		fmt.Sprintf("b%d@e.com", suffix)).Scan(&otherUserID))
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO place(name,latitude,longitude,created_by,moderation_status,published)
		VALUES ('Lugar',43.3,-5.8,$1,'verified',true) RETURNING id`, userID).Scan(&placeID))
	t.Cleanup(func() {
		_, _ = p.Exec(ctx, `DELETE FROM place WHERE id=$1`, placeID)
		_, _ = p.Exec(ctx, `DELETE FROM "user" WHERE id IN ($1,$2)`, userID, otherUserID)
	})
	return
}

func tinyPNG(t *testing.T) string {
	// PNG 1x1 valido.
	b, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(b)
}

func newIntegrationSubmissionSvc(p *pgxpool.Pool) services.SubmissionService {
	r := repositories.New(p)
	return services.NewSubmissionService(p, r.Submission, r.Photo, &fakeUploader{})
}

func TestSubmission_PhotoCapIsPerSubmissionAcrossRequests(t *testing.T) {
	p := dbPool(t)
	uid, _, pid := seedUserAndPlace(t, p)
	svc := newIntegrationSubmissionSvc(p)
	ctx := context.Background()
	img := tinyPNG(t)
	photos := func(n int) []models.PhotoInput {
		out := make([]models.PhotoInput, n)
		for i := range out {
			out[i] = models.PhotoInput{Data: img}
		}
		return out
	}

	_, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: photos(4)})
	require.NoError(t, err)
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: photos(3)})
	require.Error(t, err, "4 + 3 supera el maximo de 6 por valoracion")
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: photos(2)})
	require.NoError(t, err)
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid, Photos: photos(1)})
	require.Error(t, err)

	var n int
	require.NoError(t, p.QueryRow(ctx, `SELECT COUNT(*) FROM photo p JOIN submission s ON s.id=p.submission_id
		WHERE s.place_id=$1 AND s.user_id=$2`, pid, uid).Scan(&n))
	assert.Equal(t, 6, n)
}

func TestSubmission_PhotoCapHoldsUnderConcurrentRequests(t *testing.T) {
	p := dbPool(t)
	uid, _, pid := seedUserAndPlace(t, p)
	svc := newIntegrationSubmissionSvc(p)
	ctx := context.Background()
	img := tinyPNG(t)

	var wg sync.WaitGroup
	var ok atomic.Int64
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid,
				Photos: []models.PhotoInput{{Data: img}, {Data: img}}})
			if err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()

	var n int
	require.NoError(t, p.QueryRow(ctx, `SELECT COUNT(*) FROM photo p JOIN submission s ON s.id=p.submission_id
		WHERE s.place_id=$1 AND s.user_id=$2 AND p.deleted_at IS NULL`, pid, uid).Scan(&n))
	assert.Equal(t, 6, n, "nunca mas de 6 fotos aunque lleguen peticiones simultaneas")
	assert.Equal(t, int64(3), ok.Load(), "solo caben 3 peticiones de 2 fotos")
}

func TestSubmission_ContributionMustBelongToUserAndPlace(t *testing.T) {
	p := dbPool(t)
	uid, other, pid := seedUserAndPlace(t, p)
	ctx := context.Background()
	svc := newIntegrationSubmissionSvc(p)
	img := tinyPNG(t)

	// Una contribucion del OTRO usuario en este mismo lugar.
	var crit, opt int64
	require.NoError(t, p.QueryRow(ctx, `SELECT c.id, o.id FROM criterion c JOIN answer_option o ON o.criterion_id=c.id LIMIT 1`).Scan(&crit, &opt))
	var subOther, contribOther int64
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO submission(user_id,place_id) VALUES ($1,$2) RETURNING id`, other, pid).Scan(&subOther))
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO contribution(submission_id,user_id,place_id,criterion_id,answer_option_id)
		VALUES ($1,$2,$3,$4,$5) RETURNING id`, subOther, other, pid, crit, opt).Scan(&contribOther))

	_, err := svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid,
		Photos: []models.PhotoInput{{Data: img, ContributionID: &contribOther}}})
	require.Error(t, err, "contribution_id ajeno rechazado")

	// Una propia en OTRO lugar tambien se rechaza.
	var pid2 int64
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO place(name,latitude,longitude,created_by,moderation_status)
		VALUES ('Otro',43.3,-5.8,$1,'verified') RETURNING id`, uid).Scan(&pid2))
	t.Cleanup(func() { _, _ = p.Exec(ctx, `DELETE FROM place WHERE id=$1`, pid2) })
	var subMine, contribMine int64
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO submission(user_id,place_id) VALUES ($1,$2) RETURNING id`, uid, pid2).Scan(&subMine))
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO contribution(submission_id,user_id,place_id,criterion_id,answer_option_id)
		VALUES ($1,$2,$3,$4,$5) RETURNING id`, subMine, uid, pid2, crit, opt).Scan(&contribMine))
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid,
		Photos: []models.PhotoInput{{Data: img, ContributionID: &contribMine}}})
	require.Error(t, err, "contribution_id de otro lugar rechazado")

	// Una propia y del mismo lugar vale.
	var subOk, contribOk int64
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO submission(user_id,place_id) VALUES ($1,$2)
		ON CONFLICT (user_id, place_id) WHERE deleted_at IS NULL DO UPDATE SET updated_at=NOW() RETURNING id`, uid, pid).Scan(&subOk))
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO contribution(submission_id,user_id,place_id,criterion_id,answer_option_id)
		VALUES ($1,$2,$3,$4,$5) RETURNING id`, subOk, uid, pid, crit, opt).Scan(&contribOk))
	_, err = svc.Save(ctx, uid, models.SubmissionRequest{PlaceID: pid,
		Photos: []models.PhotoInput{{Data: img, ContributionID: &contribOk}}})
	require.NoError(t, err)
}
