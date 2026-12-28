package repositories

import (
	"context"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ContributionRepository interface {
	UpsertLiveTx(ctx context.Context, tx pgx.Tx, submissionID, userID, placeID, criterionID, answerOptionID int64, existsFlag *bool, quality *int, outcome string) (*models.Contribution, error)
	FindByID(ctx context.Context, id int64) (*models.Contribution, error)
	SoftDeleteTx(ctx context.Context, tx pgx.Tx, id int64) error
	AnsweredByPlace(ctx context.Context, userID, placeID int64) ([]models.AnsweredContribution, error)
	RecalculateCacheTx(ctx context.Context, tx pgx.Tx, placeID, criterionID int64) error
	// LinkPhotosTx vincula las fotos sin respuesta de la valoracion con la
	// respuesta propia del criterio que ilustran (entrada y rampa ->
	// acceso.entrada; aseo -> aseos.existe; ascensor -> movilidad_interior.
	// ascensor; interior -> movilidad_interior.circulacion). Si aun no hay
	// respuesta, la foto queda sin vincular y se vincula al responder.
	LinkPhotosTx(ctx context.Context, tx pgx.Tx, submissionID int64) error
	// RecalculateSubmissionCachesTx recalcula la cache de todos los criterios
	// de la valoracion (n_photos incluido) tras cambios en fotos o respuestas.
	RecalculateSubmissionCachesTx(ctx context.Context, tx pgx.Tx, placeID, submissionID int64) error
	// MyAnswers devuelve las respuestas vivas de la valoracion.
	MyAnswers(ctx context.Context, submissionID int64) ([]models.MyAnswer, error)
}

type pgContributionRepository struct {
	db *pgxpool.Pool
}

func NewContributionRepository(db *pgxpool.Pool) ContributionRepository {
	return &pgContributionRepository{db: db}
}

var _ ContributionRepository = (*pgContributionRepository)(nil)

const contributionColumns = `id, code, submission_id, user_id, place_id, criterion_id, answer_option_id, exists_flag, quality, outcome, created_at, updated_at, deleted_at`

// UpsertLiveTx inserta o actualiza la contribucion viva de la submission para
// un criterio, respetando el indice unico parcial (submission_id, criterion_id).
// Editar = UPDATE in-place: refresca updated_at (fecha de validez), created_at
// permanece estable. exists/quality vienen copiados de la opcion en el servicio.
func (r *pgContributionRepository) UpsertLiveTx(ctx context.Context, tx pgx.Tx, submissionID, userID, placeID, criterionID, answerOptionID int64, existsFlag *bool, quality *int, outcome string) (*models.Contribution, error) {
	rows, err := tx.Query(ctx,
		`INSERT INTO contribution (submission_id, user_id, place_id, criterion_id, answer_option_id, exists_flag, quality, outcome)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (submission_id, criterion_id) WHERE deleted_at IS NULL
		 DO UPDATE SET answer_option_id = EXCLUDED.answer_option_id,
		               exists_flag      = EXCLUDED.exists_flag,
		               quality          = EXCLUDED.quality,
		               outcome          = EXCLUDED.outcome,
		               updated_at       = NOW()
		 RETURNING `+contributionColumns,
		submissionID, userID, placeID, criterionID, answerOptionID, existsFlag, quality, outcome)
	if err != nil {
		return nil, err
	}
	contribution, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Contribution])
	if err != nil {
		return nil, err
	}
	return &contribution, nil
}

// FindByID lee una contribucion viva (para validar propiedad al borrar).
func (r *pgContributionRepository) FindByID(ctx context.Context, id int64) (*models.Contribution, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+contributionColumns+` FROM contribution WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return nil, err
	}
	contribution, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Contribution])
	if err != nil {
		return nil, err
	}
	return &contribution, nil
}

// SoftDeleteTx marca la contribucion como borrada (Deshacer).
func (r *pgContributionRepository) SoftDeleteTx(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx,
		`UPDATE contribution SET deleted_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, id); err != nil {
		return err
	}
	// Las fotos dejan de estar vinculadas a una respuesta que ya no existe.
	_, err := tx.Exec(ctx, `UPDATE photo SET contribution_id = NULL WHERE contribution_id = $1`, id)
	return err
}

// AnsweredByPlace devuelve las respuestas vivas del usuario en un lugar.
func (r *pgContributionRepository) AnsweredByPlace(ctx context.Context, userID, placeID int64) ([]models.AnsweredContribution, error) {
	rows, err := r.db.Query(ctx,
		`SELECT criterion_id, exists_flag
		 FROM contribution
		 WHERE user_id = $1 AND place_id = $2 AND deleted_at IS NULL`, userID, placeID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.AnsweredContribution])
}

// RecalculateCacheTx recalcula place_criterion_cache para (place, criterion):
// conteos por exists, mediana de quality (percentile_cont) y n_photos. Se ejecuta
// en la misma TX que la contribucion o su borrado. Si no quedan contribuciones
// vivas, deja la fila a cero (definidos=0 => gris al derivar).
func (r *pgContributionRepository) RecalculateCacheTx(ctx context.Context, tx pgx.Tx, placeID, criterionID int64) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO place_criterion_cache
		     (place_id, criterion_id, n_yes, n_no, n_unsure, quality_p50, n_photos, last_contribution_at, updated_at,
		      n_favorable, n_parcial, n_desfavorable)
		 SELECT
		     $1, $2,
		     COUNT(*) FILTER (WHERE c.exists_flag IS TRUE),
		     COUNT(*) FILTER (WHERE c.exists_flag IS FALSE),
		     COUNT(*) FILTER (WHERE c.exists_flag IS NULL),
		     PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY c.quality)
		         FILTER (WHERE c.exists_flag IS TRUE AND c.quality IS NOT NULL),
		     COUNT(*) FILTER (WHERE EXISTS (
		         SELECT 1 FROM photo p WHERE p.contribution_id = c.id AND p.deleted_at IS NULL)),
		     MAX(c.updated_at),
		     NOW(),
		     COUNT(*) FILTER (WHERE c.outcome = 'favorable'),
		     COUNT(*) FILTER (WHERE c.outcome = 'parcial'),
		     COUNT(*) FILTER (WHERE c.outcome = 'desfavorable')
		 FROM contribution c
		 WHERE c.place_id = $1 AND c.criterion_id = $2 AND c.deleted_at IS NULL
		 ON CONFLICT (place_id, criterion_id) DO UPDATE SET
		     n_yes                = EXCLUDED.n_yes,
		     n_no                 = EXCLUDED.n_no,
		     n_unsure             = EXCLUDED.n_unsure,
		     quality_p50          = EXCLUDED.quality_p50,
		     n_photos             = EXCLUDED.n_photos,
		     last_contribution_at = EXCLUDED.last_contribution_at,
		     n_favorable          = EXCLUDED.n_favorable,
		     n_parcial            = EXCLUDED.n_parcial,
		     n_desfavorable       = EXCLUDED.n_desfavorable,
		     updated_at           = NOW()`,
		placeID, criterionID)
	return err
}

func (r *pgContributionRepository) LinkPhotosTx(ctx context.Context, tx pgx.Tx, submissionID int64) error {
	_, err := tx.Exec(ctx,
		`UPDATE photo p SET contribution_id = c.id, updated_at = NOW()
		   FROM contribution c
		   JOIN criterion cr ON cr.id = c.criterion_id
		   JOIN (VALUES ('entrada', 'acceso.entrada'), ('rampa', 'acceso.entrada'),
		                ('aseo', 'aseos.existe'), ('ascensor', 'movilidad_interior.ascensor'),
		                ('interior', 'movilidad_interior.circulacion')) AS m(slot, key) ON m.key = cr.key
		  WHERE p.submission_id = $1 AND c.submission_id = $1
		    AND p.deleted_at IS NULL AND p.contribution_id IS NULL
		    AND c.deleted_at IS NULL AND p.suggested_slot = m.slot`, submissionID)
	return err
}

func (r *pgContributionRepository) RecalculateSubmissionCachesTx(ctx context.Context, tx pgx.Tx, placeID, submissionID int64) error {
	rows, err := tx.Query(ctx, `SELECT DISTINCT criterion_id FROM contribution WHERE submission_id = $1`, submissionID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := r.RecalculateCacheTx(ctx, tx, placeID, id); err != nil {
			return err
		}
	}
	return nil
}

func (r *pgContributionRepository) MyAnswers(ctx context.Context, submissionID int64) ([]models.MyAnswer, error) {
	rows, err := r.db.Query(ctx,
		`SELECT c.id AS contribution_id, c.criterion_id, cr.key AS criterion_key,
		        c.answer_option_id, o.label, c.outcome, c.updated_at
		   FROM contribution c
		   JOIN criterion cr ON cr.id = c.criterion_id
		   JOIN answer_option o ON o.id = c.answer_option_id
		  WHERE c.submission_id = $1 AND c.deleted_at IS NULL
		  ORDER BY cr.sort_order, cr.id`, submissionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.MyAnswer])
}
