package repositories

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SitemapEntry es un lugar indexable: verificado y con datos reales de
// accesibilidad (al menos una respuesta definida).
type SitemapEntry struct {
	ID        int64     `db:"id" json:"id"`
	Name      string    `db:"name" json:"name"`
	Address   *string   `db:"address" json:"address,omitempty"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// SitemapRepository lista los lugares que pueden aparecer en sitemap.xml.
type SitemapRepository interface {
	// List devuelve lugares con id > afterID, por id. offset se mantiene para
	// clientes antiguos: recorrer todo el catalogo con el es cada vez mas lento.
	List(ctx context.Context, limit, offset int, afterID int64) ([]SitemapEntry, error)
}

type pgSitemapRepository struct{ db *pgxpool.Pool }

func NewSitemapRepository(db *pgxpool.Pool) SitemapRepository { return &pgSitemapRepository{db: db} }

var _ SitemapRepository = (*pgSitemapRepository)(nil)

func (r *pgSitemapRepository) List(ctx context.Context, limit, offset int, afterID int64) ([]SitemapEntry, error) {
	rows, err := r.db.Query(ctx,
		`SELECT p.id, p.name, p.address,
		        GREATEST(p.updated_at, COALESCE((SELECT MAX(c.last_contribution_at) FROM place_criterion_cache c
		                                         WHERE c.place_id = p.id), p.updated_at)) AS updated_at
		 FROM place p
		 WHERE p.deleted_at IS NULL AND p.moderation_status = 'verified' AND p.published
		   AND p.id > $3
		   AND EXISTS (SELECT 1 FROM place_criterion_cache c
		               WHERE c.place_id = p.id AND (c.n_yes + c.n_no) > 0)
		 ORDER BY p.id LIMIT $1 OFFSET $2`, limit, offset, afterID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[SitemapEntry])
}
