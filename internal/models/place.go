package models

import "time"

type Place struct {
	ID          int64   `db:"id" json:"id"`
	Code        string  `db:"code" json:"code"`
	Name        string  `db:"name" json:"name"`
	Address     *string `db:"address" json:"address,omitempty"`
	Latitude    float64 `db:"latitude" json:"latitude"`
	Longitude   float64 `db:"longitude" json:"longitude"`
	Description *string `db:"description" json:"description,omitempty"`
	// Source indica el origen del dato: 'overture' o 'community'.
	Source string `db:"source" json:"source"`
	// Category: restaurant, cafe, hotel, museum, theater, library, shop, mall,
	// hospital, pharmacy, park, transport u other.
	Category string `db:"category" json:"category"`
	// ExternalID es el id del sitio en el proveedor de origen (GERS id, place id).
	ExternalID *string `db:"external_id" json:"external_id,omitempty"`
	// GoogleFTID es el feature id del enlace de Google; se guarda como
	// trazabilidad y para futuras comprobaciones, no para deduplicar.
	GoogleFTID *string `db:"google_ftid" json:"google_ftid,omitempty"`
	// SourceURL es el enlace que aporto el usuario, si lo hubo.
	SourceURL *string `db:"source_url" json:"source_url,omitempty"`
	// Published significa "tiene datos de accesibilidad" (NO es moderacion).
	Published bool `db:"published" json:"published"`
	// ModerationStatus: verified | pending | rejected.
	ModerationStatus string     `db:"moderation_status" json:"moderation_status"`
	CreatedBy        int64      `db:"created_by" json:"created_by"`
	CreatedAt        time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt        *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

// Redact elimina de una respuesta publica los datos que solo interesan a su
// autor: created_by (se deja a 0 porque las apps instaladas lo exigen como
// campo), source_url y google_ftid.
func (p *Place) Redact() {
	p.CreatedBy = 0
	p.SourceURL = nil
	p.GoogleFTID = nil
}

// PlaceWithDistance es un lugar con la distancia al punto de consulta
// (GET /places/nearby).
type PlaceWithDistance struct {
	Place
	Distance float64 `db:"distance" json:"distance"`
	// Dimensions y OverallState NO vienen de SQL: los calcula el servicio a
	// partir del cache de accesibilidad (mismo formato que PlaceMapItem, que
	// es lo que devuelve GET /places/map). Con db:"-" el escaneo por nombre
	// los ignora, asi que la columna `distance` sigue mapendose igual.
	Dimensions   []DimensionScore   `db:"-" json:"dimensions"`
	OverallState AccessibilityState `db:"-" json:"overall_state"`
}

// PlaceDetail is returned by GET /places/:id: place + accessibility breakdown
// (por dimension y criterio) + submissions ("que cuenta la gente").
type PlaceDetail struct {
	Place
	Accessibility PlaceAccessibility      `json:"accessibility"`
	Submissions   []SubmissionWithDetails `json:"submissions"`
	// SubmissionsTotal cuenta todas las valoraciones, no solo las incluidas.
	SubmissionsTotal int `json:"submissions_total"`
	// HasMySubmission y MySubmission solo se rellenan con sesion; la respuesta
	// personalizada nunca entra en cachés compartidas.
	HasMySubmission bool          `json:"has_my_submission"`
	MySubmission    *MySubmission `json:"my_submission,omitempty"`
}

// CreatePlaceRequest: created_by NO viene del body, se deriva del token.
// Los campos marcados con json:"-" los rellena el servicio (importacion desde
// catalogo o creacion comunitaria); un cliente no puede fijarlos.
type CreatePlaceRequest struct {
	Name        string  `json:"name" binding:"required"`
	Address     *string `json:"address"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Description *string `json:"description"`
	CreatedBy   int64   `json:"-"`

	// Category es la categoria cruda (catalogo o cliente); el SQL la normaliza.
	Category         *string `json:"-"`
	Source           *string `json:"-"`
	ExternalID       *string `json:"-"`
	GoogleFTID       *string `json:"-"`
	SourceURL        *string `json:"-"`
	ModerationStatus *string `json:"-"`
}

// PlaceSearchItem es un resultado del buscador de lugares. Los cuatro
// primeros campos son el contrato que ya consume la app movil; el resto
// permite importar la ficha sin ambiguedad.
type PlaceSearchItem struct {
	PlaceID       string `json:"place_id"`
	Description   string `json:"description"`
	MainText      string `json:"main_text"`
	SecondaryText string `json:"secondary_text"`

	Source         string   `json:"source"`
	ExternalID     string   `json:"external_id"`
	Address        *string  `json:"address,omitempty"`
	Latitude       *float64 `json:"latitude,omitempty"`
	Longitude      *float64 `json:"longitude,omitempty"`
	Category       *string  `json:"category,omitempty"`
	DistanceMeters *float64 `json:"distance_meters,omitempty"`
	// LocalPlaceID se rellena si el sitio ya existe en nuestra tabla place.
	LocalPlaceID *int64 `json:"local_place_id,omitempty"`
}

type UpdatePlaceRequest struct {
	Name        string  `json:"name" binding:"required"`
	Address     *string `json:"address"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Description *string `json:"description"`
}

type PlaceFilters struct {
	Search   string
	Limit    int
	Offset   int
	Criteria *CriteriaFilter
}

// CriteriaFilter filtra lugares por categoria y por el estado de criterios.
// Groups se combinan con Y; las claves dentro de un grupo, con O (p. ej.
// ascensor O sin desniveles). Los umbrales los rellena el servicio desde
// config/accessibility.json.
type CriteriaFilter struct {
	Groups         [][]string
	IncludePartial bool
	ConfirmedOnly  bool
	Categories     []string

	FavorablePct    int
	DesfavorablePct int
	MinDefined      int
	MaxAgeDays      int
}

// Active indica si el filtro restringe algo.
func (f *CriteriaFilter) Active() bool {
	return f != nil && (len(f.Groups) > 0 || len(f.Categories) > 0)
}

// SearchOptions agrupa los parametros del buscador de lugares. Latitude y
// Longitude son opcionales: si vienen, cada resultado incluye la distancia.
// Criteria aplica los mismos filtros que /places, /places/map y /places/nearby.
type SearchOptions struct {
	Query     string
	Latitude  *float64
	Longitude *float64
	Limit     int
	Criteria  *CriteriaFilter
}

// PlaceListResult wraps the paginated list response for GET /places.
type PlaceListResult struct {
	Places []PlaceMapItem `json:"places"`
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
	// Suggestions solo aparece cuando el filtro activo no devuelve resultados:
	// alternativas ordenadas de relajacion para que el cliente ofrezca un clic.
	Suggestions []FilterSuggestion `json:"suggestions,omitempty"`
}

// Acciones de FilterSuggestion. El cliente puede reconstruir la peticion a
// partir de estos campos sin interpretar el texto de label.
const (
	FilterSuggestionIncludePartial  = "include_partial"
	FilterSuggestionRemoveConfirmed = "remove_confirmed_only"
	FilterSuggestionRemoveCriterion = "remove_criterion"
	FilterSuggestionRemoveCategory  = "remove_category"
	FilterSuggestionClearFilters    = "clear_filters"
)

// FilterSuggestion es una relajacion concreta del filtro que no dio
// resultados. Label es texto listo para mostrar y los campos restantes
// indican que parametro cambiar.
type FilterSuggestion struct {
	Action       string `json:"action"`
	Label        string `json:"label"`
	CriterionKey string `json:"criterion_key,omitempty"`
	Category     string `json:"category,omitempty"`
}

type BoundsFilter struct {
	MinLat   float64
	MaxLat   float64
	MinLng   float64
	MaxLng   float64
	Limit    int
	Criteria *CriteriaFilter
}

type NearbyFilter struct {
	Lat      float64
	Lng      float64
	Radius   float64
	Limit    int
	Offset   int
	Criteria *CriteriaFilter
}
