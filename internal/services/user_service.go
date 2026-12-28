package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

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

const (
	maxPasswordBytes = 72
	// MinPasswordLength es el minimo para altas y cambios (no afecta al login).
	MinPasswordLength = 10
)

// dummyHash es un hash bcrypt valido de una cadena aleatoria. Se compara en
// el login cuando el email no existe para igualar el tiempo de respuesta.
var dummyHash = func() []byte {
	h, err := bcrypt.GenerateFromPassword([]byte("accesspath-dummy-password"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return h
}()

// UserService expone el caso de uso de usuarios (registro, login, get).
// La implementacion concreta (pgUserService) es privada.
type UserService interface {
	GetByID(ctx context.Context, id int64) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	Register(ctx context.Context, req models.CreateUserRequest) (*models.User, error)
	Login(ctx context.Context, req models.LoginRequest) (*models.User, error)
	// CreateAccount crea la cuenta sin revelar si el email existia: devuelve
	// created=false (y consume el mismo tiempo de bcrypt) si ya estaba.
	CreateAccount(ctx context.Context, req models.SignupRequest) (user *models.User, created bool, err error)
	// ChangePassword valida la actual y fija la nueva.
	ChangePassword(ctx context.Context, userID int64, current, next string) error
	// SetPassword fija una contrasena nueva sin pedir la actual (recuperacion).
	SetPassword(ctx context.Context, userID int64, next string) error
	MarkEmailVerified(ctx context.Context, userID int64) error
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
	if err := validateNewPassword("users.register", req.Password); err != nil {
		return nil, err
	}

	existing, err := s.repo.FindByEmail(ctx, req.Email)
	if err == nil && existing != nil {
		return nil, ErrEmailAlreadyUsed
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// Si el cliente no manda username, asignamos un alias aleatorio neutro
	// (nunca derivado del email).
	if req.Username == "" {
		req.Username = GenerateAlias()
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
			// Mismo coste que un login real para no revelar si el email existe.
			_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(req.Password))
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	return &user.User, nil
}

// GenerateAlias devuelve un alias aleatorio neutro del estilo "usuario-k7m2q9",
// sin relacion con el email. Exportada para tests.
func GenerateAlias() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "usuario-" + string(b)
}

func validateNewPassword(op, pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return apperr.BadRequest(op, "users.password_too_short",
			fmt.Sprintf("la contraseña debe tener al menos %d caracteres", MinPasswordLength))
	}
	if len([]byte(pw)) > maxPasswordBytes {
		return apperr.BadRequest(op, "users.password_too_long",
			"la contraseña no puede superar 72 bytes")
	}
	return nil
}

func (s *pgUserService) CreateAccount(ctx context.Context, req models.SignupRequest) (*models.User, bool, error) {
	email := normalizeEmail(req.Email)
	if email == "" {
		return nil, false, apperr.BadRequest("users.signup", "users.invalid_email", "email inválido")
	}
	if !req.AgeConfirmed || !req.AcceptTerms {
		return nil, false, apperr.BadRequest("users.signup", "users.consent_required",
			"Debes confirmar que tienes 14 años o más y aceptar los términos y la política de privacidad.")
	}
	if err := validateNewPassword("users.signup", req.Password); err != nil {
		return nil, false, err
	}
	// El hash se calcula siempre: mismo coste exista o no el email.
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, false, err
	}
	if _, err := s.repo.FindByEmail(ctx, email); err == nil {
		return nil, false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	username := strings.TrimSpace(req.Username)
	for attempt := 0; attempt < 4; attempt++ {
		name := username
		if name == "" {
			name = GenerateAlias()
		}
		user, err := s.repo.Create(ctx, models.CreateUserRequest{Username: name, Email: email, Password: req.Password}, string(hash))
		if err == nil {
			if cerr := s.repo.RecordSignupConsent(ctx, user.ID, strings.TrimSpace(req.TermsVersion)); cerr != nil {
				return nil, false, cerr
			}
			return user, true, nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "username") && username == "" {
				continue
			}
			// Carrera: el email se registro entre medias.
			return nil, false, nil
		}
		return nil, false, err
	}
	return nil, false, ErrUsernameAlreadyUsed
}

func (s *pgUserService) ChangePassword(ctx context.Context, userID int64, current, next string) error {
	if err := validateNewPassword("users.change_password", next); err != nil {
		return err
	}
	u, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	full, err := s.repo.FindByEmail(ctx, u.Email)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(full.PasswordHash), []byte(current)); err != nil {
		return ErrInvalidCredentials
	}
	return s.SetPassword(ctx, userID, next)
}

func (s *pgUserService) SetPassword(ctx context.Context, userID int64, next string) error {
	if err := validateNewPassword("users.set_password", next); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.repo.UpdatePasswordHash(ctx, userID, string(hash))
}

func (s *pgUserService) MarkEmailVerified(ctx context.Context, userID int64) error {
	return s.repo.MarkEmailVerified(ctx, userID)
}
