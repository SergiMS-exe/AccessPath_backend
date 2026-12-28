package repositories

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrUnknownCriterion se devuelve al fijar la prioridad de un criterio que no existe.
var ErrUnknownCriterion = errors.New("unknown criterion")

// FitRepository gestiona las prioridades personales por criterio ("Apto para
// mi"). Son datos derivados del perfil de necesidades: se borran al retirar el
// consentimiento (ProfileRepository.ClearConsentTx) y con la cuenta.
type FitRepository interface {
	// Priorities devuelve criterion.key -> level de las prioridades propias.
	Priorities(ctx context.Context, userID int64) (map[string]string, error)
	SetPriority(ctx context.Context, userID int64, criterionKey, level string) error
	ResetPriorities(ctx context.Context, userID int64) error
}

type pgFitRepository struct{ db *pgxpool.Pool }

func NewFitRepository(db *pgxpool.Pool) FitRepository { return &pgFitRepository{db: db} }

var _ FitRepository = (*pgFitRepository)(nil)

func (r *pgFitRepository) Priorities(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT c.key, p.level FROM user_need_priority p JOIN criterion c ON c.id = p.criterion_id
		 WHERE p.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, l string
		if err := rows.Scan(&k, &l); err != nil {
			return nil, err
		}
		out[k] = l
	}
	return out, rows.Err()
}

func (r *pgFitRepository) SetPriority(ctx context.Context, userID int64, criterionKey, level string) error {
	var id int64
	err := r.db.QueryRow(ctx, `SELECT id FROM criterion WHERE key = $1 AND active = TRUE`, criterionKey).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownCriterion
	}
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx,
		`INSERT INTO user_need_priority (user_id, criterion_id, level) VALUES ($1, $2, $3)
		 ON CONFLICT (user_id, criterion_id) DO UPDATE SET level = EXCLUDED.level, updated_at = NOW()`,
		userID, id, level)
	return err
}

func (r *pgFitRepository) ResetPriorities(ctx context.Context, userID int64) error {
	_, err := r.db.Exec(ctx, `DELETE FROM user_need_priority WHERE user_id = $1`, userID)
	return err
}
