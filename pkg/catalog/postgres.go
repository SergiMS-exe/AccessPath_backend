package catalog

import (
	"context"
	"errors"

	"accesspath/pkg/textsearch"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SourceOverture es el source con el que se cargan los datos de Overture Maps.
const SourceOverture = "overture"

// OperatingStatusPermanentlyClosed es el valor de operating_status de Overture
// para un sitio cerrado definitivamente. No debe importarse.
const OperatingStatusPermanentlyClosed = "permanently_closed"

// itemColumns es la proyeccion comun a todas las consultas del catalogo.
// El mapeo a Item es por nombre (tags `db`), no por orden.
const itemColumns = `id, source, name, address, city, region, postcode, country,
	latitude, longitude, category, subcategory, confidence, operating_status,
	phones, websites, refreshed_at`

// postgresProvider implementa Provider sobre la tabla geo.place_catalog.
type postgresProvider struct {
	db     *pgxpool.Pool
	source string
}

// NewPostgresProvider construye el proveedor sobre el catalogo cargado en
// PostgreSQL. source permite reutilizar la misma tabla para otras fuentes.
func NewPostgresProvider(db *pgxpool.Pool, source string) Provider {
	if source == "" {
		source = SourceOverture
	}
	return &postgresProvider{db: db, source: source}
}

var _ Provider = (*postgresProvider)(nil)

func (p *postgresProvider) Source() string { return p.source }

func (p *postgresProvider) Search(ctx context.Context, query string, limit int) ([]Item, error) {
	return p.search(ctx, query, limit, nil)
}

// SearchWithCategories aplica la categoria normalizada en SQL para que el
// LIMIT cuente solo resultados que cumplen el filtro. Se usa
// accesspath.place_category, la misma funcion que rellena place.category.
func (p *postgresProvider) SearchWithCategories(ctx context.Context, query string, limit int, categories []string) ([]Item, error) {
	return p.search(ctx, query, limit, categories)
}

var _ CategorySearcher = (*postgresProvider)(nil)

func (p *postgresProvider) search(ctx context.Context, query string, limit int, categories []string) ([]Item, error) {
	if limit <= 0 {
		limit = 10
	}

	// Primero se reune un numero acotado de candidatos con ramas indexables
	// (ver textsearch.Candidates) y solo esos se puntuan y ordenan. Antes se
	// ordenaban TODAS las coincidencias y unas pocas busquedas simultaneas
	// agotaban el pool y bloqueaban el resto de la API (docs/RENDIMIENTO.md).
	//
	// Todo se compara contra las columnas generadas `search_name` /
	// `search_address`, ya normalizadas (sin acentos ni dieresis, en
	// minusculas), y el texto se normaliza con la misma funcion: escribir
	// "guelu" encuentra "Güelu" y "sidreria" encuentra "Sidrería de Diego".
	cands, args := textsearch.Candidates(textsearch.Source{
		Table: "geo.place_catalog pc",
		Alias: "pc",
		Key:   "source, id",
		Where: `COALESCE(pc.operating_status, 'open') <> 'permanently_closed'
			AND (cardinality(COALESCE($2::text[], ARRAY[]::text[])) = 0
			     OR accesspath.place_category(pc.category) = ANY(COALESCE($2::text[], ARRAY[]::text[])))`,
	}, query, []any{query, categories, limit})

	// CacheDescribe planifica con los valores reales: con un plan generico
	// PostgreSQL no sabe si el texto es comun o raro y puede elegir mal.
	rows, err := p.db.Query(ctx,
		`WITH `+cands+`
		 SELECT `+itemColumns+`
		 FROM geo.place_catalog JOIN cand USING (source, id)
		 ORDER BY
		     (search_name = accesspath.normalize_text($1)) DESC,
		     starts_with(search_name, accesspath.normalize_text($1)) DESC,
		     word_similarity(accesspath.normalize_text($1), search_name) DESC,
		     similarity(search_name, accesspath.normalize_text($1)) DESC,
		     confidence DESC NULLS LAST,
		     refreshed_at DESC NULLS LAST
		 LIMIT $3`,
		append([]any{pgx.QueryExecModeCacheDescribe}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Item])
}

func (p *postgresProvider) Details(ctx context.Context, source, externalID string) (*Item, error) {
	if source == "" {
		source = p.source
	}

	rows, err := p.db.Query(ctx,
		`SELECT `+itemColumns+`
		 FROM geo.place_catalog
		 WHERE source = $1 AND id = $2`,
		source, externalID)
	if err != nil {
		return nil, err
	}
	item, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Item])
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (p *postgresProvider) Nearby(ctx context.Context, lat, lng, radiusMeters float64, name string) ([]Item, error) {
	minLat, maxLat, minLng, maxLng := BoundingBox(lat, lng, radiusMeters)

	rows, err := p.db.Query(ctx,
		`SELECT `+itemColumns+`
		 FROM geo.place_catalog
		 WHERE latitude BETWEEN $1 AND $2
		   AND longitude BETWEEN $3 AND $4
		   AND COALESCE(operating_status, 'open') <> 'permanently_closed'
		   AND similarity(search_name, accesspath.normalize_text($5)) > 0.1
		 ORDER BY similarity(search_name, accesspath.normalize_text($5)) DESC, confidence DESC NULLS LAST
		 LIMIT 20`,
		minLat, maxLat, minLng, maxLng, name)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Item])
}
