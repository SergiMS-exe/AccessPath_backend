package services

import (
	"context"
	"errors"
	"fmt"

	"accesspath/internal/models"
	"accesspath/internal/repositories"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrContributionNotFound = errors.New("contribution not found")
	ErrNotOwner             = errors.New("not the owner")
	ErrOptionMismatch       = errors.New("answer option does not belong to criterion")
)

type ContributionService interface {
	Create(ctx context.Context, userID int64, req models.ContributionRequest) (*models.ContributionResult, error)
	Delete(ctx context.Context, userID, id int64) (*models.ContributionResult, error)
}

type pgContributionService struct {
	db             *pgxpool.Pool
	contribRepo    repositories.ContributionRepository
	submissionRepo repositories.SubmissionRepository
	catalogRepo    repositories.CatalogRepository
	placeRepo      repositories.PlaceRepository
	accSvc         AccessibilityService
}

func NewContributionService(
	db *pgxpool.Pool,
	contribRepo repositories.ContributionRepository,
	submissionRepo repositories.SubmissionRepository,
	catalogRepo repositories.CatalogRepository,
	placeRepo repositories.PlaceRepository,
	accSvc AccessibilityService,
) ContributionService {
	return &pgContributionService{
		db:             db,
		contribRepo:    contribRepo,
		submissionRepo: submissionRepo,
		catalogRepo:    catalogRepo,
		placeRepo:      placeRepo,
		accSvc:         accSvc,
	}
}

var _ ContributionService = (*pgContributionService)(nil)

// Create resuelve exists/quality desde la opcion, hace upsert de la contribucion
// viva, publica el lugar si es la primera y recalcula el cache del (place,criterion),
// todo en una sola transaccion. Devuelve el semaforo en vivo.
func (s *pgContributionService) Create(ctx context.Context, userID int64, req models.ContributionRequest) (*models.ContributionResult, error) {
	opt, err := resolveOption(ctx, s.catalogRepo, req.CriterionID, req.AnswerOptionID)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("contribution: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// La contribucion siempre cuelga de la valoracion viva del usuario para el
	// lugar: get-or-create de la submission antes de guardar la respuesta.
	submission, err := s.submissionRepo.GetOrCreateLiveTx(ctx, tx, userID, req.PlaceID)
	if err != nil {
		return nil, fmt.Errorf("contribution: get-or-create submission: %w", err)
	}

	contribution, err := applyAnswerTx(ctx, tx, s.contribRepo, s.placeRepo, submission.ID, userID, req.PlaceID, req.CriterionID, opt)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("contribution: commit: %w", err)
	}

	result, err := s.liveResult(ctx, req.PlaceID, req.CriterionID)
	if err != nil {
		return nil, err
	}
	result.ContributionID = &contribution.ID
	return result, nil
}

// Delete valida propiedad, hace soft delete (Deshacer) y recalcula el cache.
func (s *pgContributionService) Delete(ctx context.Context, userID, id int64) (*models.ContributionResult, error) {
	contribution, err := s.contribRepo.FindByID(ctx, id)
	if err != nil {
		return nil, ErrContributionNotFound
	}
	if contribution.UserID != userID {
		return nil, ErrNotOwner
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("contribution: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := s.contribRepo.SoftDeleteTx(ctx, tx, id); err != nil {
		return nil, fmt.Errorf("contribution: soft delete: %w", err)
	}
	if err := s.contribRepo.RecalculateCacheTx(ctx, tx, contribution.PlaceID, contribution.CriterionID); err != nil {
		return nil, fmt.Errorf("contribution: recalc cache: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("contribution: commit: %w", err)
	}

	return s.liveResult(ctx, contribution.PlaceID, contribution.CriterionID)
}

// liveResult construye el estado nuevo del criterio y su dimension tras el cambio.
func (s *pgContributionService) liveResult(ctx context.Context, placeID, criterionID int64) (*models.ContributionResult, error) {
	rows, err := s.placeRepo.GetAccessibilityRows(ctx, placeID)
	if err != nil {
		return nil, fmt.Errorf("contribution: accessibility rows: %w", err)
	}
	dims := s.accSvc.BuildDimensions(rows)

	for _, dim := range dims {
		for _, cr := range dim.Criteria {
			if cr.CriterionID == criterionID {
				// La dimension del resultado no arrastra el desglose completo.
				dimSummary := dim
				dimSummary.Criteria = nil
				return &models.ContributionResult{
					Criterion: cr,
					Dimension: dimSummary,
				}, nil
			}
		}
	}
	return nil, fmt.Errorf("contribution: criterion %d not found in catalog", criterionID)
}

// resolveOption valida que la opcion exista y pertenezca al criterio.
func resolveOption(ctx context.Context, catalogRepo repositories.CatalogRepository, criterionID, optionID int64) (*models.AnswerOption, error) {
	opt, err := catalogRepo.GetOptionByID(ctx, optionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOptionMismatch
		}
		return nil, fmt.Errorf("contribution: option: %w", err)
	}
	if opt.CriterionID != criterionID {
		return nil, ErrOptionMismatch
	}
	return opt, nil
}

// applyAnswerTx es la logica de una respuesta, compartida por POST
// /contributions y PUT /submissions: upsert de la contribucion viva (copiando
// exists, calidad y resultado de la opcion), publicar el lugar, vincular las
// fotos que esperaban esta respuesta y recalcular la cache del criterio.
func applyAnswerTx(ctx context.Context, tx pgx.Tx, contribRepo repositories.ContributionRepository,
	placeRepo repositories.PlaceRepository, submissionID, userID, placeID, criterionID int64,
	opt *models.AnswerOption) (*models.Contribution, error) {
	contribution, err := contribRepo.UpsertLiveTx(ctx, tx, submissionID, userID, placeID, criterionID, opt.ID, opt.ExistsValue, opt.QualityValue, opt.Outcome)
	if err != nil {
		return nil, fmt.Errorf("contribution: upsert: %w", err)
	}
	if err := placeRepo.MarkPublishedTx(ctx, tx, placeID); err != nil {
		return nil, fmt.Errorf("contribution: publish place: %w", err)
	}
	if err := contribRepo.LinkPhotosTx(ctx, tx, submissionID); err != nil {
		return nil, fmt.Errorf("contribution: link photos: %w", err)
	}
	if err := contribRepo.RecalculateCacheTx(ctx, tx, placeID, criterionID); err != nil {
		return nil, fmt.Errorf("contribution: recalc cache: %w", err)
	}
	return contribution, nil
}
