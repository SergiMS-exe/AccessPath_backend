package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"accesspath/internal/middleware"
	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/limits"
	"accesspath/pkg/response"
	"accesspath/pkg/validate"

	"github.com/gin-gonic/gin"
)

type PlaceHandler struct {
	service services.PlaceService
}

func NewPlaceHandler(service services.PlaceService) *PlaceHandler {
	return &PlaceHandler{service: service}
}

// GetAll godoc
// @Summary      Lista de lugares (paginada, con filtros)
// @Description  Los filtros se aplican en SQL antes de paginar: total, limit y offset son correctos.
// @Tags         places
// @Produce      json
// @Param        search  query   string  false  "Texto"
// @Param        limit   query   int     false  "Página" default(20)
// @Param        offset  query   int     false  "Desplazamiento" default(0)
// @Param        criteria        query   string  false  "Criterios (claves) que deben estar en verde: 'a.b,c.d' = Y; 'a.b|c.d' = O dentro de un grupo"
// @Param        include_partial query   bool    false  "Admite también criterios en amarillo (parciales)"
// @Param        confirmed_only  query   bool    false  "Solo datos confirmados (mínimo de respuestas y recientes, configurables)"
// @Param        category        query   string  false  "Categorías separadas por coma: restaurant,cafe,hotel,museum,theater,library,shop,mall,hospital,pharmacy,park,transport,other"
// @Success      200  {object}  models.PlaceListResult
// @Failure      400  {object}  map[string]string
// @Router       /places [get]
func (h *PlaceHandler) GetAll(c *gin.Context) {
	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), limits.DefaultPlacesLimit),
		limits.DefaultPlacesLimit, 1, limits.MaxPlacesLimit)
	offset := parseIntOrDefault(c.Query("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	criteria, ferr := parseCriteriaFilter(c, "places.list")
	if ferr != nil {
		Respond(c, ferr)
		return
	}
	filters := models.PlaceFilters{
		Search:   c.Query("search"),
		Limit:    limit,
		Offset:   offset,
		Criteria: criteria,
	}

	result, err := h.service.GetAll(c.Request.Context(), filters)
	if Respond(c, err) {
		return
	}
	response.OK(c, result)
}

// GetByBounds godoc
// @Summary      Lugares en el mapa
// @Description  Retorna los lugares dentro de un bounding box definido por esquina superior-izquierda y esquina inferior-derecha
// @Tags         places
// @Produce      json
// @Param        min_lat     query   number  true   "Latitud de la esquina inferior-izquierda"
// @Param        max_lat     query   number  true   "Latitud de la esquina superior-derecha"
// @Param        min_lng     query   number  true   "Longitud de la esquina inferior-izquierda"
// @Param        max_lng     query   number  true   "Longitud de la esquina superior-derecha"
// @Param        limit       query   int     false  "Máximo de resultados"  default(100)
// @Param        criteria        query   string  false  "Criterios (claves) que deben estar en verde: 'a.b,c.d' = Y; 'a.b|c.d' = O dentro de un grupo"
// @Param        include_partial query   bool    false  "Admite también criterios en amarillo (parciales)"
// @Param        confirmed_only  query   bool    false  "Solo datos confirmados (mínimo de respuestas y recientes, configurables)"
// @Param        category        query   string  false  "Categorías separadas por coma: restaurant,cafe,hotel,museum,theater,library,shop,mall,hospital,pharmacy,park,transport,other"
// @Success      200  {object}  map[string][]models.PlaceMapItem
// @Failure      400  {object}  map[string]string
// @Failure      500  {object}  map[string]string
// @Router       /places/map [get]
func (h *PlaceHandler) GetByBounds(c *gin.Context) {
	if c.Query("min_lat") == "" || c.Query("max_lat") == "" ||
		c.Query("min_lng") == "" || c.Query("max_lng") == "" {
		Respond(c, apperr.BadRequest("places.map", "places.missing_bounds",
			"min_lat, max_lat, min_lng and max_lng are required"))
		return
	}

	minLat, errLat := parseStrictFloat(c, "min_lat")
	if errLat != nil {
		return
	}
	maxLat, errLat := parseStrictFloat(c, "max_lat")
	if errLat != nil {
		return
	}
	minLng, errLng := parseStrictFloat(c, "min_lng")
	if errLng != nil {
		return
	}
	maxLng, errLng := parseStrictFloat(c, "max_lng")
	if errLng != nil {
		return
	}

	if err := validate.Lat(minLat); err != nil {
		Respond(c, apperr.Validation("places.map", "min_lat", err.Error()))
		return
	}
	if err := validate.Lat(maxLat); err != nil {
		Respond(c, apperr.Validation("places.map", "max_lat", err.Error()))
		return
	}
	if err := validate.Lng(minLng); err != nil {
		Respond(c, apperr.Validation("places.map", "min_lng", err.Error()))
		return
	}
	if err := validate.Lng(maxLng); err != nil {
		Respond(c, apperr.Validation("places.map", "max_lng", err.Error()))
		return
	}

	if minLat >= maxLat || minLng >= maxLng {
		Respond(c, apperr.BadRequest("places.map", "places.invalid_bounds",
			"min_lat must be less than max_lat and min_lng less than max_lng"))
		return
	}

	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), limits.DefaultMapLimit),
		limits.DefaultMapLimit, 1, limits.MaxMapLimit)
	criteria, ferr := parseCriteriaFilter(c, "places.map")
	if ferr != nil {
		Respond(c, ferr)
		return
	}
	filters := models.BoundsFilter{
		MinLat:   minLat,
		MaxLat:   maxLat,
		MinLng:   minLng,
		MaxLng:   maxLng,
		Limit:    limit,
		Criteria: criteria,
	}

	places, err := h.service.GetByBounds(c.Request.Context(), filters)
	if Respond(c, err) {
		return
	}
	response.OK(c, places)
}

// GetNearby godoc
// @Summary      Lugares valorados cercanos (con filtros)
// @Tags         places
// @Produce      json
// @Param        lat     query   number  true   "Latitud"
// @Param        lng     query   number  true   "Longitud"
// @Param        radius  query   number  false  "Radio en km"
// @Param        limit   query   int     false  "Página"
// @Param        offset  query   int     false  "Desplazamiento"
// @Param        criteria        query   string  false  "Criterios (claves) que deben estar en verde: 'a.b,c.d' = Y; 'a.b|c.d' = O dentro de un grupo"
// @Param        include_partial query   bool    false  "Admite también criterios en amarillo (parciales)"
// @Param        confirmed_only  query   bool    false  "Solo datos confirmados (mínimo de respuestas y recientes, configurables)"
// @Param        category        query   string  false  "Categorías separadas por coma: restaurant,cafe,hotel,museum,theater,library,shop,mall,hospital,pharmacy,park,transport,other"
// @Success      200  {object}  map[string][]models.PlaceWithDistance
// @Failure      400  {object}  map[string]string
// @Router       /places/nearby [get]
func (h *PlaceHandler) GetNearby(c *gin.Context) {
	lat, errLat := parseStrictFloat(c, "lat")
	if errLat != nil {
		return
	}
	lng, errLng := parseStrictFloat(c, "lng")
	if errLng != nil {
		return
	}
	if err := validate.Lat(lat); err != nil {
		Respond(c, apperr.Validation("places.nearby", "lat", err.Error()))
		return
	}
	if err := validate.Lng(lng); err != nil {
		Respond(c, apperr.Validation("places.nearby", "lng", err.Error()))
		return
	}

	radius := parseFloatOrDefault(c.Query("radius"), 5)
	if radius <= 0 || radius > 100 {
		Respond(c, apperr.Validation("places.nearby", "radius", "debe estar entre 0 y 100 km"))
		return
	}
	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), limits.DefaultPlacesLimit),
		limits.DefaultPlacesLimit, 1, limits.MaxPlacesLimit)
	offset := parseIntOrDefault(c.Query("offset"), 0)
	if offset < 0 {
		offset = 0
	}
	criteria, ferr := parseCriteriaFilter(c, "places.nearby")
	if ferr != nil {
		Respond(c, ferr)
		return
	}
	filters := models.NearbyFilter{
		Lat:    lat,
		Lng:    lng,
		Radius: radius,
		Limit:  limit,
		Offset: offset,

		Criteria: criteria,
	}

	places, err := h.service.GetNearby(c.Request.Context(), filters)
	if Respond(c, err) {
		return
	}
	response.OK(c, places)
}

// GetByID returns the place detail including its rating cache.
func (h *PlaceHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("places.detail", "places.invalid_id",
			"Invalid place ID"))
		return
	}

	viewerID, _ := middleware.UserID(c)
	// Las apps antiguas no envian submissions_limit: reciben una lista larga
	// (acotada) porque no saben pedir mas.
	submissionsLimit := limits.MaxSubmissionsLegacy
	if c.Query("submissions_limit") != "" {
		submissionsLimit = parseSubmissionsLimit(c, "submissions_limit")
	}
	detail, err := h.service.GetByID(c.Request.Context(), id, viewerID, submissionsLimit)
	if Respond(c, err) {
		return
	}
	if viewerID > 0 {
		// Respuesta personalizada (my_submission): jamas en cachés compartidas.
		c.Header("Cache-Control", "private, no-store")
	}
	c.Writer.Header().Add("Vary", "Authorization")
	response.OK(c, detail)
}

// Search godoc
// @Summary      Busca lugares por texto
// @Description  Busca en el catalogo local (Overture Maps) y en los lugares ya verificados.
// @Tags         places
// @Produce      json
// @Param        q       query  string  true   "Texto a buscar (minimo 3 caracteres)"
// @Param        lat     query  number  false  "Latitud del usuario (opcional, anade distancia)"
// @Param        lng     query  number  false  "Longitud del usuario (opcional, anade distancia)"
// @Param        limit   query  int     false  "Maximo de resultados"  default(10)
// @Param        criteria        query   string  false  "Criterios (claves) que deben estar en verde: 'a.b,c.d' = Y; 'a.b|c.d' = O dentro de un grupo. Solo se aplican a lugares locales con datos de accesibilidad"
// @Param        include_partial query   bool    false  "Admite también criterios en amarillo (parciales)"
// @Param        confirmed_only  query   bool    false  "Solo datos confirmados (mínimo de respuestas y recientes, configurables)"
// @Param        category        query   string  false  "Categorías separadas por coma: restaurant,cafe,hotel,museum,theater,library,shop,mall,hospital,pharmacy,park,transport,other"
// @Success      200  {object}  map[string][]models.PlaceSearchItem
// @Failure      400  {object}  map[string]string
// @Failure      500  {object}  map[string]string
// @Router       /places/search [get]
func (h *PlaceHandler) Search(c *gin.Context) {
	q := c.Query("q")
	if q == "" {
		Respond(c, apperr.BadRequest("places.search", "places.missing_query",
			"q is required"))
		return
	}

	// Con menos de 3 caracteres los indices de trigramas no pueden usarse y la
	// consulta recorreria el catalogo entero. La app movil ya exige 3.
	if err := validate.MinLen(strings.TrimSpace(q), "q", 3); err != nil {
		Respond(c, apperr.Validation("places.search", "q",
			"la busqueda necesita al menos 3 caracteres"))
		return
	}

	if err := validate.MaxLen(q, "q", limits.MaxSearchRunes); err != nil {
		Respond(c, apperr.Validation("places.search", "q", "la busqueda es demasiado larga"))
		return
	}

	limit := limits.ClampInt(parseIntOrDefault(c.Query("limit"), limits.DefaultSearchLimit),
		limits.DefaultSearchLimit, 1, limits.MaxSearchLimit)

	opts := models.SearchOptions{
		Query: q,
		Limit: limit,
	}

	if raw := c.Query("lat"); raw != "" {
		lat, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			Respond(c, apperr.Validation("places.search", "lat", "debe ser un numero"))
			return
		}
		if err := validate.Lat(lat); err != nil {
			Respond(c, apperr.Validation("places.search", "lat", err.Error()))
			return
		}
		opts.Latitude = &lat
	}
	if raw := c.Query("lng"); raw != "" {
		lng, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			Respond(c, apperr.Validation("places.search", "lng", "debe ser un numero"))
			return
		}
		if err := validate.Lng(lng); err != nil {
			Respond(c, apperr.Validation("places.search", "lng", err.Error()))
			return
		}
		opts.Longitude = &lng
	}

	criteria, ferr := parseCriteriaFilter(c, "places.search")
	if ferr != nil {
		Respond(c, ferr)
		return
	}
	opts.Criteria = criteria

	items, err := h.service.Search(c.Request.Context(), opts)
	if Respond(c, err) {
		return
	}
	response.OK(c, items)
}

// SuggestFilters godoc
// @Summary      Sugerencias para relajar filtros sin resultados
// @Description  Devuelve alternativas ordenadas para relajar los filtros activos (incluir parciales, quitar confirmados, criterios o categorías). La lista no consulta lugares: el cliente la pide cuando una búsqueda filtrada vuelve vacía.
// @Tags         places
// @Produce      json
// @Param        criteria        query   string  false  "Criterios (claves) que deben estar en verde: 'a.b,c.d' = Y; 'a.b|c.d' = O dentro de un grupo"
// @Param        include_partial query   bool    false  "Admite también criterios en amarillo (parciales)"
// @Param        confirmed_only  query   bool    false  "Solo datos confirmados (mínimo de respuestas y recientes, configurables)"
// @Param        category        query   string  false  "Categorías separadas por coma"
// @Success      200  {object}  map[string][]models.FilterSuggestion
// @Failure      400  {object}  map[string]string
// @Router       /places/filter-suggestions [get]
func (h *PlaceHandler) SuggestFilters(c *gin.Context) {
	criteria, ferr := parseCriteriaFilter(c, "places.filter_suggestions")
	if ferr != nil {
		Respond(c, ferr)
		return
	}
	suggestions, err := h.service.SuggestFilters(c.Request.Context(), criteria)
	if Respond(c, err) {
		return
	}
	response.OK(c, suggestions)
}

// ImportFromCatalog godoc
// @Summary      Importa un lugar del catalogo externo
// @Description  Copia a la base local una ficha del catalogo (Overture Maps). Idempotente por (source, external_id). Si se envia place_id devuelve ese lugar local ya existente.
// @Tags         places
// @Accept       json
// @Produce      json
// @Param        body  body  models.ImportFromCatalogRequest  true  "source + external_id, o place_id"
// @Success      201  {object}  map[string]models.Place
// @Failure      400  {object}  map[string]string
// @Failure      401  {object}  map[string]string
// @Failure      404  {object}  map[string]string
// @Failure      400  {object}  map[string]string
// @Router       /places/from-catalog [post]
func (h *PlaceHandler) ImportFromCatalog(c *gin.Context) {
	var req models.ImportFromCatalogRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("places.import", "places.invalid_body", err.Error()))
		return
	}

	userID, ok := RequireUserID(c, "places.import")
	if !ok {
		return
	}

	if req.PlaceID <= 0 && req.ExternalID == "" {
		Respond(c, apperr.BadRequest("places.import", "places.missing_reference",
			"external_id o place_id es obligatorio"))
		return
	}

	place, err := h.service.ImportFromCatalog(c.Request.Context(), req.Source, req.ExternalID, req.PlaceID, userID)
	if Respond(c, err) {
		return
	}

	c.JSON(http.StatusCreated, response.Wrap(place))
}

// ResolveLink godoc
// @Summary      Lee un enlace de Google Maps
// @Description  Extrae nombre, coordenadas y ftid de un enlace compartido por el usuario y busca el sitio en el catalogo. No descarga la ficha de Google ni usa su API.
// @Tags         places
// @Accept       json
// @Produce      json
// @Param        body  body  models.ResolveLinkRequest  true  "url del enlace"
// @Success      200  {object}  map[string]models.ResolvedLink
// @Failure      400  {object}  map[string]string
// @Failure      401  {object}  map[string]string
// @Router       /places/resolve-link [post]
func (h *PlaceHandler) ResolveLink(c *gin.Context) {
	var req models.ResolveLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("places.resolve_link", "places.invalid_body", err.Error()))
		return
	}

	// El endpoint es autenticado (para poder limitar el uso por usuario),
	// aunque el enlace no se asocia a ninguna fila.
	if _, ok := RequireUserID(c, "places.resolve_link"); !ok {
		return
	}

	if err := validate.MaxLen(req.URL, "url", limits.MaxSourceURLRunes); err != nil {
		Respond(c, apperr.Validation("places.resolve_link", "url", err.Error()))
		return
	}

	resolved, err := h.service.ResolveLink(c.Request.Context(), req.URL)
	if Respond(c, err) {
		return
	}

	response.OK(c, resolved)
}

// CreateCommunity godoc
// @Summary      Crea un lugar comunitario pendiente de moderacion
// @Description  Crea el sitio que el usuario no encontro en el catalogo. Nace con moderation_status=pending: no aparece en el mapa ni en el buscador hasta que se verifica. Si ya existe un lugar parecido a menos de 50 m devuelve el existente con 200.
// @Tags         places
// @Accept       json
// @Produce      json
// @Param        body  body  models.CreateCommunityPlaceRequest  true  "datos del sitio"
// @Success      201  {object}  map[string]models.Place
// @Success      200  {object}  map[string]models.Place
// @Failure      400  {object}  map[string]string
// @Failure      401  {object}  map[string]string
// @Router       /places/community [post]
func (h *PlaceHandler) CreateCommunity(c *gin.Context) {
	userID, ok := RequireUserID(c, "places.community")
	if !ok {
		return
	}

	var req models.CreateCommunityPlaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("places.community", "places.invalid_body", err.Error()))
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Address = strings.TrimSpace(req.Address)
	if req.Category != nil {
		trimmed := strings.TrimSpace(*req.Category)
		req.Category = &trimmed
	}
	if req.Description != nil {
		trimmed := strings.TrimSpace(*req.Description)
		req.Description = &trimmed
	}
	if req.SourceURL != nil {
		trimmed := strings.TrimSpace(*req.SourceURL)
		req.SourceURL = &trimmed
	}
	if req.GoogleFTID != nil {
		trimmed := strings.TrimSpace(*req.GoogleFTID)
		req.GoogleFTID = &trimmed
	}

	if err := validateCommunityRequest(req); err != nil {
		Respond(c, err)
		return
	}

	place, created, err := h.service.CreateCommunity(c.Request.Context(), req, userID)
	if Respond(c, err) {
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, response.Wrap(place))
}

// validateCommunityRequest aplica las mismas reglas que el resto de altas:
// nombre, direccion, coordenadas y longitudes maximas.
func validateCommunityRequest(req models.CreateCommunityPlaceRequest) *apperr.AppError {
	op := "places.community"

	if err := validate.NonEmpty(req.Name, "name"); err != nil {
		return apperr.Validation(op, "name", err.Error())
	}
	if err := validate.MaxLen(req.Name, "name", limits.MaxNameRunes); err != nil {
		return apperr.Validation(op, "name", err.Error())
	}
	if err := validate.NonEmpty(req.Address, "address"); err != nil {
		return apperr.Validation(op, "address", err.Error())
	}
	if err := validate.MaxLen(req.Address, "address", limits.MaxAddressRunes); err != nil {
		return apperr.Validation(op, "address", err.Error())
	}
	if err := validate.Lat(req.Latitude); err != nil {
		return apperr.Validation(op, "latitude", err.Error())
	}
	if err := validate.Lng(req.Longitude); err != nil {
		return apperr.Validation(op, "longitude", err.Error())
	}
	if req.Category != nil {
		if err := validate.MaxLen(*req.Category, "category", limits.MaxCategoryRunes); err != nil {
			return apperr.Validation(op, "category", err.Error())
		}
	}
	if req.Description != nil {
		if err := validate.MaxLen(*req.Description, "description", limits.MaxDescriptionRunes); err != nil {
			return apperr.Validation(op, "description", err.Error())
		}
	}
	if req.SourceURL != nil {
		if err := validate.MaxLen(*req.SourceURL, "source_url", limits.MaxSourceURLRunes); err != nil {
			return apperr.Validation(op, "source_url", err.Error())
		}
	}
	if req.GoogleFTID != nil {
		if err := validate.MaxLen(*req.GoogleFTID, "google_ftid", limits.MaxGoogleFTIDRunes); err != nil {
			return apperr.Validation(op, "google_ftid", err.Error())
		}
	}
	return nil
}

func (h *PlaceHandler) Create(c *gin.Context) {
	userID, ok := RequireUserID(c, "places.create")
	if !ok {
		return
	}
	var req models.CreatePlaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("places.create", "places.invalid_body", err.Error()))
		return
	}
	op := "places.create"
	req.Name = strings.TrimSpace(req.Name)
	if err := validate.NonEmpty(req.Name, "name"); err != nil {
		Respond(c, apperr.Validation(op, "name", err.Error()))
		return
	}
	if err := validate.MaxLen(req.Name, "name", limits.MaxNameRunes); err != nil {
		Respond(c, apperr.Validation(op, "name", err.Error()))
		return
	}
	if req.Address == nil {
		Respond(c, apperr.Validation(op, "address", "la direccion es obligatoria"))
		return
	}
	trimmedAddress := strings.TrimSpace(*req.Address)
	if err := validate.NonEmpty(trimmedAddress, "address"); err != nil {
		Respond(c, apperr.Validation(op, "address", err.Error()))
		return
	}
	if err := validate.MaxLen(trimmedAddress, "address", limits.MaxAddressRunes); err != nil {
		Respond(c, apperr.Validation(op, "address", err.Error()))
		return
	}
	req.Address = &trimmedAddress
	if req.Description != nil {
		trimmed := strings.TrimSpace(*req.Description)
		if err := validate.MaxLen(trimmed, "description", limits.MaxDescriptionRunes); err != nil {
			Respond(c, apperr.Validation(op, "description", err.Error()))
			return
		}
		req.Description = &trimmed
	}
	if err := validate.Lat(req.Latitude); err != nil {
		Respond(c, apperr.Validation(op, "latitude", err.Error()))
		return
	}
	if err := validate.Lng(req.Longitude); err != nil {
		Respond(c, apperr.Validation(op, "longitude", err.Error()))
		return
	}
	req.CreatedBy = userID

	place, err := h.service.Create(c.Request.Context(), req)
	if Respond(c, err) {
		return
	}

	c.JSON(http.StatusCreated, response.Wrap(place))
}

func (h *PlaceHandler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("places.update", "places.invalid_id",
			"Invalid place ID"))
		return
	}

	userID, ok := RequireUserID(c, "places.update")
	if !ok {
		return
	}

	var req models.UpdatePlaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("places.update", "places.invalid_body", err.Error()))
		return
	}
	op := "places.update"
	req.Name = strings.TrimSpace(req.Name)
	if err := validate.NonEmpty(req.Name, "name"); err != nil {
		Respond(c, apperr.Validation(op, "name", err.Error()))
		return
	}
	if err := validate.MaxLen(req.Name, "name", limits.MaxNameRunes); err != nil {
		Respond(c, apperr.Validation(op, "name", err.Error()))
		return
	}
	if err := validate.Lat(req.Latitude); err != nil {
		Respond(c, apperr.Validation(op, "latitude", err.Error()))
		return
	}
	if err := validate.Lng(req.Longitude); err != nil {
		Respond(c, apperr.Validation(op, "longitude", err.Error()))
		return
	}
	if req.Address != nil {
		trimmed := strings.TrimSpace(*req.Address)
		if err := validate.MaxLen(trimmed, "address", limits.MaxAddressRunes); err != nil {
			Respond(c, apperr.Validation(op, "address", err.Error()))
			return
		}
		req.Address = &trimmed
	}
	if req.Description != nil {
		trimmed := strings.TrimSpace(*req.Description)
		if err := validate.MaxLen(trimmed, "description", limits.MaxDescriptionRunes); err != nil {
			Respond(c, apperr.Validation(op, "description", err.Error()))
			return
		}
		req.Description = &trimmed
	}

	place, err := h.service.Update(c.Request.Context(), id, userID, req)
	if Respond(c, err) {
		return
	}

	response.OK(c, place)
}

func (h *PlaceHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("places.delete", "places.invalid_id",
			"Invalid place ID"))
		return
	}

	userID, ok := RequireUserID(c, "places.delete")
	if !ok {
		return
	}

	if err := h.service.Delete(c.Request.Context(), id, userID); Respond(c, err) {
		return
	}

	c.Status(http.StatusNoContent)
}

func parseIntOrDefault(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}

func parseFloatOrDefault(s string, def float64) float64 {
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return def
}

// parseStrictFloat parsea un query param como float64 obligatorio. Si el
// param falta o no es un numero valido, escribe un BadRequest en el contexto
// via Respond y devuelve error para que el handler haga return. Asi no se
// enmascaran inputs malformados con 0 como hacia parseFloatOrDefault.
func parseStrictFloat(c *gin.Context, field string) (float64, error) {
	raw := c.Query(field)
	if raw == "" {
		Respond(c, apperr.BadRequest(opFromRequest(c),
			"validation.missing", field+" es obligatorio"))
		return 0, errors.New("missing")
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		Respond(c, apperr.Validation(opFromRequest(c), field,
			"debe ser un numero; recibido: "+raw))
		return 0, err
	}
	return v, nil
}
