package repositories

import (
	"context"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SavedPlaceRepository define las operaciones del repositorio de sitios
// guardados (favoritos) del usuario. La implementacion concreta es privada.
type SavedPlaceRepository interface {
	// List devuelve los sitios guardados del usuario, del mas reciente al
	// mas antiguo. Los lugares borrados (soft delete) no aparecen.
	List(ctx context.Context, userID int64) ([]models.Place, error)
	// Save guarda un sitio. Es idempotente: si ya estaba guardado no hace
	// nada. Si el lugar no existe o esta borrado devuelve pgx.ErrNoRows.
	Save(ctx context.Context, userID, placeID int64) error
	// Remove quita un sitio de la lista. Es idempotente: si no estaba
	// guardado no hace nada (y no es error).
	Remove(ctx context.Context, userID, placeID int64) error
	// IsSaved indica si el usuario tiene guardado ese sitio.
	IsSaved(ctx context.Context, userID, placeID int64) (bool, error)
}

type pgSavedPlaceRepository struct {
	db *pgxpool.Pool
}

func NewSavedPlaceRepository(db *pgxpool.Pool) SavedPlaceRepository {
	return &pgSavedPlaceRepository{db: db}
}

var _ SavedPlaceRepository = (*pgSavedPlaceRepository)(nil)

// List devuelve los sitios guardados del usuario (los que no estan borrados),
// ordenados por fecha de guardado (mas reciente primero).
func (r *pgSavedPlaceRepository) List(ctx context.Context, userID int64) ([]models.Place, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+placeColumnsP+`
		 FROM saved_place sp
		 JOIN place p ON p.id = sp.place_id
		 WHERE sp.user_id = $1
		   AND p.deleted_at IS NULL
		   AND p.moderation_status = 'verified'
		 ORDER BY sp.created_at DESC`,
		userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[models.Place])
}

// Save anade un sitio a la lista de guardados del usuario. Idempotente: si ya
// estaba guardado, el ON CONFLICT DO NOTHING lo deja como estaba (sin tocar la
// fecha de guardado original).
//
// El lugar tiene que existir y no estar borrado: si no, devuelve
// pgx.ErrNoRows y el servicio lo traduce a un 404.
func (r *pgSavedPlaceRepository) Save(ctx context.Context, userID, placeID int64) error {
	var exists bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM place WHERE id = $1 AND deleted_at IS NULL)`,
		placeID).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return pgx.ErrNoRows
	}

	_, err = r.db.Exec(ctx,
		`INSERT INTO saved_place (user_id, place_id)
		 VALUES ($1, $2)
		 ON CONFLICT DO NOTHING`,
		userID, placeID)
	return err
}

// Remove quita un sitio de la lista de guardados. Idempotente: si el sitio no
// estaba guardado el DELETE no afecta a ninguna fila y no es error.
func (r *pgSavedPlaceRepository) Remove(ctx context.Context, userID, placeID int64) error {
	_, err := r.db.Exec(ctx,
		`DELETE FROM saved_place WHERE user_id = $1 AND place_id = $2`,
		userID, placeID)
	return err
}

// IsSaved indica si el usuario tiene guardado ese sitio.
func (r *pgSavedPlaceRepository) IsSaved(ctx context.Context, userID, placeID int64) (bool, error) {
	var saved bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM saved_place WHERE user_id = $1 AND place_id = $2)`,
		userID, placeID).Scan(&saved)
	if err != nil {
		return false, err
	}
	return saved, nil
}
