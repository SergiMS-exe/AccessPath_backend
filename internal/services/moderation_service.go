package services

import (
	"context"
	"errors"
	"fmt"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotModerator se devuelve cuando el usuario no tiene el rol de moderador.
var ErrNotModerator = errors.New("not a moderator")

// ModerationService gestiona denuncias, bloqueos y decisiones de moderacion.
type ModerationService interface {
	IsModerator(ctx context.Context, userID int64) (bool, error)
	Report(ctx context.Context, userID int64, req models.ReportRequest) error
	Block(ctx context.Context, userID, submissionID int64) error
	Unblock(ctx context.Context, userID, blockedID int64) error
	ListBlocks(ctx context.Context, userID int64) ([]models.BlockedUser, error)
	ListReports(ctx context.Context, status string, limit, offset int) ([]models.ReportView, error)
	ResolveReport(ctx context.Context, moderatorID, reportID int64, req models.ResolveReportRequest) error
	ListPendingPlaces(ctx context.Context, limit, offset int) ([]models.PendingPlace, error)
	DecidePlace(ctx context.Context, moderatorID, placeID int64, req models.PlaceDecisionRequest) error
	ListActions(ctx context.Context, limit, offset int) ([]models.ModerationActionView, error)
}

type pgModerationService struct {
	db   *pgxpool.Pool
	repo repositories.ModerationRepository
}

func NewModerationService(db *pgxpool.Pool, repo repositories.ModerationRepository) ModerationService {
	return &pgModerationService{db: db, repo: repo}
}

var _ ModerationService = (*pgModerationService)(nil)

func (s *pgModerationService) IsModerator(ctx context.Context, userID int64) (bool, error) {
	return s.repo.IsModerator(ctx, userID)
}

func (s *pgModerationService) Report(ctx context.Context, userID int64, req models.ReportRequest) error {
	ok, err := s.repo.TargetExists(ctx, req.TargetType, req.TargetID)
	if err != nil {
		return apperr.Wrap("reports.create", err)
	}
	if !ok {
		return apperr.NotFound("reports.create", "Contenido")
	}
	if err := s.repo.CreateReport(ctx, userID, req); err != nil {
		return apperr.Wrap("reports.create", err)
	}
	return nil
}

func (s *pgModerationService) Block(ctx context.Context, userID, submissionID int64) error {
	ok, err := s.repo.BlockAuthor(ctx, userID, submissionID)
	if err != nil {
		return apperr.Wrap("blocks.create", err)
	}
	if !ok {
		return apperr.BadRequest("blocks.create", "blocks.invalid_target",
			"No se puede bloquear a este usuario.")
	}
	return nil
}

func (s *pgModerationService) Unblock(ctx context.Context, userID, blockedID int64) error {
	if err := s.repo.Unblock(ctx, userID, blockedID); err != nil {
		return apperr.Wrap("blocks.delete", err)
	}
	return nil
}

func (s *pgModerationService) ListBlocks(ctx context.Context, userID int64) ([]models.BlockedUser, error) {
	out, err := s.repo.ListBlocks(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("blocks.list", err)
	}
	if out == nil {
		out = []models.BlockedUser{}
	}
	return out, nil
}

func (s *pgModerationService) ListReports(ctx context.Context, status string, limit, offset int) ([]models.ReportView, error) {
	if status == "" {
		status = "open"
	}
	if status != "open" && status != "resolved" && status != "dismissed" {
		return nil, apperr.BadRequest("moderation.reports", "moderation.invalid_status", "estado no valido")
	}
	out, err := s.repo.ListReports(ctx, status, limit, offset)
	if err != nil {
		return nil, apperr.Wrap("moderation.reports", err)
	}
	if out == nil {
		out = []models.ReportView{}
	}
	return out, nil
}

// ResolveReport oculta el contenido o descarta la denuncia, cierra todas las
// denuncias abiertas del mismo contenido y deja constancia en el registro, todo
// en una transaccion.
func (s *pgModerationService) ResolveReport(ctx context.Context, moderatorID, reportID int64, req models.ResolveReportRequest) error {
	rep, err := s.repo.GetReport(ctx, reportID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("moderation.resolve", "Denuncia")
		}
		return apperr.Wrap("moderation.resolve", err)
	}
	if rep.Status != "open" {
		return apperr.BadRequest("moderation.resolve", "moderation.already_closed", "La denuncia ya está cerrada.")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("moderation: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	status := "dismissed"
	if req.Action == "hide" {
		status = "resolved"
		if err := s.repo.HideTargetTx(ctx, tx, rep.TargetType, rep.TargetID); err != nil {
			return fmt.Errorf("moderation: hide: %w", err)
		}
	}
	if err := s.repo.CloseReportsTx(ctx, tx, rep.TargetType, rep.TargetID, status, moderatorID); err != nil {
		return fmt.Errorf("moderation: close: %w", err)
	}
	if err := s.repo.LogActionTx(ctx, tx, moderatorID, req.Action, rep.TargetType, rep.TargetID, &reportID, req.Note); err != nil {
		return fmt.Errorf("moderation: log: %w", err)
	}
	return tx.Commit(ctx)
}

func (s *pgModerationService) ListPendingPlaces(ctx context.Context, limit, offset int) ([]models.PendingPlace, error) {
	out, err := s.repo.ListPendingPlaces(ctx, limit, offset)
	if err != nil {
		return nil, apperr.Wrap("moderation.places", err)
	}
	if out == nil {
		out = []models.PendingPlace{}
	}
	return out, nil
}

func (s *pgModerationService) DecidePlace(ctx context.Context, moderatorID, placeID int64, req models.PlaceDecisionRequest) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("moderation: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	status, action := "verified", "verify_place"
	if req.Decision == "reject" {
		status, action = "rejected", "reject_place"
	}
	changed, err := s.repo.SetPlaceStatusTx(ctx, tx, placeID, status)
	if err != nil {
		return fmt.Errorf("moderation: place status: %w", err)
	}
	if !changed {
		return apperr.NotFound("moderation.place", "Lugar pendiente")
	}
	if err := s.repo.LogActionTx(ctx, tx, moderatorID, action, "place", placeID, nil, req.Note); err != nil {
		return fmt.Errorf("moderation: log: %w", err)
	}
	return tx.Commit(ctx)
}

func (s *pgModerationService) ListActions(ctx context.Context, limit, offset int) ([]models.ModerationActionView, error) {
	out, err := s.repo.ListActions(ctx, limit, offset)
	if err != nil {
		return nil, apperr.Wrap("moderation.log", err)
	}
	if out == nil {
		out = []models.ModerationActionView{}
	}
	return out, nil
}
