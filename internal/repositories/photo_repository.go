package repositories

import (
	"context"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SavePhotoInput agrupa los datos para insertar una foto.
type SavePhotoInput struct {
	SubmissionID   int64
	ContributionID *int64
	URL            string
	ObjectKey      *string
	ThumbURL       *string
	ThumbObjectKey *string
	Label          *string
	Description    *string
	ClientID       *string
}

type PhotoRepository interface {
	SaveTx(ctx context.Context, tx pgx.Tx, in SavePhotoInput) (*models.Photo, error)
	FindBySubmissionIDs(ctx context.Context, submissionIDs []int64) ([]models.Photo, error)
	// CountLiveTx cuenta las fotos vivas de la valoracion dentro de la TX. Debe
	// llamarse con la fila de submission ya bloqueada (GetOrCreateLiveTx la
	// actualiza, por lo que las peticiones simultaneas se serializan).
	CountLiveTx(ctx context.Context, tx pgx.Tx, submissionID int64) (int, error)
	// ContributionBelongsTx indica si la contribucion viva pertenece al usuario
	// y al lugar indicados.
	ContributionBelongsTx(ctx context.Context, tx pgx.Tx, contributionID, userID, placeID int64) (bool, error)
	// FindLiveByClientIDsTx devuelve los client_id ya guardados en la valoracion.
	FindLiveByClientIDsTx(ctx context.Context, tx pgx.Tx, submissionID int64, clientIDs []string) (map[string]bool, error)
	// FindLiveByIDTx devuelve una foto viva (para validar propiedad).
	FindLiveByIDTx(ctx context.Context, tx pgx.Tx, id int64) (*models.Photo, error)
	// UpdateMetaTx cambia etiqueta/descripcion. Si cambia la etiqueta se
	// desvincula de la respuesta para que el servidor la vuelva a vincular.
	UpdateMetaTx(ctx context.Context, tx pgx.Tx, id int64, label, description *string, labelChanged, descChanged bool) error
	// SoftDeleteTx marca la foto como borrada y devuelve sus claves de objeto.
	SoftDeleteTx(ctx context.Context, tx pgx.Tx, id int64) error
}

type pgPhotoRepository struct {
	db *pgxpool.Pool
}

func NewPhotoRepository(db *pgxpool.Pool) PhotoRepository {
	return &pgPhotoRepository{db: db}
}

var _ PhotoRepository = (*pgPhotoRepository)(nil)

const photoColumns = `id, code, submission_id, contribution_id, url, object_key, suggested_slot, description, client_id, thumb_url, thumb_object_key, created_at, updated_at, deleted_at`

// SaveTx inserta una foto de una submission.
func (r *pgPhotoRepository) SaveTx(ctx context.Context, tx pgx.Tx, in SavePhotoInput) (*models.Photo, error) {
	rows, err := tx.Query(ctx,
		`INSERT INTO photo (submission_id, contribution_id, url, object_key, suggested_slot, description, client_id, thumb_url, thumb_object_key)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 RETURNING `+photoColumns,
		in.SubmissionID, in.ContributionID, in.URL, in.ObjectKey, in.Label, in.Description, in.ClientID, in.ThumbURL, in.ThumbObjectKey)
	if err != nil {
		return nil, err
	}
	photo, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Photo])
	if err != nil {
		return nil, err
	}
	return &photo, nil
}

// FindBySubmissionIDs devuelve las fotos vivas de un conjunto de submissions.
func (r *pgPhotoRepository) FindBySubmissionIDs(ctx context.Context, submissionIDs []int64) ([]models.Photo, error) {
	if len(submissionIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx,
		`SELECT `+photoColumns+`
		 FROM photo
		 WHERE submission_id = ANY($1) AND deleted_at IS NULL AND hidden_at IS NULL
		 ORDER BY created_at, id`, submissionIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.Photo])
}

func (r *pgPhotoRepository) CountLiveTx(ctx context.Context, tx pgx.Tx, submissionID int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM photo WHERE submission_id = $1 AND deleted_at IS NULL`, submissionID).Scan(&n)
	return n, err
}

func (r *pgPhotoRepository) ContributionBelongsTx(ctx context.Context, tx pgx.Tx, contributionID, userID, placeID int64) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM contribution
		   WHERE id = $1 AND user_id = $2 AND place_id = $3 AND deleted_at IS NULL)`,
		contributionID, userID, placeID).Scan(&ok)
	return ok, err
}

func (r *pgPhotoRepository) FindLiveByClientIDsTx(ctx context.Context, tx pgx.Tx, submissionID int64, clientIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(clientIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx,
		`SELECT client_id FROM photo
		 WHERE submission_id = $1 AND deleted_at IS NULL AND client_id = ANY($2)`, submissionID, clientIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r *pgPhotoRepository) FindLiveByIDTx(ctx context.Context, tx pgx.Tx, id int64) (*models.Photo, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+photoColumns+` FROM photo WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return nil, err
	}
	p, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.Photo])
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *pgPhotoRepository) UpdateMetaTx(ctx context.Context, tx pgx.Tx, id int64, label, description *string, labelChanged, descChanged bool) error {
	_, err := tx.Exec(ctx,
		`UPDATE photo SET
		     suggested_slot  = CASE WHEN $4 THEN $2 ELSE suggested_slot END,
		     description     = CASE WHEN $5 THEN $3 ELSE description END,
		     contribution_id = CASE WHEN $4 THEN NULL ELSE contribution_id END,
		     updated_at      = NOW()
		 WHERE id = $1 AND deleted_at IS NULL`, id, label, description, labelChanged, descChanged)
	return err
}

func (r *pgPhotoRepository) SoftDeleteTx(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx,
		`UPDATE photo SET deleted_at = NOW(), contribution_id = NULL, updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL`, id)
	return err
}
