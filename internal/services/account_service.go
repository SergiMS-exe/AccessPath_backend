package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

// ErrAliasTaken se devuelve si el alias ya esta en uso.
var ErrAliasTaken = errors.New("alias already used")

var aliasRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{1,38}[\p{L}\p{N}]$`)

// AccountService: borrado de cuenta, exportacion y alias.
type AccountService interface {
	Delete(ctx context.Context, userID int64, password string) error
	Export(ctx context.Context, userID int64) (*repositories.AccountExport, error)
	SetAlias(ctx context.Context, userID int64, alias string) error
}

type pgAccountService struct {
	db       *pgxpool.Pool
	repo     repositories.AccountRepository
	users    repositories.UserRepository
	photoSvc PhotoServiceInterface
}

func NewAccountService(db *pgxpool.Pool, repo repositories.AccountRepository,
	users repositories.UserRepository, photoSvc PhotoServiceInterface) AccountService {
	return &pgAccountService{db: db, repo: repo, users: users, photoSvc: photoSvc}
}

var _ AccountService = (*pgAccountService)(nil)

// Delete exige la contrasena, anonimiza los datos en una transaccion y, una vez
// confirmada, borra los ficheros de MinIO. Un fallo borrando ficheros se
// registra (sin datos personales) pero no revierte el borrado de la cuenta.
func (s *pgAccountService) Delete(ctx context.Context, userID int64, password string) error {
	u, err := s.users.FindByID(ctx, userID)
	if err != nil {
		return apperr.Unauthorized("account.delete", "sesión no válida")
	}
	full, err := s.users.FindByEmail(ctx, u.Email)
	if err != nil {
		return apperr.Unauthorized("account.delete", "sesión no válida")
	}
	if bcrypt.CompareHashAndPassword([]byte(full.PasswordHash), []byte(password)) != nil {
		return ErrInvalidCredentials
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("account: begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	keys, err := s.repo.AnonymizeTx(ctx, tx, userID)
	if err != nil {
		return fmt.Errorf("account: anonymize: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("account: commit: %w", err)
	}

	if del, ok := s.photoSvc.(photoObjectDeleter); ok {
		cctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		failed := 0
		for _, k := range keys {
			if err := del.Delete(cctx, k); err != nil {
				failed++
			}
		}
		if failed > 0 {
			slog.Error("account_delete_orphan_objects", slog.Int("count", failed))
		}
	}
	return nil
}

func (s *pgAccountService) Export(ctx context.Context, userID int64) (*repositories.AccountExport, error) {
	exp, err := s.repo.Export(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("account.export", err)
	}
	return exp, nil
}

func (s *pgAccountService) SetAlias(ctx context.Context, userID int64, alias string) error {
	alias = strings.Join(strings.Fields(alias), " ")
	if n := utf8.RuneCountInString(alias); n < 3 || n > 40 || !aliasRe.MatchString(alias) {
		return apperr.BadRequest("account.alias", "account.invalid_alias",
			"El alias debe tener entre 3 y 40 caracteres: letras, números, espacios, punto, guion o guion bajo.")
	}
	if strings.Contains(alias, "@") {
		return apperr.BadRequest("account.alias", "account.invalid_alias", "El alias no puede ser un correo.")
	}
	if err := s.repo.UpdateAlias(ctx, userID, alias); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrAliasTaken
		}
		return apperr.Wrap("account.alias", err)
	}
	return nil
}
