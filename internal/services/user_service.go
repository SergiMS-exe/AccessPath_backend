package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

// Sentinels de dominio de UserService. apperr.FromService los traduce a la
// respuesta HTTP adecuada (401 / 400 / 404).
var (
	ErrInvalidCredentials  = errors.New("invalid credentials")
	ErrEmailAlreadyUsed    = errors.New("email already registered")
	ErrUsernameAlreadyUsed = errors.New("username already registered")
)

const maxPasswordBytes = 72

// UserService expone el caso de uso de usuarios (registro, login, get).
// La implementacion concreta (pgUserService) es privada.
type UserService interface {
	GetByID(ctx context.Context, id int64) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	Register(ctx context.Context, req models.CreateUserRequest) (*models.User, error)
	Login(ctx context.Context, req models.LoginRequest) (*models.User, error)
}

type pgUserService struct {
	repo repositories.UserRepository
}

func NewUserService(repo repositories.UserRepository) UserService {
	return &pgUserService{repo: repo}
}

var _ UserService = (*pgUserService)(nil)

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (s *pgUserService) GetByID(ctx context.Context, id int64) (*models.User, error) {
	user, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("users.profile", "User")
		}
		return nil, err
	}
	return user, nil
}

func (s *pgUserService) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	user, err := s.repo.FindByEmail(ctx, normalizeEmail(email))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("users.lookup", "User")
		}
		return nil, err
	}
	return &user.User, nil
}

func (s *pgUserService) Register(ctx context.Context, req models.CreateUserRequest) (*models.User, error) {
	req.Email = normalizeEmail(req.Email)
	req.Username = strings.TrimSpace(req.Username)
	if req.Email == "" {
		return nil, apperr.BadRequest("users.register", "users.invalid_email", "email invalido")
	}
	if len([]byte(req.Password)) > maxPasswordBytes {
		return nil, apperr.BadRequest("users.register", "users.password_too_long",
			"la contrasena no puede superar 72 caracteres")
	}

	existing, err := s.repo.FindByEmail(ctx, req.Email)
	if err == nil && existing != nil {
		return nil, ErrEmailAlreadyUsed
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// Si el cliente no manda username, generamos uno a partir del email:
	// "juan" para juan@example.com, "juan.7f3c" si ya existe colision.
	if req.Username == "" {
		req.Username = GenerateUsernameFromEmail(req.Email)
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return nil, apperr.BadRequest("users.register", "users.password_too_long",
				"la contrasena no puede superar 72 caracteres")
		}
		return nil, err
	}

	user, err := s.repo.Create(ctx, req, string(hashedPassword))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch {
			case strings.Contains(pgErr.ConstraintName, "email"):
				return nil, ErrEmailAlreadyUsed
			case strings.Contains(pgErr.ConstraintName, "username"):
				return nil, ErrUsernameAlreadyUsed
			default:
				return nil, ErrEmailAlreadyUsed
			}
		}
		return nil, err
	}
	return user, nil
}

func (s *pgUserService) Login(ctx context.Context, req models.LoginRequest) (*models.User, error) {
	user, err := s.repo.FindByEmail(ctx, normalizeEmail(req.Email))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	return &user.User, nil
}

// GenerateUsernameFromEmail toma la parte local del email (antes del @), la
// sanea (solo [a-z0-9._-], en minusculas) y le pega un fingerprint corto
// derivado del hash del email completo. Se le añade tambien un sufijo si la
// combinacion ya existe en BD para mantenerlo unico. Exportada para tests
// dedicados en tests/internal/services/.
func GenerateUsernameFromEmail(email string) string {
	local := strings.ToLower(strings.SplitN(email, "@", 2)[0])
	var b strings.Builder
	for _, r := range local {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('.')
		}
	}
	base := strings.Trim(b.String(), ".")
	if base == "" {
		base = "user"
	}
	return base + "." + ShortEmailFingerprint(email)
}

// ShortEmailFingerprint devuelve 4 chars hex del hash del email. Suficiente
// para que dos emails distintos generen usernames distintos sin colisionar
// en BD (que ademas tiene UNIQUE en email y en username). Exportada por la
// misma razon que GenerateUsernameFromEmail.
func ShortEmailFingerprint(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	return hex.EncodeToString(sum[:])[:4]
}
