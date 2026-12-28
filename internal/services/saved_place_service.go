package services

import (
	"context"
	"errors"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5"
)

// SavedPlaceService gestiona los sitios guardados (favoritos) del usuario.
//
// No es lo mismo que una `collection`: aqui el usuario no crea listas con
// nombre, solo marca sitios como "guardados" y la app los muestra en "Sitios
// guardados".
type SavedPlaceService interface {
	// List devuelve los sitios guardados del usuario con su estado de
	// accesibilidad (dimensiones + estado global), con la misma forma JSON
	// que GET /places/map: asi el movil pinta cada fila con su color de
	// semaforo sin llamadas extra.
	List(ctx context.Context, userID int64) ([]models.PlaceMapItem, error)
	// Save guarda un sitio. Idempotente.
	Save(ctx context.Context, userID, placeID int64) error
	// Remove quita un sitio de la lista. Idempotente.
	Remove(ctx context.Context, userID, placeID int64) error
}

type pgSavedPlaceService struct {
	repo      repositories.SavedPlaceRepository
	placeRepo repositories.PlaceRepository
	accSvc    AccessibilityService
}

func NewSavedPlaceService(
	repo repositories.SavedPlaceRepository,
	placeRepo repositories.PlaceRepository,
	accSvc AccessibilityService,
) SavedPlaceService {
	return &pgSavedPlaceService{
		repo:      repo,
		placeRepo: placeRepo,
		accSvc:    accSvc,
	}
}

var _ SavedPlaceService = (*pgSavedPlaceService)(nil)

// List devuelve los sitios guardados enrichecidos con el estado por dimension
// y el estado global, igual que hace GetByBounds con los lugares del mapa.
func (s *pgSavedPlaceService) List(ctx context.Context, userID int64) ([]models.PlaceMapItem, error) {
	if userID <= 0 {
		return nil, apperr.BadRequest("saved_places.list", "saved_places.invalid_user",
			"usuario no valido")
	}

	places, err := s.repo.List(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("saved_places.list", err)
	}
	if len(places) == 0 {
		return []models.PlaceMapItem{}, nil
	}

	ids := make([]int64, 0, len(places))
	for _, p := range places {
		ids = append(ids, p.ID)
	}
	rows, err := s.placeRepo.GetAggRowsByPlaceIDs(ctx, ids)
	if err != nil {
		return nil, apperr.Wrap("saved_places.list", err)
	}
	rowsByPlace := map[int64][]models.CriterionAggRow{}
	for _, row := range rows {
		rowsByPlace[row.PlaceID] = append(rowsByPlace[row.PlaceID], row)
	}

	items := make([]models.PlaceMapItem, 0, len(places))
	for _, p := range places {
		p.Redact()
		dims := s.accSvc.BuildDimensions(rowsByPlace[p.ID])
		// La lista no necesita el desglose criterio a criterio.
		for i := range dims {
			dims[i].Criteria = nil
		}
		items = append(items, models.PlaceMapItem{
			Place:        p,
			Dimensions:   dims,
			OverallState: s.accSvc.OverallState(dims),
		})
	}
	return items, nil
}

// Save guarda un sitio. Si el lugar no existe (o esta borrado) devuelve un
// 404; si ya estaba guardado no hace nada.
func (s *pgSavedPlaceService) Save(ctx context.Context, userID, placeID int64) error {
	if userID <= 0 {
		return apperr.BadRequest("saved_places.save", "saved_places.invalid_user",
			"usuario no valido")
	}
	if placeID <= 0 {
		return apperr.BadRequest("saved_places.save", "places.invalid_id",
			"Invalid place ID")
	}

	if err := s.repo.Save(ctx, userID, placeID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("saved_places.save", "Place")
		}
		return apperr.Wrap("saved_places.save", err)
	}
	return nil
}

// Remove quita un sitio de la lista de guardados. Si el lugar no existe
// devuelve un 404; si existia pero no estaba guardado, no hace nada (quitar
// algo que no esta guardado no es un error).
func (s *pgSavedPlaceService) Remove(ctx context.Context, userID, placeID int64) error {
	if userID <= 0 {
		return apperr.BadRequest("saved_places.remove", "saved_places.invalid_user",
			"usuario no valido")
	}
	if placeID <= 0 {
		return apperr.BadRequest("saved_places.remove", "places.invalid_id",
			"Invalid place ID")
	}

	if _, err := s.placeRepo.FindByID(ctx, placeID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("saved_places.remove", "Place")
		}
		return apperr.Wrap("saved_places.remove", err)
	}

	if err := s.repo.Remove(ctx, userID, placeID); err != nil {
		return apperr.Wrap("saved_places.remove", err)
	}
	return nil
}
