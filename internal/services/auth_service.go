package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/mailer"
	"accesspath/pkg/token"

	"github.com/jackc/pgx/v5"
)

// Sentinels de autenticacion.
var (
	ErrInvalidRefresh   = errors.New("invalid refresh token")
	ErrInvalidUserToken = errors.New("invalid or expired token")
)

const (
	// SessionMaxAge es la vida absoluta de una sesion (aunque se renueve).
	SessionMaxAge = 180 * 24 * time.Hour
	// RefreshGrace es el margen en el que reutilizar un refresh token ya
	// rotado se considera un refresco simultaneo legitimo.
	RefreshGrace = 20 * time.Second

	verifyTTL = 48 * time.Hour
	resetTTL  = time.Hour
)

// AuthService orquesta sesiones, contrasenas y verificacion de email.
type AuthService interface {
	Login(ctx context.Context, req models.LoginRequest, clientIP string) (*models.LoginResponse, error)
	// LegacyRegister es el alta antigua (201 + tokens, 409 si existe).
	LegacyRegister(ctx context.Context, req models.CreateUserRequest) (*models.LoginResponse, error)
	// Signup es el alta con respuesta neutra.
	Signup(ctx context.Context, req models.SignupRequest) error
	Refresh(ctx context.Context, rawRefresh string) (*models.TokenPair, error)
	Logout(ctx context.Context, rawRefresh string) error
	LogoutAll(ctx context.Context, userID int64) error
	ChangePassword(ctx context.Context, userID int64, req models.ChangePasswordRequest) (*models.TokenPair, error)
	ForgotPassword(ctx context.Context, email string) error
	ResetPassword(ctx context.Context, rawToken, newPassword string) error
	VerifyEmail(ctx context.Context, rawToken string) error
	ResendVerification(ctx context.Context, userID int64) error
	SessionActive(ctx context.Context, sessionID string) (bool, error)
}

// AuthOptions agrupa dependencias y ajustes de AuthService.
type AuthOptions struct {
	Secret               string
	WebBaseURL           string
	LegacyRefreshEnabled bool
}

type pgAuthService struct {
	users    UserService
	userRepo repositories.UserRepository
	sessions repositories.SessionRepository
	tokens   repositories.UserTokenRepository
	mail     mailer.Sender
	throttle *LoginThrottle
	opts     AuthOptions
}

func NewAuthService(users UserService, userRepo repositories.UserRepository,
	sessions repositories.SessionRepository, tokens repositories.UserTokenRepository,
	mail mailer.Sender, throttle *LoginThrottle, opts AuthOptions) AuthService {
	return &pgAuthService{users: users, userRepo: userRepo, sessions: sessions,
		tokens: tokens, mail: mail, throttle: throttle, opts: opts}
}

var _ AuthService = (*pgAuthService)(nil)

func (s *pgAuthService) newPair(ctx context.Context, user *models.User) (*models.TokenPair, error) {
	raw, hash, err := token.NewOpaque()
	if err != nil {
		return nil, err
	}
	sid, err := s.sessions.CreateSession(ctx, user.ID, hash, token.RefreshTTL, SessionMaxAge)
	if err != nil {
		return nil, err
	}
	return s.pairFor(user.Email, sid, raw)
}

func (s *pgAuthService) pairFor(email, sid, rawRefresh string) (*models.TokenPair, error) {
	access, err := token.IssueSessionAccessToken(s.opts.Secret, email, sid)
	if err != nil {
		return nil, err
	}
	return &models.TokenPair{Token: access, RefreshToken: rawRefresh}, nil
}

func (s *pgAuthService) Login(ctx context.Context, req models.LoginRequest, clientIP string) (*models.LoginResponse, error) {
	email := normalizeEmail(req.Email)
	if err := s.throttle.Check(ctx, email, clientIP); err != nil {
		return nil, err
	}
	user, err := s.users.Login(ctx, req)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			s.throttle.Failure(ctx, email, clientIP)
		}
		return nil, err
	}
	s.throttle.Success(ctx, email, clientIP)
	pair, err := s.newPair(ctx, user)
	if err != nil {
		return nil, err
	}
	return &models.LoginResponse{Token: pair.Token, RefreshToken: pair.RefreshToken, User: *user}, nil
}

func (s *pgAuthService) LegacyRegister(ctx context.Context, req models.CreateUserRequest) (*models.LoginResponse, error) {
	user, err := s.users.Register(ctx, req)
	if err != nil {
		return nil, err
	}
	s.sendVerification(ctx, user)
	pair, err := s.newPair(ctx, user)
	if err != nil {
		return nil, err
	}
	return &models.LoginResponse{Token: pair.Token, RefreshToken: pair.RefreshToken, User: *user}, nil
}

func (s *pgAuthService) Signup(ctx context.Context, req models.SignupRequest) error {
	user, created, err := s.users.CreateAccount(ctx, req)
	if err != nil {
		return err
	}
	if created {
		s.sendVerification(ctx, user)
		return nil
	}
	// Email ya registrado: se avisa al propietario, sin diferencias visibles
	// para quien llama.
	s.sendAsync(mailer.Message{
		To:      normalizeEmail(req.Email),
		Subject: "Intento de registro en AccessPath",
		Body: "Alguien ha intentado crear una cuenta en AccessPath con este correo, " +
			"pero ya tienes una.\n\nSi has sido tú, inicia sesión o usa «¿Has olvidado tu contraseña?». " +
			"Si no, puedes ignorar este mensaje.\n",
	})
	return nil
}

func (s *pgAuthService) Refresh(ctx context.Context, rawRefresh string) (*models.TokenPair, error) {
	if strings.TrimSpace(rawRefresh) == "" {
		return nil, ErrInvalidRefresh
	}
	raw, hash, err := token.NewOpaque()
	if err != nil {
		return nil, err
	}
	claim, err := s.sessions.Rotate(ctx, token.HashOpaque(rawRefresh), hash, token.RefreshTTL, RefreshGrace)
	switch {
	case err == nil:
		user, uerr := s.users.GetByID(ctx, claim.UserID)
		if uerr != nil {
			return nil, ErrInvalidRefresh
		}
		return s.pairFor(user.Email, claim.SessionID, raw)
	case errors.Is(err, repositories.ErrRefreshUnknown):
		return s.refreshLegacy(ctx, rawRefresh, raw, hash)
	case errors.Is(err, repositories.ErrRefreshExpired), errors.Is(err, repositories.ErrRefreshRevoked):
		return nil, ErrInvalidRefresh
	case errors.Is(err, repositories.ErrRefreshReused):
		slog.Warn("refresh_reuse_detected")
		return nil, ErrInvalidRefresh
	}
	return nil, err
}

// refreshLegacy canjea un refresh JWT antiguo (instalaciones previas a las
// sesiones de servidor) por un token nuevo almacenado. Solo una vez por token.
func (s *pgAuthService) refreshLegacy(ctx context.Context, rawRefresh, newRaw, newHash string) (*models.TokenPair, error) {
	if !s.opts.LegacyRefreshEnabled {
		return nil, ErrInvalidRefresh
	}
	claims, err := token.ParseToken(s.opts.Secret, rawRefresh)
	if err != nil {
		return nil, ErrInvalidRefresh
	}
	if tt, _ := claims[token.ClaimType].(string); tt != token.TypeRefresh {
		return nil, ErrInvalidRefresh
	}
	email, _ := claims[token.ClaimEmail].(string)
	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		return nil, ErrInvalidRefresh
	}
	remaining := token.RefreshTTL
	if exp, ok := claims["exp"].(float64); ok {
		remaining = time.Until(time.Unix(int64(exp), 0))
		if remaining <= 0 {
			return nil, ErrInvalidRefresh
		}
	}
	sid, err := s.sessions.AdoptLegacy(ctx, user.ID, token.HashOpaque(rawRefresh), newHash,
		token.RefreshTTL, SessionMaxAge, remaining)
	if err != nil {
		if errors.Is(err, repositories.ErrRefreshReused) {
			return nil, ErrInvalidRefresh
		}
		return nil, err
	}
	return s.pairFor(user.Email, sid, newRaw)
}

func (s *pgAuthService) Logout(ctx context.Context, rawRefresh string) error {
	if strings.TrimSpace(rawRefresh) == "" {
		return nil
	}
	return s.sessions.RevokeByToken(ctx, token.HashOpaque(rawRefresh))
}

func (s *pgAuthService) LogoutAll(ctx context.Context, userID int64) error {
	return s.sessions.RevokeAllForUser(ctx, userID, "logout_all")
}

func (s *pgAuthService) ChangePassword(ctx context.Context, userID int64, req models.ChangePasswordRequest) (*models.TokenPair, error) {
	if err := s.users.ChangePassword(ctx, userID, req.CurrentPassword, req.NewPassword); err != nil {
		return nil, err
	}
	if err := s.sessions.RevokeAllForUser(ctx, userID, "password_changed"); err != nil {
		return nil, err
	}
	// El dispositivo actual recibe una sesion nueva para no sacar al usuario.
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.newPair(ctx, user)
}

func (s *pgAuthService) ForgotPassword(ctx context.Context, email string) error {
	email = normalizeEmail(email)
	u, err := s.userRepo.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // respuesta neutra
		}
		slog.Error("forgot_password_lookup", slog.Any("err", err))
		return nil
	}
	raw, hash, err := token.NewOpaque()
	if err != nil {
		return nil
	}
	if err := s.tokens.Create(ctx, u.ID, repositories.PurposePasswordReset, hash, resetTTL); err != nil {
		slog.Error("forgot_password_token", slog.Any("err", err))
		return nil
	}
	link := fmt.Sprintf("%s/restablecer-contrasena?token=%s", s.opts.WebBaseURL, raw)
	s.sendAsync(mailer.Message{
		To:      u.Email,
		Subject: "Restablece tu contraseña de AccessPath",
		Body: "Hemos recibido una solicitud para restablecer tu contraseña.\n\n" +
			"Abre este enlace (caduca en 1 hora y solo sirve una vez):\n" + link + "\n\n" +
			"Si no lo has pedido tú, ignora este mensaje: tu contraseña no cambiará.\n",
	})
	return nil
}

func (s *pgAuthService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	if err := validateNewPassword("auth.reset_password", newPassword); err != nil {
		return err
	}
	uid, err := s.tokens.Consume(ctx, repositories.PurposePasswordReset, token.HashOpaque(rawToken))
	if err != nil {
		if errors.Is(err, repositories.ErrUserTokenInvalid) {
			return ErrInvalidUserToken
		}
		return err
	}
	if err := s.users.SetPassword(ctx, uid, newPassword); err != nil {
		return err
	}
	// Recibir el enlace demuestra control del correo.
	_ = s.users.MarkEmailVerified(ctx, uid)
	return s.sessions.RevokeAllForUser(ctx, uid, "password_reset")
}

func (s *pgAuthService) VerifyEmail(ctx context.Context, rawToken string) error {
	uid, err := s.tokens.Consume(ctx, repositories.PurposeEmailVerify, token.HashOpaque(rawToken))
	if err != nil {
		if errors.Is(err, repositories.ErrUserTokenInvalid) {
			return ErrInvalidUserToken
		}
		return err
	}
	return s.users.MarkEmailVerified(ctx, uid)
}

func (s *pgAuthService) ResendVerification(ctx context.Context, userID int64) error {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.EmailVerifiedAt != nil {
		return nil
	}
	s.sendVerification(ctx, u)
	return nil
}

func (s *pgAuthService) SessionActive(ctx context.Context, sessionID string) (bool, error) {
	return s.sessions.IsActive(ctx, sessionID)
}

func (s *pgAuthService) sendVerification(ctx context.Context, u *models.User) {
	raw, hash, err := token.NewOpaque()
	if err != nil {
		return
	}
	if err := s.tokens.Create(ctx, u.ID, repositories.PurposeEmailVerify, hash, verifyTTL); err != nil {
		slog.Error("verify_token", slog.Any("err", err))
		return
	}
	link := fmt.Sprintf("%s/verificar-email?token=%s", s.opts.WebBaseURL, raw)
	s.sendAsync(mailer.Message{
		To:      u.Email,
		Subject: "Confirma tu correo en AccessPath",
		Body: "Gracias por unirte a AccessPath.\n\nConfirma tu correo abriendo este enlace " +
			"(caduca en 48 horas y solo sirve una vez):\n" + link + "\n\n" +
			"Si no has creado la cuenta, ignora este mensaje.\n",
	})
}

// sendAsync envia sin bloquear la respuesta (y sin diferencias de tiempo
// entre rutas). Los errores solo se registran, sin datos personales.
func (s *pgAuthService) sendAsync(msg mailer.Message) {
	if s.mail == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := s.mail.Send(ctx, msg); err != nil && !errors.Is(err, mailer.ErrDisabled) {
			slog.Error("mail_send_failed", slog.Any("err", err))
		}
	}()
}
