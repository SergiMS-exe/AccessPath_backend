package catalog

import (
	"context"
	"errors"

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

	// El predicado usa las tres formas indexables de PostgreSQL:
	//
	//   search_name ILIKE '%q%'     -> indice GIN/GiST de trigramas (subcadena)
	//   search_address ILIKE '%q%'  -> indice GIN de trigramas (subcadena)
	//   search_name %> q            -> indice GiST de trigramas (palabra similar)
	//
	// El predicado anterior (strpos(lower(name), ...) OR
	// strpos(lower(COALESCE(address, '')), ...) OR similarity(name, $1) > 0.2)
	// no era indexable y PostgreSQL caia en un Seq Scan: el coste crecia
	// linealmente con el tamano del catalogo (72 ms con 14.552 filas, ~10 s
	// con las 2,2 M de Espana).
	//
	// `%>` es el operador de word_similarity: solo lo soporta el indice GiST
	// de pg_trgm. Devuelve los nombres que contienen una palabra similar a la
	// consulta, que es lo que espera un buscador de sitios ("reactiva" ->
	// "Reactiva Lugones"), y es mucho mas selectivo que la similitud global:
	// con 56.856 filas devuelve 1 resultado en vez de 48, y el indice entrega
	// 53 candidatos en vez de 4.619.
	//
	// Todo se compara contra las columnas generadas `search_name` /
	// `search_address`, que ya estan normalizadas (sin acentos ni dieresis,
	// en minusculas). El texto de busqueda se normaliza con la misma funcion
	// (accesspath.immutable_unaccent) para que los dos lados usen exactamente
	// la misma regla: escribir "guelu" encuentra "Güelu" y "sidreria"
	// encuentra "Sidrería de Diego".
	rows, err := p.db.Query(ctx,
		`SELECT `+itemColumns+`
		 FROM geo.place_catalog
		 WHERE COALESCE(operating_status, 'open') <> 'permanently_closed'
		   AND (
		         search_name ILIKE '%' || accesspath.like_escape(accesspath.normalize_text($1)) || '%' ESCAPE '\'
		      OR search_address ILIKE '%' || accesspath.like_escape(accesspath.normalize_text($1)) || '%' ESCAPE '\'
		      OR search_name %> accesspath.normalize_text($1)
		   )
		   AND (
		         cardinality(COALESCE($2::text[], ARRAY[]::text[])) = 0
		         OR accesspath.place_category(category) = ANY(COALESCE($2::text[], ARRAY[]::text[]))
		   )
		 ORDER BY
		     (search_name = accesspath.normalize_text($1)) DESC,
		     starts_with(search_name, accesspath.normalize_text($1)) DESC,
		     word_similarity(accesspath.normalize_text($1), search_name) DESC,
		     similarity(search_name, accesspath.normalize_text($1)) DESC,
		     confidence DESC NULLS LAST,
		     refreshed_at DESC NULLS LAST
		 LIMIT $3`,
		query, categories, limit)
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
