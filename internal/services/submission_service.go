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

	"github.com/jackc/pgx/v5"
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
	// Save publica en una sola operacion respuestas, comentario y fotos.
	Save(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.MySubmission, error)
	GetByPlace(ctx context.Context, placeID, viewerID int64) ([]models.SubmissionWithDetails, error)
	// GetPage devuelve una pagina y CountByPlace el total visible para viewerID.
	GetPage(ctx context.Context, placeID, viewerID int64, page models.SubmissionPage) ([]models.SubmissionWithDetails, error)
	CountByPlace(ctx context.Context, placeID, viewerID int64) (int, error)
	// GetMine devuelve la valoracion del usuario en el lugar (nil si no hay).
	GetMine(ctx context.Context, userID, placeID int64) (*models.MySubmission, error)
}

// photoThumbUploader lo implementa pgPhotoService (foto + miniatura). Los fakes
// que solo implementan Upload siguen valiendo.
type photoThumbUploader interface {
	UploadWithThumb(ctx context.Context, data []byte) (*PhotoUpload, error)
}

// ValidPhotoLabels son las etiquetas permitidas de una foto.
var ValidPhotoLabels = map[string]bool{
	"entrada": true, "aseo": true, "rampa": true, "ascensor": true, "interior": true, "otra": true,
}

// MaxPhotoDescriptionRunes acota la descripcion (texto alternativo).
const MaxPhotoDescriptionRunes = 300

type pgSubmissionService struct {
	db             *pgxpool.Pool
	submissionRepo repositories.SubmissionRepository
	photoRepo      repositories.PhotoRepository
	photoSvc       PhotoServiceInterface
	contribRepo    repositories.ContributionRepository
	catalogRepo    repositories.CatalogRepository
	placeRepo      repositories.PlaceRepository
	photoSlots     chan struct{}
}

// SubmissionOption configura dependencias opcionales de SubmissionService.
type SubmissionOption func(*pgSubmissionService)

// WithAnswers habilita las respuestas dentro de PUT /submissions.
func WithAnswers(contribRepo repositories.ContributionRepository, catalogRepo repositories.CatalogRepository,
	placeRepo repositories.PlaceRepository) SubmissionOption {
	return func(s *pgSubmissionService) {
		s.contribRepo, s.catalogRepo, s.placeRepo = contribRepo, catalogRepo, placeRepo
	}
}

func NewSubmissionService(
	db *pgxpool.Pool,
	submissionRepo repositories.SubmissionRepository,
	photoRepo repositories.PhotoRepository,
	photoSvc PhotoServiceInterface,
	opts ...SubmissionOption,
) SubmissionService {
	s := &pgSubmissionService{
		db:             db,
		submissionRepo: submissionRepo,
		photoRepo:      photoRepo,
		photoSvc:       photoSvc,
		photoSlots:     make(chan struct{}, limits.MaxPhotoSaves),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

var _ SubmissionService = (*pgSubmissionService)(nil)

type preparedPhoto struct {
	in    models.PhotoInput
	data  []byte
	label *string
	desc  *string
}

func normLabel(in models.PhotoInput) (*string, error) {
	raw := in.Label
	if raw == nil {
		raw = in.SuggestedSlot
	}
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	l := strings.ToLower(strings.TrimSpace(*raw))
	if !ValidPhotoLabels[l] {
		return nil, apperr.BadRequest("submissions.save", "submissions.invalid_label",
			"La etiqueta de la foto no es válida (entrada, aseo, rampa, ascensor, interior u otra).")
	}
	return &l, nil
}

func normDesc(d *string) (*string, error) {
	if d == nil {
		return nil, nil
	}
	t := strings.TrimSpace(*d)
	if t == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(t) > MaxPhotoDescriptionRunes {
		return nil, apperr.BadRequest("submissions.save", "submissions.description_too_long",
			fmt.Sprintf("La descripción de la foto no puede superar %d caracteres.", MaxPhotoDescriptionRunes))
	}
	return &t, nil
}

// Save publica respuestas, comentario y fotos (nuevas, editadas y borradas) en
// UNA transaccion. Semantica: comment nil = no cambia; vacio = se borra. Si
// algo falla se hace rollback y se borran los ficheros subidos a MinIO; los
// ficheros de fotos borradas solo se eliminan DESPUES del commit. Solo el autor
// puede editar o borrar sus fotos. El tope de 6 fotos es por valoracion y se
// serializa con la fila de submission (peticiones simultaneas incluidas).
func (s *pgSubmissionService) Save(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.MySubmission, error) {
	const op = "submissions.save"
	if req.PlaceID <= 0 {
		return nil, apperr.BadRequest(op, "places.invalid_id", "Invalid place ID")
	}
	if req.Comment != nil && utf8.RuneCountInString(*req.Comment) > limits.MaxCommentRunes {
		return nil, apperr.BadRequest(op, "submissions.comment_too_long",
			fmt.Sprintf("el comentario no puede superar %d caracteres", limits.MaxCommentRunes))
	}
	if req.Comment == nil && len(req.Photos) == 0 && len(req.Answers) == 0 &&
		len(req.PhotoUpdates) == 0 && len(req.DeletePhotoIDs) == 0 {
		return nil, ErrEmptySubmission
	}
	if len(req.Photos) > limits.MaxSubmissionPhotos {
		return nil, apperr.BadRequest(op, "submissions.too_many_photos",
			fmt.Sprintf("puedes adjuntar como maximo %d fotos", limits.MaxSubmissionPhotos))
	}
	if len(req.Answers) > 0 && s.contribRepo == nil {
		return nil, apperr.BadRequest(op, "submissions.answers_unsupported", "Las respuestas no están disponibles.")
	}

	// Respuestas: se valida que cada opcion pertenezca a su criterio antes de abrir la TX.
	type answer struct {
		criterionID int64
		opt         *models.AnswerOption
	}
	var answers []answer
	seenCrit := map[int64]bool{}
	for _, a := range req.Answers {
		if seenCrit[a.CriterionID] {
			continue
		}
		seenCrit[a.CriterionID] = true
		opt, err := resolveOption(ctx, s.catalogRepo, a.CriterionID, a.AnswerOptionID)
		if err != nil {
			return nil, err
		}
		answers = append(answers, answer{a.CriterionID, opt})
	}

	// Fotos nuevas: se decodifican y validan TODAS antes de la TX.
	validator, _ := s.photoSvc.(photoDataValidator)
	var prepared []preparedPhoto
	seenClient := map[string]bool{}
	for _, ph := range req.Photos {
		if ph.ClientID != "" {
			if seenClient[ph.ClientID] {
				continue
			}
			seenClient[ph.ClientID] = true
		}
		if len(ph.Data) == 0 || len(ph.Data) > limits.MaxPhotoBase64Len {
			return nil, apperr.BadRequest(op, "submissions.photo_too_large",
				"la foto es demasiado grande o esta vacia")
		}
		data, err := base64.StdEncoding.DecodeString(ph.Data)
		if err != nil {
			return nil, apperr.BadRequest(op, "submissions.invalid_photo", "la foto no es un base64 valido")
		}
		if len(data) == 0 || len(data) > limits.MaxPhotoBytes {
			return nil, apperr.BadRequest(op, "submissions.photo_too_large", "la foto es demasiado grande")
		}
		if validator != nil {
			if err := validator.Validate(data); err != nil {
				return nil, apperr.BadRequest(op, "submissions.invalid_photo",
					"formato o dimensiones de imagen no soportados")
			}
		}
		label, err := normLabel(ph)
		if err != nil {
			return nil, err
		}
		desc, err := normDesc(ph.Description)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, preparedPhoto{in: ph, data: data, label: label, desc: desc})
	}
	for _, u := range req.PhotoUpdates {
		if u.Label != nil {
			if _, err := normLabel(models.PhotoInput{Label: u.Label}); err != nil {
				return nil, err
			}
		}
		if _, err := normDesc(u.Description); err != nil {
			return nil, err
		}
	}

	// Se espera turno ANTES de abrir la transaccion: asi los guardados con fotos
	// en cola no retienen conexiones del pool.
	if len(prepared) > 0 {
		select {
		case s.photoSlots <- struct{}{}:
			defer func() { <-s.photoSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("submission: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// El upsert actualiza la fila: bloquea la valoracion hasta el commit.
	submission, err := s.submissionRepo.GetOrCreateLiveTx(ctx, tx, userID, req.PlaceID)
	if err != nil {
		return nil, fmt.Errorf("submission: get-or-create: %w", err)
	}

	// Ficheros subidos en esta TX (se borran si hay rollback).
	var uploadedKeys []string
	committed := false
	deleter, _ := s.photoSvc.(photoObjectDeleter)
	defer func() {
		if committed || deleter == nil {
			return
		}
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, key := range uploadedKeys {
			_ = deleter.Delete(cctx, key)
		}
	}()

	// 1) Borrados y ediciones de fotos: solo las del propio autor.
	var removedKeys []string
	for _, id := range req.DeletePhotoIDs {
		ph, err := s.photoRepo.FindLiveByIDTx(ctx, tx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue // ya borrada: idempotente
			}
			return nil, fmt.Errorf("submission: find photo: %w", err)
		}
		if ph.SubmissionID != submission.ID {
			return nil, ErrNotOwner
		}
		if err := s.photoRepo.SoftDeleteTx(ctx, tx, id); err != nil {
			return nil, fmt.Errorf("submission: delete photo: %w", err)
		}
		if ph.ObjectKey != nil {
			removedKeys = append(removedKeys, *ph.ObjectKey)
		}
		if ph.ThumbObjectKey != nil {
			removedKeys = append(removedKeys, *ph.ThumbObjectKey)
		}
	}
	for _, u := range req.PhotoUpdates {
		ph, err := s.photoRepo.FindLiveByIDTx(ctx, tx, u.ID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, apperr.NotFound(op, "Photo")
			}
			return nil, fmt.Errorf("submission: find photo: %w", err)
		}
		if ph.SubmissionID != submission.ID {
			return nil, ErrNotOwner
		}
		label, _ := normLabel(models.PhotoInput{Label: u.Label})
		desc, _ := normDesc(u.Description)
		if err := s.photoRepo.UpdateMetaTx(ctx, tx, u.ID, label, desc, u.Label != nil, u.Description != nil); err != nil {
			return nil, fmt.Errorf("submission: update photo: %w", err)
		}
	}

	// 2) Respuestas (misma logica que POST /contributions).
	var firstErr error
	for _, a := range answers {
		if _, err := applyAnswerTx(ctx, tx, s.contribRepo, s.placeRepo, submission.ID, userID, req.PlaceID, a.criterionID, a.opt); err != nil {
			firstErr = err
			break
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}

	// 3) Comentario: nil = no cambia; vacio = se borra.
	if req.Comment != nil {
		trimmed := strings.TrimSpace(*req.Comment)
		var value *string
		if trimmed != "" {
			value = req.Comment
		}
		if err := s.submissionRepo.SetCommentTx(ctx, tx, submission.ID, value); err != nil {
			return nil, fmt.Errorf("submission: set comment: %w", err)
		}
	}

	// 4) Fotos nuevas (los reintentos con el mismo client_id no duplican).
	var toAdd []preparedPhoto
	if len(prepared) > 0 {
		var ids []string
		for _, p := range prepared {
			if p.in.ClientID != "" {
				ids = append(ids, p.in.ClientID)
			}
		}
		existingIDs, err := s.photoRepo.FindLiveByClientIDsTx(ctx, tx, submission.ID, ids)
		if err != nil {
			return nil, fmt.Errorf("submission: client ids: %w", err)
		}
		for _, p := range prepared {
			if p.in.ClientID != "" && existingIDs[p.in.ClientID] {
				continue
			}
			toAdd = append(toAdd, p)
		}
	}
	if len(toAdd) > 0 {
		existing, err := s.photoRepo.CountLiveTx(ctx, tx, submission.ID)
		if err != nil {
			return nil, fmt.Errorf("submission: count photos: %w", err)
		}
		if existing+len(toAdd) > limits.MaxSubmissionPhotos {
			return nil, apperr.BadRequest(op, "submissions.too_many_photos",
				fmt.Sprintf("Esta valoración ya tiene %d fotos y el máximo es %d.", existing, limits.MaxSubmissionPhotos))
		}
		for _, p := range toAdd {
			if p.in.ContributionID != nil {
				ok, err := s.photoRepo.ContributionBelongsTx(ctx, tx, *p.in.ContributionID, userID, req.PlaceID)
				if err != nil {
					return nil, fmt.Errorf("submission: check contribution: %w", err)
				}
				if !ok {
					return nil, apperr.BadRequest(op, "submissions.invalid_contribution",
						"La respuesta asociada a la foto no existe o no es tuya.")
				}
			}
		}
		for _, p := range toAdd {
			up, err := s.upload(ctx, p.data)
			if err != nil {
				return nil, apperr.BadRequest(op, "submissions.invalid_photo", "no se pudo procesar la foto")
			}
			uploadedKeys = append(uploadedKeys, up.ObjectKey)
			if up.ThumbObjectKey != "" {
				uploadedKeys = append(uploadedKeys, up.ThumbObjectKey)
			}
			in := repositories.SavePhotoInput{
				SubmissionID: submission.ID, ContributionID: p.in.ContributionID,
				URL: up.URL, ObjectKey: &up.ObjectKey, Label: p.label, Description: p.desc,
			}
			if up.ThumbURL != "" {
				in.ThumbURL, in.ThumbObjectKey = &up.ThumbURL, &up.ThumbObjectKey
			}
			if p.in.ClientID != "" {
				cid := p.in.ClientID
				in.ClientID = &cid
			}
			if _, err := s.photoRepo.SaveTx(ctx, tx, in); err != nil {
				return nil, fmt.Errorf("submission: save photo: %w", err)
			}
		}
	}

	// 5) Vinculo foto <-> respuesta y cache (n_photos) en la misma TX.
	if s.contribRepo != nil {
		if err := s.contribRepo.LinkPhotosTx(ctx, tx, submission.ID); err != nil {
			return nil, fmt.Errorf("submission: link photos: %w", err)
		}
		if err := s.contribRepo.RecalculateSubmissionCachesTx(ctx, tx, req.PlaceID, submission.ID); err != nil {
			return nil, fmt.Errorf("submission: recalc caches: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("submission: commit: %w", err)
	}
	committed = true

	// Solo tras el commit se borran los ficheros de las fotos eliminadas.
	if deleter != nil && len(removedKeys) > 0 {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, k := range removedKeys {
			_ = deleter.Delete(cctx, k)
		}
	}
	return s.GetMine(ctx, userID, req.PlaceID)
}

func (s *pgSubmissionService) upload(ctx context.Context, data []byte) (*PhotoUpload, error) {
	if t, ok := s.photoSvc.(photoThumbUploader); ok {
		return t.UploadWithThumb(ctx, data)
	}
	url, key, err := s.photoSvc.Upload(ctx, data)
	if err != nil {
		return nil, err
	}
	return &PhotoUpload{URL: url, ObjectKey: key}, nil
}

// GetMine devuelve la valoracion del usuario (respuestas, comentario y fotos).
func (s *pgSubmissionService) GetMine(ctx context.Context, userID, placeID int64) (*models.MySubmission, error) {
	sub, err := s.submissionRepo.FindLiveByUserPlace(ctx, userID, placeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	out := &models.MySubmission{Submission: *sub, Answers: []models.MyAnswer{}, Photos: []models.Photo{}}
	if s.contribRepo != nil {
		answers, err := s.contribRepo.MyAnswers(ctx, sub.ID)
		if err != nil {
			return nil, err
		}
		if answers != nil {
			out.Answers = answers
		}
	}
	photos, err := s.photoRepo.FindBySubmissionIDs(ctx, []int64{sub.ID})
	if err != nil {
		return nil, err
	}
	if photos != nil {
		out.Photos = photos
	}
	return out, nil
}

// GetByPlace devuelve los comentarios + fotos mas recientes de un lugar, hasta
// limits.MaxSubmissionsLegacy (clientes que no paginan).
func (s *pgSubmissionService) GetByPlace(ctx context.Context, placeID, viewerID int64) ([]models.SubmissionWithDetails, error) {
	return s.GetPage(ctx, placeID, viewerID, models.SubmissionPage{Limit: limits.MaxSubmissionsLegacy})
}

func (s *pgSubmissionService) CountByPlace(ctx context.Context, placeID, viewerID int64) (int, error) {
	return s.submissionRepo.CountByPlace(ctx, placeID, viewerID)
}

// GetPage devuelve una pagina de comentarios + fotos ("que cuenta la gente").
func (s *pgSubmissionService) GetPage(ctx context.Context, placeID, viewerID int64, page models.SubmissionPage) ([]models.SubmissionWithDetails, error) {
	submissions, err := s.submissionRepo.FindByPlace(ctx, placeID, viewerID, page)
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
		// No se publica el id interno de la persona: solo si la valoracion es
		// del propio usuario que consulta.
		if viewerID > 0 && submissions[i].UserID == viewerID {
			submissions[i].IsMine = true
		} else {
			submissions[i].UserID = 0
		}
	}
	return submissions, nil
}
