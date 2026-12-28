package repositories

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ProfileRepository gestiona las necesidades funcionales y el consentimiento.
// El consentimiento vive en "user".accessibility_profile_consent_at.
type ProfileRepository interface {
	GetNeeds(ctx context.Context, userID int64) ([]string, error)
	GetConsent(ctx context.Context, userID int64) (*time.Time, error)
	ReplaceNeedsTx(ctx context.Context, tx pgx.Tx, userID int64, needs []string) error
	SetConsentTx(ctx context.Context, tx pgx.Tx, userID int64, version string) error
	ClearConsentTx(ctx context.Context, tx pgx.Tx, userID int64) error
}

type pgProfileRepository struct {
	db *pgxpool.Pool
}

func NewProfileRepository(db *pgxpool.Pool) ProfileRepository {
	return &pgProfileRepository{db: db}
}

var _ ProfileRepository = (*pgProfileRepository)(nil)

// GetNeeds devuelve las need_key elegidas por el usuario.
func (r *pgProfileRepository) GetNeeds(ctx context.Context, userID int64) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT need_key FROM user_profile_need WHERE user_id = $1 ORDER BY need_key`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// GetConsent devuelve el timestamp de consentimiento (NULL si no lo dio).
func (r *pgProfileRepository) GetConsent(ctx context.Context, userID int64) (*time.Time, error) {
	var consentAt *time.Time
	err := r.db.QueryRow(ctx,
		`SELECT accessibility_profile_consent_at FROM "user" WHERE id = $1 AND deleted_at IS NULL`, userID).
		Scan(&consentAt)
	if err != nil {
		return nil, err
	}
	return consentAt, nil
}

// ReplaceNeedsTx borra las necesidades actuales e inserta el nuevo conjunto.
func (r *pgProfileRepository) ReplaceNeedsTx(ctx context.Context, tx pgx.Tx, userID int64, needs []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM user_profile_need WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, need := range needs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO user_profile_need (user_id, need_key)
			 VALUES ($1, $2)
			 ON CONFLICT (user_id, need_key) DO NOTHING`, userID, need); err != nil {
			return err
		}
	}
	return nil
}

// SetConsentTx marca el consentimiento explicito (ahora).
func (r *pgProfileRepository) SetConsentTx(ctx context.Context, tx pgx.Tx, userID int64, version string) error {
	_, err := tx.Exec(ctx,
		`UPDATE "user" SET accessibility_profile_consent_at = NOW(),
		        accessibility_profile_consent_version = NULLIF($2, ''), updated_at = NOW() WHERE id = $1`, userID, version)
	return err
}

// ClearConsentTx retira el consentimiento (al borrar el perfil).
func (r *pgProfileRepository) ClearConsentTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	// Retirar el consentimiento borra tambien las prioridades personales.
	if _, err := tx.Exec(ctx, `DELETE FROM user_need_priority WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`UPDATE "user" SET accessibility_profile_consent_at = NULL,
		        accessibility_profile_consent_version = NULL, updated_at = NOW() WHERE id = $1`, userID)
	return err
}
