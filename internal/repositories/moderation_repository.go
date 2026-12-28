package repositories

import (
	"context"
	"errors"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrTargetNotFound: el contenido denunciado no existe o no esta visible.
var ErrTargetNotFound = errors.New("report target not found")

// ModerationRepository agrupa denuncias, bloqueos y registro de decisiones.
type ModerationRepository interface {
	IsModerator(ctx context.Context, userID int64) (bool, error)
	TargetExists(ctx context.Context, targetType string, targetID int64) (bool, error)
	CreateReport(ctx context.Context, reporterID int64, req models.ReportRequest) error
	ListReports(ctx context.Context, status string, limit, offset int) ([]models.ReportView, error)
	GetReport(ctx context.Context, id int64) (*models.ReportView, error)
	CloseReportsTx(ctx context.Context, tx pgx.Tx, targetType string, targetID int64, status string, moderatorID int64) error
	HideTargetTx(ctx context.Context, tx pgx.Tx, targetType string, targetID int64) error
	SetPlaceStatusTx(ctx context.Context, tx pgx.Tx, placeID int64, status string) (bool, error)
	LogActionTx(ctx context.Context, tx pgx.Tx, moderatorID int64, action, targetType string, targetID int64, reportID *int64, note string) error
	ListPendingPlaces(ctx context.Context, limit, offset int) ([]models.PendingPlace, error)
	ListActions(ctx context.Context, limit, offset int) ([]models.ModerationActionView, error)
	BlockAuthor(ctx context.Context, blockerID, submissionID int64) (bool, error)
	Unblock(ctx context.Context, blockerID, blockedID int64) error
	ListBlocks(ctx context.Context, blockerID int64) ([]models.BlockedUser, error)
}

type pgModerationRepository struct{ db *pgxpool.Pool }

func NewModerationRepository(db *pgxpool.Pool) ModerationRepository {
	return &pgModerationRepository{db: db}
}

var _ ModerationRepository = (*pgModerationRepository)(nil)

func (r *pgModerationRepository) IsModerator(ctx context.Context, userID int64) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM "user" WHERE id = $1 AND role = 'moderator' AND deleted_at IS NULL)`,
		userID).Scan(&ok)
	return ok, err
}

func (r *pgModerationRepository) TargetExists(ctx context.Context, targetType string, targetID int64) (bool, error) {
	var q string
	switch targetType {
	case "comment":
		q = `SELECT EXISTS (SELECT 1 FROM submission WHERE id = $1 AND deleted_at IS NULL AND hidden_at IS NULL
		      AND comment IS NOT NULL AND btrim(comment) <> '')`
	case "photo":
		q = `SELECT EXISTS (SELECT 1 FROM photo WHERE id = $1 AND deleted_at IS NULL AND hidden_at IS NULL)`
	case "place":
		q = `SELECT EXISTS (SELECT 1 FROM place WHERE id = $1 AND deleted_at IS NULL)`
	default:
		return false, nil
	}
	var ok bool
	err := r.db.QueryRow(ctx, q, targetID).Scan(&ok)
	return ok, err
}

func (r *pgModerationRepository) CreateReport(ctx context.Context, reporterID int64, req models.ReportRequest) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO report (reporter_id, target_type, target_id, reason, details)
		 VALUES ($1, $2, $3, $4, NULLIF($5, ''))
		 ON CONFLICT (reporter_id, target_type, target_id) WHERE status = 'open' DO NOTHING`,
		reporterID, req.TargetType, req.TargetID, req.Reason, req.Details)
	return err
}

const reportSelect = `
	SELECT r.id, r.target_type, r.target_id, r.reason, r.details, r.status, r.created_at,
	       CASE r.target_type
	            WHEN 'comment' THEN (SELECT s.place_id FROM submission s WHERE s.id = r.target_id)
	            WHEN 'photo'   THEN (SELECT s.place_id FROM photo p JOIN submission s ON s.id = p.submission_id WHERE p.id = r.target_id)
	            ELSE r.target_id END AS place_id,
	       CASE r.target_type
	            WHEN 'comment' THEN (SELECT s.comment FROM submission s WHERE s.id = r.target_id)
	            WHEN 'photo'   THEN (SELECT p.url FROM photo p WHERE p.id = r.target_id)
	            ELSE (SELECT pl.name FROM place pl WHERE pl.id = r.target_id) END AS summary,
	       (SELECT COUNT(*)::int FROM report x WHERE x.target_type = r.target_type AND x.target_id = r.target_id
	          AND x.status = 'open') AS report_count
	FROM report r`

func (r *pgModerationRepository) ListReports(ctx context.Context, status string, limit, offset int) ([]models.ReportView, error) {
	rows, err := r.db.Query(ctx, reportSelect+` WHERE r.status = $1 ORDER BY r.created_at LIMIT $2 OFFSET $3`,
		status, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.ReportView])
}

func (r *pgModerationRepository) GetReport(ctx context.Context, id int64) (*models.ReportView, error) {
	rows, err := r.db.Query(ctx, reportSelect+` WHERE r.id = $1`, id)
	if err != nil {
		return nil, err
	}
	v, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.ReportView])
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *pgModerationRepository) CloseReportsTx(ctx context.Context, tx pgx.Tx, targetType string, targetID int64, status string, moderatorID int64) error {
	_, err := tx.Exec(ctx,
		`UPDATE report SET status = $3, resolved_by = $4, resolved_at = NOW()
		 WHERE target_type = $1 AND target_id = $2 AND status = 'open'`,
		targetType, targetID, status, moderatorID)
	return err
}

func (r *pgModerationRepository) HideTargetTx(ctx context.Context, tx pgx.Tx, targetType string, targetID int64) error {
	var err error
	switch targetType {
	case "comment":
		_, err = tx.Exec(ctx, `UPDATE submission SET hidden_at = NOW() WHERE id = $1`, targetID)
	case "photo":
		_, err = tx.Exec(ctx, `UPDATE photo SET hidden_at = NOW() WHERE id = $1`, targetID)
	case "place":
		_, err = tx.Exec(ctx, `UPDATE place SET moderation_status = 'rejected', updated_at = NOW() WHERE id = $1`, targetID)
	}
	return err
}

func (r *pgModerationRepository) SetPlaceStatusTx(ctx context.Context, tx pgx.Tx, placeID int64, status string) (bool, error) {
	tag, err := tx.Exec(ctx,
		`UPDATE place SET moderation_status = $2, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL AND moderation_status = 'pending'`, placeID, status)
	return tag.RowsAffected() > 0, err
}

func (r *pgModerationRepository) LogActionTx(ctx context.Context, tx pgx.Tx, moderatorID int64, action, targetType string, targetID int64, reportID *int64, note string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO moderation_action (moderator_id, action, target_type, target_id, report_id, note)
		 VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''))`,
		moderatorID, action, targetType, targetID, reportID, note)
	return err
}

func (r *pgModerationRepository) ListPendingPlaces(ctx context.Context, limit, offset int) ([]models.PendingPlace, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, name, address, latitude, longitude, source, created_at FROM place
		 WHERE moderation_status = 'pending' AND deleted_at IS NULL
		 ORDER BY created_at LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.PendingPlace])
}

func (r *pgModerationRepository) ListActions(ctx context.Context, limit, offset int) ([]models.ModerationActionView, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, moderator_id, action, target_type, target_id, report_id, note, created_at
		 FROM moderation_action ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.ModerationActionView])
}

// BlockAuthor bloquea al autor de una valoracion sin exponer su id al cliente.
// Devuelve false si la valoracion no existe, es propia o ya no hay autor.
func (r *pgModerationRepository) BlockAuthor(ctx context.Context, blockerID, submissionID int64) (bool, error) {
	tag, err := r.db.Exec(ctx,
		`INSERT INTO user_block (blocker_id, blocked_id)
		 SELECT $1, s.user_id FROM submission s JOIN "user" u ON u.id = s.user_id
		 WHERE s.id = $2 AND s.user_id <> $1 AND u.deleted_at IS NULL
		 ON CONFLICT DO NOTHING`, blockerID, submissionID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		return true, nil
	}
	var exists bool
	err = r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM user_block b JOIN submission s ON s.user_id = b.blocked_id
		   WHERE b.blocker_id = $1 AND s.id = $2)`, blockerID, submissionID).Scan(&exists)
	return exists, err
}

func (r *pgModerationRepository) Unblock(ctx context.Context, blockerID, blockedID int64) error {
	_, err := r.db.Exec(ctx, `DELETE FROM user_block WHERE blocker_id = $1 AND blocked_id = $2`, blockerID, blockedID)
	return err
}

func (r *pgModerationRepository) ListBlocks(ctx context.Context, blockerID int64) ([]models.BlockedUser, error) {
	rows, err := r.db.Query(ctx,
		`SELECT b.blocked_id AS user_id, u.username, b.created_at FROM user_block b
		 JOIN "user" u ON u.id = b.blocked_id WHERE b.blocker_id = $1 ORDER BY b.created_at DESC`, blockerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.BlockedUser])
}
