package services

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	"accesspath/internal/config"
	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"
	"accesspath/pkg/catalog"
	"accesspath/pkg/gmaplink"

	"github.com/jackc/pgx/v5"
)

// Errores de dominio del package services. Mantenemos estos sentinels para
// que los services ya existentes puedan seguir usandolos sin cambios; el
// helper apperr.FromService los reconoce y los traduce a respuestas HTTP
// consistentes.
var (
	// ErrPlaceClosedPermanently: el sitio figura como cerrado definitivamente
	// en el catalogo; no tiene sentido importarlo ni valorarlo.
	ErrPlaceClosedPermanently = errors.New("place is permanently closed")
	// ErrCatalogItemNotFound: el (source, external_id) no esta en el catalogo.
	ErrCatalogItemNotFound = errors.New("catalog item not found")
	// ErrCatalogUnavailable: no hay proveedor de catalogo configurado.
	ErrCatalogUnavailable = errors.New("places catalog not configured")
)

const (
	// matchRadiusMeters es la distancia maxima para considerar que un enlace
	// y una ficha del catalogo son el mismo sitio.
	matchRadiusMeters = 50
	// minNameScore es el umbral de similitud de nombre para ese match.
	minNameScore = 0.3
	// communityDedupeMeters es el radio para no crear duplicados comunitarios.
	communityDedupeMeters = 50
	// maxSearchResults acota el buscador (catalogo + lugares propios).
	maxSearchResults = 10
	// moderationPending marca los sitios creados por usuarios.
	moderationPending = "pending"
	// sourceCommunity marca el origen de los sitios creados por usuarios.
	sourceCommunity = "community"
)

// LinkResolver abstrae pkg/gmaplink para poder testear el servicio sin red.
type LinkResolver interface {
	Resolve(ctx context.Context, rawURL string) (*gmaplink.Link, error)
}

type PlaceService interface {
	GetAll(ctx context.Context, filters models.PlaceFilters) (*models.PlaceListResult, error)
	GetByBounds(ctx context.Context, filters models.BoundsFilter) ([]models.PlaceMapItem, error)
	GetNearby(ctx context.Context, filters models.NearbyFilter) ([]models.PlaceWithDistance, error)
	// GetByID incluye las submissionsLimit valoraciones mas recientes.
	GetByID(ctx context.Context, id, viewerID int64, submissionsLimit int) (*models.PlaceDetail, error)
	Create(ctx context.Context, req models.CreatePlaceRequest) (*models.Place, error)
	Update(ctx context.Context, id, userID int64, req models.UpdatePlaceRequest) (*models.Place, error)
	Delete(ctx context.Context, id, userID int64) error
	Search(ctx context.Context, opts models.SearchOptions) ([]models.PlaceSearchItem, error)
	SuggestFilters(ctx context.Context, criteria *models.CriteriaFilter) ([]models.FilterSuggestion, error)
	// ImportFromCatalog devuelve el lugar del catalogo ya copiado a place.
	// Si placeID > 0 se ignora el catalogo y se devuelve ese lugar local
	// (un resultado de busqueda que ya existe en la BD).
	ImportFromCatalog(ctx context.Context, source, externalID string, placeID, userID int64) (*models.Place, error)
	ResolveLink(ctx context.Context, rawURL string) (*models.ResolvedLink, error)
	// CreateCommunity devuelve ademas si el lugar se creo (true) o si ya
	// existia uno parecido (false, con la fila existente).
	CreateCommunity(ctx context.Context, req models.CreateCommunityPlaceRequest, userID int64) (*models.Place, bool, error)
}

type pgPlaceService struct {
	repo          repositories.PlaceRepository
	accSvc        AccessibilityService
	submissionSvc SubmissionService
	catalog       catalog.Provider
	links         LinkResolver
}

func NewPlaceService(
	repo repositories.PlaceRepository,
	accSvc AccessibilityService,
	submissionSvc SubmissionService,
	catalogProvider catalog.Provider,
	linkResolver LinkResolver,
) PlaceService {
	return &pgPlaceService{
		repo:          repo,
		accSvc:        accSvc,
		submissionSvc: submissionSvc,
		catalog:       catalogProvider,
		links:         linkResolver,
	}
}

var _ PlaceService = (*pgPlaceService)(nil)

func (s *pgPlaceService) GetAll(ctx context.Context, filters models.PlaceFilters) (*models.PlaceListResult, error) {
	crit, err := s.prepareCriteria(ctx, "places.list", filters.Criteria)
	if err != nil {
		return nil, err
	}
	filters.Criteria = crit
	places, total, err := s.repo.FindAll(ctx, filters)
	if err != nil {
		return nil, apperr.Wrap("places.list", err)
	}
	items, err := enrichPlaceMapItems(ctx, s.repo, s.accSvc, places)
	if err != nil {
		return nil, apperr.Wrap("places.list", err)
	}
	result := &models.PlaceListResult{
		Places: items,
		Total:  total,
		Limit:  filters.Limit,
		Offset: filters.Offset,
	}
	if len(places) == 0 {
		result.Suggestions = SuggestFilterRelaxations(crit)
	}
	return result, nil
}

// SuggestFilters valida los filtros y devuelve las relajaciones posibles. El
// cliente lo usa cuando una busqueda filtrada no devuelve resultados.
func (s *pgPlaceService) SuggestFilters(ctx context.Context, criteria *models.CriteriaFilter) ([]models.FilterSuggestion, error) {
	crit, err := s.prepareCriteria(ctx, "places.filter_suggestions", criteria)
	if err != nil {
		return nil, err
	}
	return SuggestFilterRelaxations(crit), nil
}

// SuggestFilterRelaxations ordena alternativas concretas para relajar un
// filtro que no ha dado resultados. No consulta la base: solo transforma el
// filtro activo. Primero propone lo menos restrictivo (admitir parciales,
// quitar "solo confirmados"), despues quitar criterios y categorias uno a uno
// y, si hay varias restricciones, limpiar todo.
func SuggestFilterRelaxations(f *models.CriteriaFilter) []models.FilterSuggestion {
	if !f.Active() {
		return []models.FilterSuggestion{}
	}
	out := []models.FilterSuggestion{}
	hasCriteria := len(f.Groups) > 0

	if hasCriteria && !f.IncludePartial {
		out = append(out, models.FilterSuggestion{
			Action: models.FilterSuggestionIncludePartial,
			Label:  "Incluir también los resultados parciales (amarillo)",
		})
	}
	if hasCriteria && f.ConfirmedOnly {
		out = append(out, models.FilterSuggestion{
			Action: models.FilterSuggestionRemoveConfirmed,
			Label:  "Incluir datos sin confirmar",
		})
	}
	for _, group := range f.Groups {
		key := strings.Join(group, "|")
		labelKey := strings.Join(group, " o ")
		out = append(out, models.FilterSuggestion{
			Action:       models.FilterSuggestionRemoveCriterion,
			Label:        "Quitar el filtro «" + labelKey + "»",
			CriterionKey: key,
		})
	}
	for _, cat := range f.Categories {
		out = append(out, models.FilterSuggestion{
			Action:   models.FilterSuggestionRemoveCategory,
			Label:    "Quitar la categoría «" + cat + "»",
			Category: cat,
		})
	}

	restrictions := len(f.Groups) + len(f.Categories)
	if restrictions > 1 {
		out = append(out, models.FilterSuggestion{
			Action: models.FilterSuggestionClearFilters,
			Label:  "Quitar todos los filtros",
		})
	}
	return out
}

// GetByBounds devuelve los lugares del mapa enriquecidos con el estado por
// dimension y el estado global (color del marcador).
func (s *pgPlaceService) GetByBounds(ctx context.Context, filters models.BoundsFilter) ([]models.PlaceMapItem, error) {
	crit, err := s.prepareCriteria(ctx, "places.map", filters.Criteria)
	if err != nil {
		return nil, err
	}
	filters.Criteria = crit
	places, err := s.repo.FindByBounds(ctx, filters)
	if err != nil {
		return nil, apperr.Wrap("places.map", err)
	}
	items, err := enrichPlaceMapItems(ctx, s.repo, s.accSvc, places)
	if err != nil {
		return nil, apperr.Wrap("places.map", err)
	}
	return items, nil
}

// GetNearby devuelve los sitios cercanos (solo los que ya tienen
// valoraciones) enriquecidos con el estado por dimension y el estado global,
// igual que GetByBounds: el movil necesita el color del semaforo de cada
// sitio de la lista.
func (s *pgPlaceService) GetNearby(ctx context.Context, filters models.NearbyFilter) ([]models.PlaceWithDistance, error) {
	crit, err := s.prepareCriteria(ctx, "places.nearby", filters.Criteria)
	if err != nil {
		return nil, err
	}
	filters.Criteria = crit
	places, err := s.repo.FindNearby(ctx, filters)
	if err != nil {
		return nil, apperr.Wrap("places.nearby", err)
	}
	if len(places) == 0 {
		return []models.PlaceWithDistance{}, nil
	}

	ids := make([]int64, 0, len(places))
	for _, p := range places {
		ids = append(ids, p.ID)
	}
	rows, err := s.repo.GetAggRowsByPlaceIDs(ctx, ids)
	if err != nil {
		return nil, apperr.Wrap("places.nearby", err)
	}
	rowsByPlace := map[int64][]models.CriterionAggRow{}
	for _, row := range rows {
		rowsByPlace[row.PlaceID] = append(rowsByPlace[row.PlaceID], row)
	}

	for i := range places {
		dims := s.accSvc.BuildDimensions(rowsByPlace[places[i].ID])
		// La lista no necesita el desglose criterio a criterio.
		for j := range dims {
			dims[j].Criteria = nil
		}
		places[i].Redact()
		places[i].Dimensions = dims
		places[i].OverallState = s.accSvc.OverallState(dims)
	}
	return places, nil
}

// GetByID devuelve el detalle: place + desglose de accesibilidad + submissions.
// viewerID es el usuario autenticado (0 si es anonimo).
func (s *pgPlaceService) GetByID(ctx context.Context, id, viewerID int64, submissionsLimit int) (*models.PlaceDetail, error) {
	place, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("places.detail", "Place")
		}
		return nil, apperr.Wrap("places.detail", err)
	}
	// Pendientes y rechazados solo los ve su autor (viewerID 0 = anonimo).
	if place.ModerationStatus != "verified" && (viewerID <= 0 || place.CreatedBy != viewerID) {
		return nil, apperr.NotFound("places.detail", "Place")
	}
	rows, err := s.repo.GetAccessibilityRows(ctx, id)
	if err != nil {
		return nil, apperr.Wrap("places.detail", err)
	}
	submissions, err := s.submissionSvc.GetPage(ctx, id, viewerID, models.SubmissionPage{Limit: submissionsLimit})
	if err != nil {
		return nil, apperr.Wrap("places.detail", err)
	}
	total := len(submissions)
	if total >= submissionsLimit {
		if total, err = s.submissionSvc.CountByPlace(ctx, id, viewerID); err != nil {
			return nil, apperr.Wrap("places.detail", err)
		}
	}
	if submissions == nil {
		submissions = []models.SubmissionWithDetails{}
	}
	out := *place
	if viewerID <= 0 || place.CreatedBy != viewerID {
		out.Redact()
	}
	accessibility := s.accSvc.BuildPlaceAccessibility(rows)
	counts, err := s.repo.GetAnswerCounts(ctx, id)
	if err != nil {
		return nil, apperr.Wrap("places.detail", err)
	}
	applyMostVotedAnswers(&accessibility, counts)
	detail := &models.PlaceDetail{
		Place:         out,
		Accessibility: accessibility,
		Submissions:   submissions,

		SubmissionsTotal: total,
	}
	// Valoracion propia: se identifica por user_id (nunca por username).
	if viewerID > 0 {
		mine, err := s.submissionSvc.GetMine(ctx, viewerID, id)
		if err != nil {
			return nil, apperr.Wrap("places.detail", err)
		}
		if mine != nil {
			detail.MySubmission = mine
			detail.HasMySubmission = len(mine.Answers) > 0 || len(mine.Photos) > 0 ||
				(mine.Comment != nil && *mine.Comment != "")
		}
	}
	return detail, nil
}

func (s *pgPlaceService) Create(ctx context.Context, req models.CreatePlaceRequest) (*models.Place, error) {
	// Todo lugar creado por un usuario via POST /places nace pendiente de
	// moderacion y con origen comunitario; nunca se autoverifica.
	status := moderationPending
	req.ModerationStatus = &status
	if req.Source == nil {
		source := sourceCommunity
		req.Source = &source
	}
	place, err := s.repo.Create(ctx, req)
	if err != nil {
		return nil, apperr.Wrap("places.create", err)
	}
	return place, nil
}

func (s *pgPlaceService) Update(ctx context.Context, id, userID int64, req models.UpdatePlaceRequest) (*models.Place, error) {
	existing, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("places.update", "Place")
		}
		return nil, apperr.Wrap("places.update", err)
	}
	if existing.CreatedBy != userID {
		return nil, ErrNotOwner
	}
	if existing.Source != "" && existing.Source != sourceCommunity {
		return nil, apperr.Forbidden("places.update",
			"no se puede modificar un lugar importado del catalogo")
	}
	place, err := s.repo.Update(ctx, id, req)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("places.update", "Place")
		}
		return nil, apperr.Wrap("places.update", err)
	}
	return place, nil
}

func (s *pgPlaceService) Delete(ctx context.Context, id, userID int64) error {
	existing, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("places.delete", "Place")
		}
		return apperr.Wrap("places.delete", err)
	}
	if existing.CreatedBy != userID {
		return ErrNotOwner
	}
	if existing.Source != "" && existing.Source != sourceCommunity {
		return apperr.Forbidden("places.delete",
			"no se puede borrar un lugar importado del catalogo")
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return apperr.Wrap("places.delete", err)
	}
	return nil
}

// --- Buscador --------------------------------------------------------------

// Search busca en el catalogo local (Overture) y despues en los lugares
// comunitarios ya verificados. Los filtros de categoria y criterio se aplican
// igual que en listado, mapa y cercanos. El catalogo externo no tiene datos de
// accesibilidad: si hay filtros por criterio solo se consultan lugares locales
// valorados (el catalogo se omite porque "sin datos" nunca cumple).
func (s *pgPlaceService) Search(ctx context.Context, opts models.SearchOptions) ([]models.PlaceSearchItem, error) {
	if s.catalog == nil {
		return nil, ErrCatalogUnavailable
	}
	crit, err := s.prepareCriteria(ctx, "places.search", opts.Criteria)
	if err != nil {
		return nil, err
	}
	opts.Criteria = crit
	if opts.Limit <= 0 {
		opts.Limit = maxSearchResults
	}

	var items []catalog.Item
	if crit == nil || len(crit.Groups) == 0 {
		if crit != nil && len(crit.Categories) > 0 {
			items, err = s.searchCatalogWithCategories(ctx, opts.Query, opts.Limit, crit.Categories)
		} else {
			items, err = s.catalog.Search(ctx, opts.Query, opts.Limit)
		}
		if err != nil {
			return nil, apperr.Wrap("places.search", err)
		}
	}

	local, err := s.repo.SearchVerified(ctx, opts.Query, opts.Limit, crit)
	if err != nil {
		return nil, apperr.Wrap("places.search", err)
	}

	out := make([]models.PlaceSearchItem, 0, len(items)+len(local))
	for _, it := range items {
		si := catalogItemToSearchItem(it, opts)
		// Si el lugar ya existe en nuestra tabla place, marcarlo para que el
		// cliente pueda abrir la ficha local (con sus valoraciones) directamente.
		for _, p := range local {
			if localRepresentsCatalogItem(p, it) {
				id := p.ID
				si.LocalPlaceID = &id
				break
			}
		}
		out = append(out, si)
	}
	for _, p := range local {
		if isRepresented(p, items) {
			continue
		}
		out = append(out, localPlaceToSearchItem(p, opts))
	}
	return out, nil
}

// searchCatalogWithCategories usa el filtro SQL del proveedor cuando lo
// soporta; si no, busca y filtra en Go con la misma normalizacion.
func (s *pgPlaceService) searchCatalogWithCategories(ctx context.Context, query string, limit int, categories []string) ([]catalog.Item, error) {
	if cs, ok := s.catalog.(catalog.CategorySearcher); ok {
		return cs.SearchWithCategories(ctx, query, limit, categories)
	}
	items, err := s.catalog.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]catalog.Item, 0, len(items))
	for _, it := range items {
		raw := ""
		if it.Category != nil {
			raw = *it.Category
		}
		if catalog.MatchesCategory(raw, categories) {
			out = append(out, it)
		}
	}
	return out, nil
}

// --- Importacion -----------------------------------------------------------

// ImportFromCatalog copia una ficha del catalogo a nuestra tabla place.
// Idempotente por (source, external_id). Si placeID > 0 devuelve ese lugar
// local sin tocar el catalogo.
func (s *pgPlaceService) ImportFromCatalog(ctx context.Context, source, externalID string, placeID, userID int64) (*models.Place, error) {
	if placeID > 0 {
		place, err := s.repo.FindByID(ctx, placeID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, apperr.NotFound("places.import", "Place")
			}
			return nil, apperr.Wrap("places.import", err)
		}
		return place, nil
	}

	if s.catalog == nil {
		return nil, ErrCatalogUnavailable
	}
	if source == "" {
		source = s.catalog.Source()
	}
	if source != s.catalog.Source() {
		return nil, apperr.BadRequest("places.import", "places.unsupported_source",
			"origen de datos no soportado: "+source)
	}

	existing, err := s.repo.FindBySourceExternalID(ctx, source, externalID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Wrap("places.import", err)
	}

	item, err := s.catalog.Details(ctx, source, externalID)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			return nil, ErrCatalogItemNotFound
		}
		return nil, apperr.Wrap("places.import", err)
	}
	if item.OperatingStatus != nil &&
		strings.EqualFold(*item.OperatingStatus, catalog.OperatingStatusPermanentlyClosed) {
		return nil, ErrPlaceClosedPermanently
	}

	req := models.CreatePlaceRequest{
		Name:       item.Name,
		Address:    item.Address,
		Latitude:   item.Latitude,
		Longitude:  item.Longitude,
		CreatedBy:  userID,
		Source:     &source,
		ExternalID: &item.ExternalID,
		Category:   item.Category,
	}
	place, err := s.repo.Create(ctx, req)
	if err != nil {
		return nil, apperr.Wrap("places.import", err)
	}
	return place, nil
}

// --- Fallback por enlace ---------------------------------------------------

// ResolveLink lee un enlace de Google Maps compartido por el usuario y trata
// de encontrar el sitio en el catalogo. No usa ninguna API de Google: solo
// sigue la redireccion del acortador y parsea la URL final.
func (s *pgPlaceService) ResolveLink(ctx context.Context, rawURL string) (*models.ResolvedLink, error) {
	if s.links == nil {
		return nil, apperr.BadRequest("places.resolve_link", "places.link_disabled",
			"la resolucion de enlaces no esta habilitada")
	}

	link, err := s.links.Resolve(ctx, rawURL)
	if err != nil {
		return nil, linkError("places.resolve_link", err)
	}
	if !link.HasData() {
		return nil, apperr.BadRequest("places.resolve_link", "places.link_without_data",
			"el enlace no contiene un lugar")
	}

	res := &models.ResolvedLink{Matched: false}

	if s.catalog != nil && link.HasCoords() && link.Name != "" {
		candidates, err := s.catalog.Nearby(ctx, *link.Lat, *link.Lng, matchRadiusMeters, link.Name)
		if err != nil {
			return nil, apperr.Wrap("places.resolve_link", err)
		}
		if match, ok := catalog.BestMatch(candidates, *link.Lat, *link.Lng, link.Name,
			matchRadiusMeters, minNameScore); ok {
			item := match.Item
			res.Matched = true
			res.Catalog = &item
			return res, nil
		}
	}

	res.Prefill = &models.PlacePrefill{
		Name:       link.Name,
		Latitude:   link.Lat,
		Longitude:  link.Lng,
		GoogleFTID: link.FTID,
		SourceURL:  link.URL,
	}
	if link.Name == "" {
		res.Message = "el enlace no incluye el nombre del sitio; escribelo tu"
	}
	return res, nil
}

// CreateCommunity crea un sitio pendiente de moderacion. Si ya existe un
// lugar parecido a menos de 50 m, devuelve ese lugar en vez de duplicarlo.
func (s *pgPlaceService) CreateCommunity(ctx context.Context, req models.CreateCommunityPlaceRequest, userID int64) (*models.Place, bool, error) {
	existing, err := s.repo.FindSimilar(ctx, req.Latitude, req.Longitude, communityDedupeMeters, req.Name)
	switch {
	case err == nil:
		return existing, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, false, apperr.Wrap("places.community", err)
	}

	address := req.Address
	source := sourceCommunity
	status := moderationPending

	place, err := s.repo.Create(ctx, models.CreatePlaceRequest{
		Name:             req.Name,
		Address:          &address,
		Latitude:         req.Latitude,
		Longitude:        req.Longitude,
		Description:      req.Description,
		CreatedBy:        userID,
		Source:           &source,
		GoogleFTID:       req.GoogleFTID,
		SourceURL:        req.SourceURL,
		ModerationStatus: &status,
		Category:         req.Category,
	})
	if err != nil {
		return nil, false, apperr.Wrap("places.community", err)
	}
	return place, true, nil
}

// --- Helpers ---------------------------------------------------------------

func catalogItemToSearchItem(it catalog.Item, opts models.SearchOptions) models.PlaceSearchItem {
	item := models.PlaceSearchItem{
		PlaceID:       it.ExternalID,
		Description:   it.Name,
		MainText:      it.Name,
		SecondaryText: it.SecondaryText(),
		Source:        it.Source,
		ExternalID:    it.ExternalID,
		Address:       it.Address,
		Latitude:      &it.Latitude,
		Longitude:     &it.Longitude,
		Category:      normalizedCategoryPtr(it.Category),
	}
	if sec := item.SecondaryText; sec != "" {
		item.Description = it.Name + ", " + sec
	}
	if opts.Latitude != nil && opts.Longitude != nil {
		d := it.DistanceMeters(*opts.Latitude, *opts.Longitude)
		item.DistanceMeters = &d
	}
	return item
}

func localPlaceToSearchItem(p models.Place, opts models.SearchOptions) models.PlaceSearchItem {
	placeID := strconv.FormatInt(p.ID, 10)
	item := models.PlaceSearchItem{
		PlaceID:       placeID,
		Description:   p.Name,
		MainText:      p.Name,
		SecondaryText: derefString(p.Address),
		Source:        p.Source,
		ExternalID:    derefString(p.ExternalID),
		Address:       p.Address,
		Latitude:      &p.Latitude,
		Longitude:     &p.Longitude,
		Category:      normalizedCategoryPtr(&p.Category),
		LocalPlaceID:  &p.ID,
	}
	if item.SecondaryText != "" {
		item.Description = p.Name + ", " + item.SecondaryText
	}
	if opts.Latitude != nil && opts.Longitude != nil {
		d := catalog.HaversineMeters(p.Latitude, p.Longitude, *opts.Latitude, *opts.Longitude)
		item.DistanceMeters = &d
	}
	return item
}

// localRepresentsCatalogItem indica si un lugar propio corresponde a una
// ficha del catalogo (mismo source+external_id o mismo nombre muy cerca).
func localRepresentsCatalogItem(p models.Place, it catalog.Item) bool {
	if p.ExternalID != nil && *p.ExternalID == it.ExternalID && p.Source == it.Source {
		return true
	}
	return catalog.NameScore(p.Name, it.Name) >= 0.85 &&
		it.DistanceMeters(p.Latitude, p.Longitude) < communityDedupeMeters
}

// isRepresented evita duplicar en el buscador un lugar propio que ya sale
// como ficha del catalogo.
func isRepresented(p models.Place, items []catalog.Item) bool {
	for _, it := range items {
		if localRepresentsCatalogItem(p, it) {
			return true
		}
	}
	return false
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// normalizedCategoryPtr normaliza la categoria cruda del catalogo y omite el
// campo cuando no hay dato (no se inventa "other" en la respuesta).
func normalizedCategoryPtr(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	cat := catalog.PlaceCategory(*raw)
	return &cat
}

// linkError traduce los errores de pkg/gmaplink a respuestas HTTP concretas.
func linkError(op string, err error) error {
	switch {
	case errors.Is(err, gmaplink.ErrHostNotAllowed),
		errors.Is(err, gmaplink.ErrUnsupportedURL),
		errors.Is(err, gmaplink.ErrInvalidURL):
		return apperr.BadRequest(op, "places.invalid_link", "el enlace no es de Google Maps")
	case errors.Is(err, gmaplink.ErrNoLinkData):
		return apperr.BadRequest(op, "places.link_without_data", "el enlace no contiene un lugar")
	case errors.Is(err, gmaplink.ErrTooManyRedirect):
		return apperr.BadRequest(op, "places.link_too_many_redirects", "demasiadas redirecciones")
	case errors.Is(err, context.DeadlineExceeded):
		return apperr.BadRequest(op, "places.link_timeout", "el enlace tardo demasiado en responder")
	default:
		return apperr.BadRequest(op, "places.link_error", "no se pudo leer el enlace")
	}
}

// ValidCategories son las categorias admitidas en el filtro (y en place.category).
var ValidCategories = map[string]bool{
	"restaurant": true, "cafe": true, "hotel": true, "museum": true, "theater": true,
	"library": true, "shop": true, "mall": true, "hospital": true, "pharmacy": true,
	"park": true, "transport": true, "other": true,
}

// MaxFilterGroups acota cuantos criterios se pueden combinar.
const MaxFilterGroups = 12

type criterionKeyLister interface {
	ActiveCriterionKeys(ctx context.Context) ([]string, error)
}

type thresholdsProvider interface {
	Thresholds() *config.AccessibilityThresholds
}

// prepareCriteria valida las claves y categorias del filtro y rellena los
// umbrales con la configuracion de accesibilidad (la misma que usa el calculo
// del semaforo).
func (s *pgPlaceService) prepareCriteria(ctx context.Context, op string, f *models.CriteriaFilter) (*models.CriteriaFilter, error) {
	if f == nil || !f.Active() {
		return nil, nil
	}
	if len(f.Groups) > MaxFilterGroups {
		return nil, apperr.BadRequest(op, "places.invalid_filter", "Demasiados filtros combinados.")
	}
	for _, c := range f.Categories {
		if !ValidCategories[c] {
			return nil, apperr.BadRequest(op, "places.invalid_filter", "Categoría desconocida: "+c)
		}
	}
	if len(f.Groups) > 0 {
		if kl, ok := s.repo.(criterionKeyLister); ok {
			keys, err := kl.ActiveCriterionKeys(ctx)
			if err != nil {
				return nil, apperr.Wrap(op, err)
			}
			valid := make(map[string]bool, len(keys))
			for _, k := range keys {
				valid[k] = true
			}
			for _, g := range f.Groups {
				for _, k := range g {
					if !valid[k] {
						return nil, apperr.BadRequest(op, "places.invalid_filter", "Criterio desconocido: "+k)
					}
				}
			}
		}
	}
	out := *f
	var t *config.AccessibilityThresholds
	if tp, ok := s.accSvc.(thresholdsProvider); ok {
		t = tp.Thresholds()
	}
	if t == nil {
		t = &config.AccessibilityThresholds{UmbralFavorable: 0.6, UmbralDesfavorable: 0.6, ConfirmedMinDefined: 2, ConfirmedMaxAgeDays: 365}
	}
	out.FavorablePct = int(math.Round(t.UmbralFavorable * 100))
	out.DesfavorablePct = int(math.Round(t.UmbralDesfavorable * 100))
	out.MinDefined = t.ConfirmedMinDefined
	out.MaxAgeDays = t.ConfirmedMaxAgeDays
	return &out, nil
}

// enrichPlaceMapItems enriquece una lista de lugares con el estado por
// dimension y el estado global. No incluye el desglose criterio a criterio.
// Redacta los campos privados de cada lugar.
func enrichPlaceMapItems(ctx context.Context, repo repositories.PlaceRepository, accSvc AccessibilityService, places []models.Place) ([]models.PlaceMapItem, error) {
	items := make([]models.PlaceMapItem, 0, len(places))
	if len(places) == 0 {
		return items, nil
	}
	ids := make([]int64, 0, len(places))
	for _, p := range places {
		ids = append(ids, p.ID)
	}
	rows, err := repo.GetAggRowsByPlaceIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	rowsByPlace := map[int64][]models.CriterionAggRow{}
	for _, row := range rows {
		rowsByPlace[row.PlaceID] = append(rowsByPlace[row.PlaceID], row)
	}
	for _, p := range places {
		p.Redact()
		dims := accSvc.BuildDimensions(rowsByPlace[p.ID])
		for i := range dims {
			dims[i].Criteria = nil
		}
		items = append(items, models.PlaceMapItem{
			Place:        p,
			Dimensions:   dims,
			OverallState: accSvc.OverallState(dims),
		})
	}
	return items, nil
}

// applyMostVotedAnswers rellena Answer en cada CriterionScore segun su estado:
// verde -> primera favorable; rojo -> primera desfavorable; amarillo -> primera
// parcial o, si no hay, la primera de la lista; sin datos -> nil.
func applyMostVotedAnswers(acc *models.PlaceAccessibility, counts []models.AnswerCountRow) {
	byCrit := map[int64][]models.AnswerCountRow{}
	for _, row := range counts {
		byCrit[row.CriterionID] = append(byCrit[row.CriterionID], row)
	}
	for di := range acc.Dimensions {
		for ci := range acc.Dimensions[di].Criteria {
			cr := &acc.Dimensions[di].Criteria[ci]
			cr.Answer = pickAnswer(cr.State, byCrit[cr.CriterionID])
		}
	}
}

func pickAnswer(state models.AccessibilityState, rows []models.AnswerCountRow) *models.CriterionAnswer {
	if len(rows) == 0 || state == models.StateNoData {
		return nil
	}
	var want string
	switch state {
	case models.StateGreen:
		want = "favorable"
	case models.StateRed:
		want = "desfavorable"
	case models.StateYellow:
		want = "parcial"
	}
	for _, r := range rows {
		if r.Outcome == want {
			return &models.CriterionAnswer{Label: r.Label, ShortLabel: r.ShortLabel}
		}
	}
	if state == models.StateYellow {
		r := rows[0]
		return &models.CriterionAnswer{Label: r.Label, ShortLabel: r.ShortLabel}
	}
	return nil
}
