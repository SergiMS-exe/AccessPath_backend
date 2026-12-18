package services

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"
	"accesspath/pkg/limits"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrEmptySubmission se devuelve si no hay comentario ni fotos: no hay nada que envolver.
var ErrEmptySubmission = errors.New("submission requires a comment or at least one photo")

// Interfaces opcionales que implementa pgPhotoService. Se comprueban con type
// assertion para no romper fakes/tests que solo implementan Upload.
type photoDataValidator interface {
	Validate(data []byte) error
}

type photoObjectDeleter interface {
	Delete(ctx context.Context, objectKey string) error
}

type SubmissionService interface {
	Save(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.Submission, error)
	GetByPlace(ctx context.Context, placeID int64) ([]models.SubmissionWithDetails, error)
}

type pgSubmissionService struct {
	db             *pgxpool.Pool
	submissionRepo repositories.SubmissionRepository
	photoRepo      repositories.PhotoRepository
	photoSvc       PhotoServiceInterface
}

func NewSubmissionService(
	db *pgxpool.Pool,
	submissionRepo repositories.SubmissionRepository,
	photoRepo repositories.PhotoRepository,
	photoSvc PhotoServiceInterface,
) SubmissionService {
	return &pgSubmissionService{
		db:             db,
		submissionRepo: submissionRepo,
		photoRepo:      photoRepo,
		photoSvc:       photoSvc,
	}
}

var _ SubmissionService = (*pgSubmissionService)(nil)

// Save hace get-or-create de la valoracion viva del usuario para el lugar, fija
// el comentario (si viene) y sube las fotos adjuntas, todo en una TX. Semantica
// idempotente de PUT: la submission puede existir ya (creada al contribuir).
func (s *pgSubmissionService) Save(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.Submission, error) {
	if req.PlaceID <= 0 {
		return nil, apperr.BadRequest("submissions.save", "places.invalid_id", "Invalid place ID")
	}
	hasComment := req.Comment != nil && strings.TrimSpace(*req.Comment) != ""
	if req.Comment != nil && utf8.RuneCountInString(*req.Comment) > limits.MaxCommentRunes {
		return nil, apperr.BadRequest("submissions.save", "submissions.comment_too_long",
			fmt.Sprintf("el comentario no puede superar %d caracteres", limits.MaxCommentRunes))
	}
	if !hasComment && len(req.Photos) == 0 {
		return nil, ErrEmptySubmission
	}
	if len(req.Photos) > limits.MaxSubmissionPhotos {
		return nil, apperr.BadRequest("submissions.save", "submissions.too_many_photos",
			fmt.Sprintf("puedes adjuntar como maximo %d fotos", limits.MaxSubmissionPhotos))
	}

	// Decodificamos y validamos TODAS las fotos antes de abrir la transaccion,
	// para no mantener una TX abierta mientras procesamos base64/imagenes.
	decodedPhotos := make([][]byte, 0, len(req.Photos))
	validator, _ := s.photoSvc.(photoDataValidator)
	for _, ph := range req.Photos {
		if len(ph.Data) == 0 || len(ph.Data) > limits.MaxPhotoBase64Len {
			return nil, apperr.BadRequest("submissions.save", "submissions.photo_too_large",
				"la foto es demasiado grande o esta vacia")
		}
		data, err := base64.StdEncoding.DecodeString(ph.Data)
		if err != nil {
			return nil, apperr.BadRequest("submissions.save", "submissions.invalid_photo",
				"la foto no es un base64 valido")
		}
		if len(data) == 0 || len(data) > limits.MaxPhotoBytes {
			return nil, apperr.BadRequest("submissions.save", "submissions.photo_too_large",
				"la foto es demasiado grande")
		}
		if validator != nil {
			if err := validator.Validate(data); err != nil {
				return nil, apperr.BadRequest("submissions.save", "submissions.invalid_photo",
					"formato o dimensiones de imagen no soportados")
			}
		}
		decodedPhotos = append(decodedPhotos, data)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("submission: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	submission, err := s.submissionRepo.GetOrCreateLiveTx(ctx, tx, userID, req.PlaceID)
	if err != nil {
		return nil, fmt.Errorf("submission: get-or-create: %w", err)
	}

	if hasComment {
		if err := s.submissionRepo.SetCommentTx(ctx, tx, submission.ID, req.Comment); err != nil {
			return nil, fmt.Errorf("submission: set comment: %w", err)
		}
		submission.Comment = req.Comment
	}

	// Si algo falla despues de subir una foto (SaveTx/commit), borramos los
	// objetos subidos para no dejar huerfanos en MinIO.
	uploadedKeys := make([]string, 0, len(decodedPhotos))
	committed := false
	deleter, _ := s.photoSvc.(photoObjectDeleter)
	defer func() {
		if committed || deleter == nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, key := range uploadedKeys {
			_ = deleter.Delete(cleanupCtx, key)
		}
	}()

	for i, ph := range req.Photos {
		url, objectKey, err := s.photoSvc.Upload(ctx, decodedPhotos[i])
		if err != nil {
			return nil, apperr.BadRequest("submissions.save", "submissions.invalid_photo",
				"no se pudo procesar la foto")
		}
		uploadedKeys = append(uploadedKeys, objectKey)
		if _, err := s.photoRepo.SaveTx(ctx, tx, submission.ID, ph.ContributionID, url, &objectKey, ph.SuggestedSlot); err != nil {
			return nil, fmt.Errorf("submission: save photo: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("submission: commit: %w", err)
	}
	committed = true
	return submission, nil
}

// GetByPlace devuelve los comentarios + fotos de un lugar ("que cuenta la gente").
func (s *pgSubmissionService) GetByPlace(ctx context.Context, placeID int64) ([]models.SubmissionWithDetails, error) {
	submissions, err := s.submissionRepo.FindByPlace(ctx, placeID)
	if err != nil {
		return nil, err
	}
	if len(submissions) == 0 {
		return submissions, nil
	}

	ids := make([]int64, 0, len(submissions))
	for _, sub := range submissions {
		ids = append(ids, sub.ID)
	}
	photos, err := s.photoRepo.FindBySubmissionIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	photosBySub := map[int64][]models.Photo{}
	for _, p := range photos {
		photosBySub[p.SubmissionID] = append(photosBySub[p.SubmissionID], p)
	}
	for i := range submissions {
		submissions[i].Photos = photosBySub[submissions[i].ID]
	}
	return submissions, nil
}
