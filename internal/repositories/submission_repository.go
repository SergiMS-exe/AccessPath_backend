package repositories

import (
	"context"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SubmissionRepository interface {
	GetOrCreateLiveTx(ctx context.Context, tx pgx.Tx, userID, placeID int64) (*models.Submission, error)
	SetCommentTx(ctx context.Context, tx pgx.Tx, submissionID int64, comment *string) error
	FindByPlace(ctx context.Context, placeID, viewerID int64, page models.SubmissionPage) ([]models.SubmissionWithDetails, error)
	CountByPlace(ctx context.Context, placeID, viewerID int64) (int, error)
	// FindLiveByUserPlace devuelve la valoracion viva del usuario (pgx.ErrNoRows si no hay).
	FindLiveByUserPlace(ctx context.Context, userID, placeID int64) (*models.Submission, error)
}

type pgSubmissionRepository struct {
	db *pgxpool.Pool
}

func NewSubmissionRepository(db *pgxpool.Pool) SubmissionRepository {
	return &pgSubmissionRepository{db: db}
}

var _ SubmissionRepository = (*pgSubmissionRepository)(nil)

const submissionColumns = `id, code, user_id, place_id, comment, created_at, updated_at, deleted_at`

// GetOrCreateLiveTx devuelve la valoracion viva del usuario para el lugar,
// creandola si no existe. Idempotente por el indice unico parcial
// (user_id, place_id) WHERE deleted_at IS NULL. Refresca updated_at.
func (r *pgSubmissionRepository) GetOrCreateLiveTx(ctx context.Context, tx pgx.Tx, userID, placeID int64) (*models.Submission, error) {
	rows, err := tx.Query(ctx,
		`INSERT INTO submission (user_id, place_id)
		 VALUES ($1, $2)
		 ON CONFLICT (user_id, place_id) WHERE deleted_at IS NULL
		 DO UPDATE SET updated_at = NOW()
		 RETURNING `+submissionColumns,
		userID, placeID)
	if err != nil {
		return nil, err
	}
	submission, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Submission])
	if err != nil {
		return nil, err
	}
	return &submission, nil
}

// SetCommentTx fija el comentario de la submission y refresca updated_at.
func (r *pgSubmissionRepository) SetCommentTx(ctx context.Context, tx pgx.Tx, submissionID int64, comment *string) error {
	_, err := tx.Exec(ctx,
		`UPDATE submission SET comment = $1, updated_at = NOW() WHERE id = $2`,
		comment, submissionID)
	return err
}

// visibleSubmissions filtra las valoraciones vivas de un lugar ($1) que $2 puede
// ver y que aportan algo que contar (comentario no vacio o al menos una foto).
const visibleSubmissions = `
	s.place_id = $1 AND s.deleted_at IS NULL
	AND s.hidden_at IS NULL
	AND EXISTS (SELECT 1 FROM place pl WHERE pl.id = s.place_id AND pl.deleted_at IS NULL
	            AND (pl.moderation_status = 'verified' OR pl.created_by = $2))
	AND NOT EXISTS (SELECT 1 FROM user_block b WHERE b.blocker_id = $2 AND b.blocked_id = s.user_id)
	AND (
	    (s.comment IS NOT NULL AND btrim(s.comment) <> '')
	    OR EXISTS (SELECT 1 FROM photo p WHERE p.submission_id = s.id AND p.deleted_at IS NULL AND p.hidden_at IS NULL)
	)`

// FindByPlace devuelve una pagina de valoraciones con su autor. Las fotos se
// adjuntan por separado via PhotoRepository.
func (r *pgSubmissionRepository) FindByPlace(ctx context.Context, placeID, viewerID int64, page models.SubmissionPage) ([]models.SubmissionWithDetails, error) {
	rows, err := r.db.Query(ctx,
		`SELECT s.id, s.code, s.user_id, s.place_id, s.comment, s.created_at, s.updated_at, s.deleted_at,
		        u.username
		 FROM submission s
		 JOIN "user" u ON s.user_id = u.id
		 WHERE `+visibleSubmissions+`
		   AND ($3::bigint = 0 OR (s.created_at, s.id) < (SELECT c.created_at, c.id FROM submission c
		                                                  WHERE c.id = $3 AND c.place_id = $1))
		 ORDER BY s.created_at DESC, s.id DESC
		 LIMIT $4`, placeID, viewerID, page.BeforeID, page.Limit)
	if err != nil {
		return nil, err
	}
	// Lax: SubmissionWithDetails tiene un campo Photos sin columna (db:"-").
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[models.SubmissionWithDetails])
}

// CountByPlace cuenta las valoraciones que devolveria FindByPlace sin paginar.
func (r *pgSubmissionRepository) CountByPlace(ctx context.Context, placeID, viewerID int64) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM submission s WHERE `+visibleSubmissions,
		placeID, viewerID).Scan(&n)
	return n, err
}

func (r *pgSubmissionRepository) FindLiveByUserPlace(ctx context.Context, userID, placeID int64) (*models.Submission, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+submissionColumns+` FROM submission
		 WHERE user_id = $1 AND place_id = $2 AND deleted_at IS NULL`, userID, placeID)
	if err != nil {
		return nil, err
	}
	sub, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Submission])
	if err != nil {
		return nil, err
	}
	return &sub, nil
}
