package services_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// Requieren TEST_DATABASE_URL (base migrada y desechable).

type recDeleter struct {
	fakeUploader
	mu      sync.Mutex
	deleted []string
}

func (r *recDeleter) Delete(_ context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = append(r.deleted, key)
	return nil
}

func mkUser(t *testing.T, p *pgxpool.Pool, name, password string) (int64, string) {
	t.Helper()
	email := fmt.Sprintf("%s%d@example.com", name, time.Now().UnixNano())
	h, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	var id int64
	require.NoError(t, p.QueryRow(context.Background(),
		`INSERT INTO "user"(username,email,password_hash) VALUES ($1,$2,$3) RETURNING id`, name, email, string(h)).Scan(&id))
	t.Cleanup(func() { _, _ = p.Exec(context.Background(), `DELETE FROM "user" WHERE id=$1`, id) })
	return id, email
}

func mkPlace(t *testing.T, p *pgxpool.Pool, owner int64, status string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, p.QueryRow(context.Background(),
		`INSERT INTO place(name,latitude,longitude,created_by,moderation_status,published,source_url)
		 VALUES ('Lugar',43.3,-5.8,$1,$2,true,'https://maps.example/x') RETURNING id`, owner, status).Scan(&id))
	t.Cleanup(func() { _, _ = p.Exec(context.Background(), `DELETE FROM place WHERE id=$1`, id) })
	return id
}

func mkComment(t *testing.T, p *pgxpool.Pool, uid, pid int64, text string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, p.QueryRow(context.Background(),
		`INSERT INTO submission(user_id,place_id,comment) VALUES ($1,$2,$3) RETURNING id`, uid, pid, text).Scan(&id))
	return id
}

func TestAccountDelete_AnonymizesEverythingAndRemovesFiles(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	del := &recDeleter{}
	accSvc := services.NewAccountService(p, repositories.NewAccountRepository(p, r.Contribution.RecalculateCacheTx), r.User, del)

	uid, email := mkUser(t, p, "marta", "clave-correcta-1")
	pid := mkPlace(t, p, uid, "verified")
	sid := mkComment(t, p, uid, pid, "Rampa estrecha")
	var crit, opt int64
	require.NoError(t, p.QueryRow(ctx, `SELECT c.id, o.id FROM criterion c JOIN answer_option o ON o.criterion_id=c.id LIMIT 1`).Scan(&crit, &opt))
	var contribID int64
	require.NoError(t, p.QueryRow(ctx, `INSERT INTO contribution(submission_id,user_id,place_id,criterion_id,answer_option_id,exists_flag)
		VALUES ($1,$2,$3,$4,$5,true) RETURNING id`, sid, uid, pid, crit, opt).Scan(&contribID))
	_, err := p.Exec(ctx, `INSERT INTO photo(submission_id,contribution_id,url,object_key) VALUES ($1,$2,'http://x/a.jpg','submissions/a.jpg'),($1,NULL,'http://x/b.jpg','submissions/b.jpg')`, sid, contribID)
	require.NoError(t, err)
	_, err = p.Exec(ctx, `INSERT INTO saved_place(user_id,place_id) VALUES ($1,$2)`, uid, pid)
	require.NoError(t, err)
	_, err = p.Exec(ctx, `INSERT INTO user_profile_need(user_id,need_key) VALUES ($1,'silla')`, uid)
	require.NoError(t, err)
	_, err = p.Exec(ctx, `UPDATE "user" SET accessibility_profile_consent_at=NOW(), accessibility_profile_consent_version='v1' WHERE id=$1`, uid)
	require.NoError(t, err)
	_, err = r.Session.CreateSession(ctx, uid, "hash-"+email, time.Hour, time.Hour)
	require.NoError(t, err)

	// Contrasena incorrecta: no se borra nada.
	assert.ErrorIs(t, accSvc.Delete(ctx, uid, "otra"), services.ErrInvalidCredentials)
	var n int
	require.NoError(t, p.QueryRow(ctx, `SELECT COUNT(*) FROM photo WHERE submission_id=$1`, sid).Scan(&n))
	assert.Equal(t, 2, n)

	require.NoError(t, accSvc.Delete(ctx, uid, "clave-correcta-1"))

	var gotEmail, gotName string
	var anon, deleted *time.Time
	require.NoError(t, p.QueryRow(ctx, `SELECT email, username, anonymized_at, deleted_at FROM "user" WHERE id=$1`, uid).Scan(&gotEmail, &gotName, &anon, &deleted))
	assert.NotContains(t, gotEmail, "marta")
	assert.Equal(t, "Cuenta eliminada", gotName)
	assert.NotNil(t, anon)
	assert.NotNil(t, deleted)

	_, err = r.User.FindByEmail(ctx, email)
	assert.Error(t, err, "el email original ya no identifica a nadie")

	count := func(q string, args ...any) int {
		var c int
		require.NoError(t, p.QueryRow(ctx, q, args...).Scan(&c))
		return c
	}
	assert.Equal(t, 0, count(`SELECT COUNT(*) FROM photo WHERE submission_id=$1`, sid))
	assert.Equal(t, 0, count(`SELECT COUNT(*) FROM saved_place WHERE user_id=$1`, uid))
	assert.Equal(t, 0, count(`SELECT COUNT(*) FROM user_profile_need WHERE user_id=$1`, uid))
	assert.Equal(t, 0, count(`SELECT COUNT(*) FROM auth_session WHERE user_id=$1`, uid))
	assert.Equal(t, 0, count(`SELECT COUNT(*) FROM submission WHERE id=$1 AND comment IS NOT NULL`, sid), "comentario borrado")
	assert.Equal(t, 1, count(`SELECT COUNT(*) FROM contribution WHERE id=$1 AND deleted_at IS NULL`, contribID), "las respuestas se conservan anonimizadas")
	assert.Equal(t, 1, count(`SELECT COUNT(*) FROM place WHERE id=$1 AND source_url IS NULL`, pid), "source_url del lugar eliminado")
	assert.ElementsMatch(t, []string{"submissions/a.jpg", "submissions/b.jpg"}, del.deleted, "ficheros de MinIO borrados")
}

func TestModeration_ReportHideLogAndPermissions(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	mod := services.NewModerationService(p, r.Moderation)
	sub := services.NewSubmissionService(p, r.Submission, r.Photo, &fakeUploader{})

	author, _ := mkUser(t, p, "autor", "x-clave-larga-1")
	reporter, _ := mkUser(t, p, "denunciante", "x-clave-larga-1")
	moderator, _ := mkUser(t, p, "mod", "x-clave-larga-1")
	_, err := p.Exec(ctx, `UPDATE "user" SET role='moderator' WHERE id=$1`, moderator)
	require.NoError(t, err)
	pid := mkPlace(t, p, author, "verified")
	sid := mkComment(t, p, author, pid, "comentario ofensivo")

	// Permisos: solo el moderador lo es, comprobado en BD.
	is, _ := mod.IsModerator(ctx, reporter)
	assert.False(t, is)
	is, _ = mod.IsModerator(ctx, moderator)
	assert.True(t, is)

	// Denunciar contenido inexistente -> 404; duplicada no se multiplica.
	assert.Error(t, mod.Report(ctx, reporter, models.ReportRequest{TargetType: "comment", TargetID: 99999999, Reason: "spam"}))
	req := models.ReportRequest{TargetType: "comment", TargetID: sid, Reason: "inapropiado"}
	require.NoError(t, mod.Report(ctx, reporter, req))
	require.NoError(t, mod.Report(ctx, reporter, req))
	reports, err := mod.ListReports(ctx, "open", 10, 0)
	require.NoError(t, err)
	var mine *models.ReportView
	for i := range reports {
		if reports[i].TargetID == sid {
			mine = &reports[i]
		}
	}
	require.NotNil(t, mine)
	assert.Equal(t, 1, mine.ReportCount)

	vis, err := sub.GetByPlace(ctx, pid, reporter)
	require.NoError(t, err)
	require.Len(t, vis, 1)
	assert.Zero(t, vis[0].UserID, "no se expone el id del autor")

	require.NoError(t, mod.ResolveReport(ctx, moderator, mine.ID, models.ResolveReportRequest{Action: "hide", Note: "insulto"}))
	vis, err = sub.GetByPlace(ctx, pid, reporter)
	require.NoError(t, err)
	assert.Empty(t, vis, "el comentario oculto desaparece")
	assert.Error(t, mod.ResolveReport(ctx, moderator, mine.ID, models.ResolveReportRequest{Action: "hide"}), "ya cerrada")

	log, err := mod.ListActions(ctx, 10, 0)
	require.NoError(t, err)
	require.NotEmpty(t, log)
	assert.Equal(t, "hide", log[0].Action)
	assert.Equal(t, sid, log[0].TargetID)
	require.NotNil(t, log[0].ModeratorID)
	assert.Equal(t, moderator, *log[0].ModeratorID)
}

func TestModeration_BlockHidesAuthorOnlyForBlocker(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	mod := services.NewModerationService(p, r.Moderation)
	sub := services.NewSubmissionService(p, r.Submission, r.Photo, &fakeUploader{})
	author, _ := mkUser(t, p, "autor", "x-clave-larga-1")
	a, _ := mkUser(t, p, "a", "x-clave-larga-1")
	b, _ := mkUser(t, p, "b", "x-clave-larga-1")
	pid := mkPlace(t, p, author, "verified")
	sid := mkComment(t, p, author, pid, "hola")

	require.Error(t, mod.Block(ctx, author, sid), "no se puede bloquear a uno mismo")
	require.NoError(t, mod.Block(ctx, a, sid))
	got, _ := sub.GetByPlace(ctx, pid, a)
	assert.Empty(t, got)
	got, _ = sub.GetByPlace(ctx, pid, b)
	assert.Len(t, got, 1, "otro usuario sigue viendolo")
	blocks, _ := mod.ListBlocks(ctx, a)
	require.Len(t, blocks, 1)
	require.NoError(t, mod.Unblock(ctx, a, blocks[0].UserID))
	got, _ = sub.GetByPlace(ctx, pid, a)
	assert.Len(t, got, 1)
}

func TestModeration_PendingPlaceSubmissionsOnlyForAuthorAndDecision(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	mod := services.NewModerationService(p, r.Moderation)
	sub := services.NewSubmissionService(p, r.Submission, r.Photo, &fakeUploader{})
	author, _ := mkUser(t, p, "autor", "x-clave-larga-1")
	other, _ := mkUser(t, p, "otro", "x-clave-larga-1")
	moderator, _ := mkUser(t, p, "mod", "x-clave-larga-1")
	pid := mkPlace(t, p, author, "pending")
	mkComment(t, p, author, pid, "comentario en lugar pendiente")

	got, _ := sub.GetByPlace(ctx, pid, 0)
	assert.Empty(t, got, "anonimo no ve valoraciones de un lugar pendiente")
	got, _ = sub.GetByPlace(ctx, pid, other)
	assert.Empty(t, got)
	got, _ = sub.GetByPlace(ctx, pid, author)
	assert.Len(t, got, 1)
	assert.True(t, got[0].IsMine)

	pend, err := mod.ListPendingPlaces(ctx, 100, 0)
	require.NoError(t, err)
	found := false
	for _, pl := range pend {
		found = found || pl.ID == pid
	}
	assert.True(t, found)

	require.NoError(t, mod.DecidePlace(ctx, moderator, pid, models.PlaceDecisionRequest{Decision: "verify", Note: "ok"}))
	got, _ = sub.GetByPlace(ctx, pid, 0)
	assert.Len(t, got, 1, "verificado: ya es publico")
	assert.Error(t, mod.DecidePlace(ctx, moderator, pid, models.PlaceDecisionRequest{Decision: "reject"}), "solo se decide sobre pendientes")
}

func TestAccountExport_ContainsOwnDataOnly(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	acc := services.NewAccountService(p, repositories.NewAccountRepository(p, r.Contribution.RecalculateCacheTx), r.User, &fakeUploader{})
	u1, _ := mkUser(t, p, "uno", "x-clave-larga-1")
	u2, _ := mkUser(t, p, "dos", "x-clave-larga-1")
	pid := mkPlace(t, p, u1, "verified")
	mkComment(t, p, u1, pid, "mio")
	mkComment(t, p, u2, pid, "ajeno")
	exp, err := acc.Export(ctx, u1)
	require.NoError(t, err)
	require.Len(t, exp.Ratings, 1)
	assert.Equal(t, "mio", exp.Ratings[0]["comment"])
	_, hasHash := exp.Account["password_hash"]
	assert.False(t, hasHash, "nunca se exporta el hash")
}

func TestAlias_ValidationAndUniqueness(t *testing.T) {
	p := dbPool(t)
	ctx := context.Background()
	r := repositories.New(p)
	acc := services.NewAccountService(p, repositories.NewAccountRepository(p, r.Contribution.RecalculateCacheTx), r.User, &fakeUploader{})
	u, _ := mkUser(t, p, "viejo.ab12", "x-clave-larga-1")
	require.Error(t, acc.SetAlias(ctx, u, "a@b.com"))
	require.Error(t, acc.SetAlias(ctx, u, "x"))
	name := fmt.Sprintf("Rampa Feliz %d", time.Now().UnixNano()%100000)
	require.NoError(t, acc.SetAlias(ctx, u, name))
	var got string
	var derived bool
	require.NoError(t, p.QueryRow(ctx, `SELECT username, username_derived FROM "user" WHERE id=$1`, u).Scan(&got, &derived))
	assert.Equal(t, name, got)
	assert.False(t, derived)
}
