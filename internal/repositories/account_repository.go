package repositories

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AccountRepository implementa borrado (anonimizacion), exportacion y alias.
type AccountRepository interface {
	// AnonymizeTx elimina o anonimiza todos los datos personales del usuario y
	// devuelve las claves de objeto de MinIO a borrar tras confirmar la TX.
	AnonymizeTx(ctx context.Context, tx pgx.Tx, userID int64) (objectKeys []string, err error)
	Export(ctx context.Context, userID int64) (*AccountExport, error)
	UpdateAlias(ctx context.Context, userID int64, alias string) error
}

type pgAccountRepository struct {
	db  *pgxpool.Pool
	rec func(ctx context.Context, tx pgx.Tx, placeID, criterionID int64) error
}

// NewAccountRepository necesita recalcular la cache de criterios tras borrar
// fotos; recalc se inyecta desde ContributionRepository.
func NewAccountRepository(db *pgxpool.Pool, recalc func(ctx context.Context, tx pgx.Tx, placeID, criterionID int64) error) AccountRepository {
	return &pgAccountRepository{db: db, rec: recalc}
}

var _ AccountRepository = (*pgAccountRepository)(nil)

func (r *pgAccountRepository) AnonymizeTx(ctx context.Context, tx pgx.Tx, userID int64) ([]string, error) {
	rows, err := tx.Query(ctx,
		`SELECT p.object_key FROM photo p JOIN submission s ON s.id = p.submission_id
		 WHERE s.user_id = $1 AND p.object_key IS NOT NULL`, userID)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}

	// Pares (lugar, criterio) cuyas fotos desaparecen: hay que recalcular.
	prow, err := tx.Query(ctx,
		`SELECT DISTINCT c.place_id, c.criterion_id FROM contribution c
		 WHERE c.user_id = $1 AND c.deleted_at IS NULL
		   AND EXISTS (SELECT 1 FROM photo p WHERE p.contribution_id = c.id)`, userID)
	if err != nil {
		return nil, err
	}
	type pair struct{ place, crit int64 }
	pairs, err := pgx.CollectRows(prow, func(row pgx.CollectableRow) (pair, error) {
		var p pair
		return p, row.Scan(&p.place, &p.crit)
	})
	if err != nil {
		return nil, err
	}

	steps := []string{
		`DELETE FROM photo WHERE submission_id IN (SELECT id FROM submission WHERE user_id = $1)`,
		`UPDATE submission SET comment = NULL, deleted_at = COALESCE(deleted_at, NOW()) WHERE user_id = $1`,
		`DELETE FROM saved_place WHERE user_id = $1`,
		`DELETE FROM collection WHERE user_id = $1`,
		`DELETE FROM user_profile_need WHERE user_id = $1`,
		`DELETE FROM user_need_priority WHERE user_id = $1`,
		`DELETE FROM auth_session WHERE user_id = $1`,
		`DELETE FROM user_token WHERE user_id = $1`,
		`DELETE FROM report WHERE reporter_id = $1`,
		`DELETE FROM user_block WHERE blocker_id = $1 OR blocked_id = $1`,
		`UPDATE place SET source_url = NULL, google_ftid = NULL WHERE created_by = $1`,
		`UPDATE "user" SET
		     email = 'eliminado-' || id || '@eliminado.invalid',
		     username = 'Cuenta eliminada',
		     password_hash = md5(random()::text || clock_timestamp()::text || id::text),
		     email_verified_at = NULL, terms_accepted_at = NULL, terms_version = NULL,
		     age_confirmed_at = NULL, accessibility_profile_consent_at = NULL,
		     accessibility_profile_consent_version = NULL, role = 'user',
		     username_derived = FALSE,
		     deleted_at = NOW(), anonymized_at = NOW(), updated_at = NOW()
		 WHERE id = $1`,
	}
	for _, q := range steps {
		if _, err := tx.Exec(ctx, q, userID); err != nil {
			return nil, err
		}
	}
	for _, p := range pairs {
		if r.rec != nil {
			if err := r.rec(ctx, tx, p.place, p.crit); err != nil {
				return nil, err
			}
		}
	}
	return keys, nil
}

func (r *pgAccountRepository) UpdateAlias(ctx context.Context, userID int64, alias string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE "user" SET username = $2, username_derived = FALSE, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL`, userID, alias)
	return err
}

// AccountExport es el contenido de la exportacion de datos del usuario.
type AccountExport struct {
	ExportedAt time.Time        `json:"exported_at"`
	Account    map[string]any   `json:"account"`
	Profile    map[string]any   `json:"accessibility_profile"`
	Saved      []map[string]any `json:"saved_places"`
	Collection []map[string]any `json:"collections"`
	Ratings    []map[string]any `json:"submissions"`
	Answers    []map[string]any `json:"answers"`
	Blocks     int              `json:"blocked_users_count"`
	Reports    []map[string]any `json:"reports_sent"`
}

func collect(ctx context.Context, db *pgxpool.Pool, q string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if out == nil {
		out = []map[string]any{}
	}
	return out, err
}

func (r *pgAccountRepository) Export(ctx context.Context, userID int64) (*AccountExport, error) {
	exp := &AccountExport{ExportedAt: time.Now().UTC()}
	rows, err := r.db.Query(ctx,
		`SELECT id, code, username, email, email_verified_at, created_at, terms_accepted_at, terms_version,
		        age_confirmed_at, role FROM "user" WHERE id = $1 AND deleted_at IS NULL`, userID)
	if err != nil {
		return nil, err
	}
	acc, err := pgx.CollectOneRow(rows, pgx.RowToMap)
	if err != nil {
		return nil, err
	}
	exp.Account = acc

	rows, err = r.db.Query(ctx,
		`SELECT accessibility_profile_consent_at AS consent_at,
		        accessibility_profile_consent_version AS consent_version,
		        COALESCE((SELECT array_agg(need_key ORDER BY need_key) FROM user_profile_need WHERE user_id = $1), '{}') AS needs,
		        COALESCE((SELECT jsonb_object_agg(c.key, p.level) FROM user_need_priority p
		                    JOIN criterion c ON c.id = p.criterion_id WHERE p.user_id = $1), '{}'::jsonb) AS priorities
		 FROM "user" WHERE id = $1`, userID)
	if err != nil {
		return nil, err
	}
	if exp.Profile, err = pgx.CollectOneRow(rows, pgx.RowToMap); err != nil {
		return nil, err
	}
	if exp.Saved, err = collect(ctx, r.db,
		`SELECT sp.place_id, p.name, sp.created_at FROM saved_place sp JOIN place p ON p.id = sp.place_id
		 WHERE sp.user_id = $1 ORDER BY sp.created_at DESC`, userID); err != nil {
		return nil, err
	}
	if exp.Collection, err = collect(ctx, r.db,
		`SELECT c.id, c.name, c.is_default, c.created_at,
		        COALESCE((SELECT array_agg(cp.place_id) FROM collection_place cp WHERE cp.collection_id = c.id), '{}') AS place_ids
		 FROM collection c WHERE c.user_id = $1 AND c.deleted_at IS NULL`, userID); err != nil {
		return nil, err
	}
	if exp.Ratings, err = collect(ctx, r.db,
		`SELECT s.id, s.place_id, pl.name AS place_name, s.comment, s.created_at, s.updated_at,
		        COALESCE((SELECT json_agg(json_build_object('url', p.url, 'slot', p.suggested_slot, 'created_at', p.created_at))
		                  FROM photo p WHERE p.submission_id = s.id AND p.deleted_at IS NULL), '[]'::json) AS photos
		 FROM submission s JOIN place pl ON pl.id = s.place_id
		 WHERE s.user_id = $1 AND s.deleted_at IS NULL ORDER BY s.created_at DESC`, userID); err != nil {
		return nil, err
	}
	if exp.Answers, err = collect(ctx, r.db,
		`SELECT c.place_id, cr.key AS criterion, o.label AS answer, c.created_at, c.updated_at
		 FROM contribution c JOIN criterion cr ON cr.id = c.criterion_id
		 JOIN answer_option o ON o.id = c.answer_option_id
		 WHERE c.user_id = $1 AND c.deleted_at IS NULL ORDER BY c.updated_at DESC`, userID); err != nil {
		return nil, err
	}
	if err = r.db.QueryRow(ctx, `SELECT COUNT(*) FROM user_block WHERE blocker_id = $1`, userID).Scan(&exp.Blocks); err != nil {
		return nil, err
	}
	if exp.Reports, err = collect(ctx, r.db,
		`SELECT target_type, target_id, reason, status, created_at FROM report WHERE reporter_id = $1 ORDER BY created_at DESC`, userID); err != nil {
		return nil, err
	}
	return exp, nil
}
