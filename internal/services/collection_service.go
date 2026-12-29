package services

import (
	"context"
	"errors"
	"strings"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5"
)

type CollectionService interface {
	GetByUser(ctx context.Context, userID int64) ([]models.Collection, error)
	GetByID(ctx context.Context, id int64) (*models.Collection, error)
	Create(ctx context.Context, req models.CreateCollectionRequest) (*models.Collection, error)
	Delete(ctx context.Context, id, userID int64) error
	AddPlace(ctx context.Context, collectionID, placeID, userID int64) error
	RemovePlace(ctx context.Context, collectionID, placeID, userID int64) error
	GetPlaces(ctx context.Context, collectionID, userID int64) ([]models.PlaceMapItem, error)
}

type pgCollectionService struct {
	repo      repositories.CollectionRepository
	placeRepo repositories.PlaceRepository
	accSvc    AccessibilityService
}

func NewCollectionService(repo repositories.CollectionRepository, placeRepo repositories.PlaceRepository, accSvc AccessibilityService) CollectionService {
	return &pgCollectionService{repo: repo, placeRepo: placeRepo, accSvc: accSvc}
}

var _ CollectionService = (*pgCollectionService)(nil)

func (s *pgCollectionService) GetByUser(ctx context.Context, userID int64) ([]models.Collection, error) {
	if userID <= 0 {
		return nil, apperr.BadRequest("collections.list", "collections.invalid_user", "usuario no valido")
	}
	cols, err := s.repo.FindByUser(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("collections.list", err)
	}
	return cols, nil
}

func (s *pgCollectionService) GetByID(ctx context.Context, id int64) (*models.Collection, error) {
	col, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("collections.get", "Collection")
		}
		return nil, apperr.Wrap("collections.get", err)
	}
	return col, nil
}

func (s *pgCollectionService) Create(ctx context.Context, req models.CreateCollectionRequest) (*models.Collection, error) {
	if req.UserID <= 0 {
		return nil, apperr.BadRequest("collections.create", "collections.invalid_user", "usuario no valido")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return nil, apperr.BadRequest("collections.create", "collections.invalid_name",
			"el nombre de la coleccion no puede estar vacio")
	}
	col, err := s.repo.Create(ctx, req)
	if err != nil {
		return nil, apperr.Wrap("collections.create", err)
	}
	return col, nil
}

// findOwned comprueba que la coleccion exista y pertenezca al usuario del token.
func (s *pgCollectionService) findOwned(ctx context.Context, op string, id, userID int64) error {
	if userID <= 0 {
		return apperr.Unauthorized(op, "token requerido")
	}
	col, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound(op, "Collection")
		}
		return apperr.Wrap(op, err)
	}
	if col.UserID != userID {
		return ErrNotOwner
	}
	return nil
}

func (s *pgCollectionService) Delete(ctx context.Context, id, userID int64) error {
	if err := s.findOwned(ctx, "collections.delete", id, userID); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return apperr.Wrap("collections.delete", err)
	}
	return nil
}

func (s *pgCollectionService) AddPlace(ctx context.Context, collectionID, placeID, userID int64) error {
	if err := s.findOwned(ctx, "collections.add_place", collectionID, userID); err != nil {
		return err
	}
	if err := s.repo.AddPlace(ctx, collectionID, placeID); err != nil {
		return apperr.Wrap("collections.add_place", err)
	}
	return nil
}

func (s *pgCollectionService) RemovePlace(ctx context.Context, collectionID, placeID, userID int64) error {
	if err := s.findOwned(ctx, "collections.remove_place", collectionID, userID); err != nil {
		return err
	}
	if err := s.repo.RemovePlace(ctx, collectionID, placeID); err != nil {
		return apperr.Wrap("collections.remove_place", err)
	}
	return nil
}

func (s *pgCollectionService) GetPlaces(ctx context.Context, collectionID, userID int64) ([]models.PlaceMapItem, error) {
	if err := s.findOwned(ctx, "collections.places", collectionID, userID); err != nil {
		return nil, err
	}
	places, err := s.repo.GetPlaces(ctx, collectionID)
	if err != nil {
		return nil, apperr.Wrap("collections.places", err)
	}
	items, err := enrichPlaceMapItems(ctx, s.placeRepo, s.accSvc, places)
	if err != nil {
		return nil, apperr.Wrap("collections.places", err)
	}
	return items, nil
}
