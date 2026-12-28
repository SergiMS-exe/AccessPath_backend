package services_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/internal/services"
	"accesspath/pkg/ratelimit"
	"accesspath/pkg/token"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"accesspath/tests/internal/fakes"
)

const authSecret = "test-secret-for-auth-service-32+chars!"

type authEnv struct {
	svc      services.AuthService
	users    *fakes.RepoUser
	sessions *fakes.RepoSession
	tokens   *fakes.RepoUserToken
	mail     *fakes.MailBox
	store    *ratelimit.MemoryStore
}

func newAuthEnv(t *testing.T, legacy bool) *authEnv {
	t.Helper()
	e := &authEnv{
		users: &fakes.RepoUser{}, sessions: &fakes.RepoSession{}, tokens: &fakes.RepoUserToken{},
		mail: fakes.NewMailBox(), store: ratelimit.NewMemoryStore(),
	}
	us := services.NewUserService(e.users)
	e.svc = services.NewAuthService(us, e.users, e.sessions, e.tokens, e.mail,
		services.NewLoginThrottle(e.store), services.AuthOptions{
			Secret: authSecret, WebBaseURL: "https://web.test", LegacyRefreshEnabled: legacy,
		})
	return e
}

func hashOf(t *testing.T, pw string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	require.NoError(t, err)
	return string(h)
}

func (e *authEnv) withUser(t *testing.T, id int64, email, pw string) {
	t.Helper()
	h := hashOf(t, pw)
	e.users.FindByEmailFn = func(_ context.Context, em string) (*models.UserWithPassword, error) {
		if em != email {
			return nil, pgx.ErrNoRows
		}
		return &models.UserWithPassword{User: models.User{ID: id, Email: email}, PasswordHash: h}, nil
	}
	e.users.FindByIDFn = func(_ context.Context, uid int64) (*models.User, error) {
		return &models.User{ID: uid, Email: email}, nil
	}
}

// --- Login + limite por cuenta ---------------------------------------------

func TestAuth_Login_ThrottlesPerAccountAndIPButNotOtherIPs(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 1, "ana@example.com", "correcta-123")
	ctx := context.Background()
	bad := models.LoginRequest{Email: "ana@example.com", Password: "mala"}

	for i := 0; i < 5; i++ {
		_, err := e.svc.Login(ctx, bad, "203.0.113.9")
		assert.ErrorIs(t, err, services.ErrInvalidCredentials)
	}
	_, err := e.svc.Login(ctx, bad, "203.0.113.9")
	assert.ErrorIs(t, err, services.ErrTooManyAttempts, "ese origen queda limitado")

	// El atacante NO bloquea a la persona real desde otra IP.
	resp, err := e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "correcta-123"}, "198.51.100.7")
	require.NoError(t, err)
	assert.NotEmpty(t, resp.RefreshToken)
	claims, err := token.ParseToken(authSecret, resp.Token)
	require.NoError(t, err)
	assert.Equal(t, "sid-1", claims[token.ClaimSession])
}

func TestAuth_Login_AccountGlobalLimitSparesKnownIPAndExpires(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 1, "ana@example.com", "correcta-123")
	ctx := context.Background()
	now := time.Now()
	e.store.SetClock(func() time.Time { return now })

	// La usuaria ya entro antes desde su IP habitual.
	_, err := e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "correcta-123"}, "192.0.2.50")
	require.NoError(t, err)

	// Una botnet satura el limite global de la cuenta con IPs distintas.
	for i := 0; i < 20; i++ {
		ip := "10.0.0." + string(rune('a'+i))
		_, _ = e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "x"}, ip)
	}
	_, err = e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "correcta-123"}, "10.9.9.9")
	assert.ErrorIs(t, err, services.ErrTooManyAttempts, "IP desconocida bloqueada por cuenta")
	_, err = e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "correcta-123"}, "192.0.2.50")
	assert.NoError(t, err, "IP conocida de la usuaria sigue entrando")

	// El bloqueo es temporal: caduca con la ventana.
	now = now.Add(16 * time.Minute)
	_, err = e.svc.Login(ctx, models.LoginRequest{Email: "ana@example.com", Password: "correcta-123"}, "10.9.9.9")
	assert.NoError(t, err)
}

func TestAuth_Login_UnknownEmailCountsAsFailureToo(t *testing.T) {
	e := newAuthEnv(t, true)
	e.users.FindByEmailFn = func(context.Context, string) (*models.UserWithPassword, error) { return nil, pgx.ErrNoRows }
	for i := 0; i < 5; i++ {
		_, err := e.svc.Login(context.Background(), models.LoginRequest{Email: "x@y.com", Password: "p"}, "1.1.1.1")
		assert.ErrorIs(t, err, services.ErrInvalidCredentials)
	}
	_, err := e.svc.Login(context.Background(), models.LoginRequest{Email: "x@y.com", Password: "p"}, "1.1.1.1")
	assert.ErrorIs(t, err, services.ErrTooManyAttempts, "mismo comportamiento exista o no la cuenta")
}

// --- Login: tiempo igualado -------------------------------------------------

func TestUserService_Login_UnknownEmailSpendsBcryptTime(t *testing.T) {
	repo := &fakes.RepoUser{}
	repo.FindByEmailFn = func(context.Context, string) (*models.UserWithPassword, error) { return nil, pgx.ErrNoRows }
	svc := services.NewUserService(repo)
	start := time.Now()
	_, err := svc.Login(context.Background(), models.LoginRequest{Email: "no@existe.com", Password: "loquesea"})
	elapsed := time.Since(start)
	assert.ErrorIs(t, err, services.ErrInvalidCredentials)
	assert.Greater(t, elapsed, 15*time.Millisecond, "debe hacer una comparacion bcrypt ficticia")
}

// --- Refresh ---------------------------------------------------------------

func TestAuth_Refresh_RotatesAndReturnsNewTokens(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 7, "ana@example.com", "x")
	e.sessions.RotateFn = func(_ context.Context, hash, newHash string) (*repositories.RefreshClaim, error) {
		assert.Equal(t, token.HashOpaque("viejo"), hash)
		assert.NotEmpty(t, newHash)
		return &repositories.RefreshClaim{SessionID: "s-9", UserID: 7}, nil
	}
	pair, err := e.svc.Refresh(context.Background(), "viejo")
	require.NoError(t, err)
	assert.NotEqual(t, "viejo", pair.RefreshToken)
	claims, err := token.ParseToken(authSecret, pair.Token)
	require.NoError(t, err)
	assert.Equal(t, "s-9", claims[token.ClaimSession])
}

func TestAuth_Refresh_ReuseAndRevokedAreInvalid(t *testing.T) {
	for _, rerr := range []error{repositories.ErrRefreshReused, repositories.ErrRefreshRevoked, repositories.ErrRefreshExpired} {
		e := newAuthEnv(t, true)
		e.sessions.RotateFn = func(context.Context, string, string) (*repositories.RefreshClaim, error) { return nil, rerr }
		_, err := e.svc.Refresh(context.Background(), "tok")
		assert.ErrorIs(t, err, services.ErrInvalidRefresh)
	}
}

func TestAuth_Refresh_LegacyJWTExchangedOnce(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 7, "ana@example.com", "x")
	e.users.FindByEmailFn = func(_ context.Context, em string) (*models.UserWithPassword, error) {
		return &models.UserWithPassword{User: models.User{ID: 7, Email: em}}, nil
	}
	e.sessions.RotateFn = func(context.Context, string, string) (*repositories.RefreshClaim, error) {
		return nil, repositories.ErrRefreshUnknown
	}
	adopted := 0
	e.sessions.AdoptLegacyFn = func(_ context.Context, uid int64, legacy, _ string) (string, error) {
		adopted++
		if adopted > 1 {
			return "", repositories.ErrRefreshReused
		}
		return "legacy-sid", nil
	}
	legacy, err := token.IssueRefreshToken(authSecret, "ana@example.com")
	require.NoError(t, err)

	pair, err := e.svc.Refresh(context.Background(), legacy)
	require.NoError(t, err)
	assert.NotEqual(t, legacy, pair.RefreshToken)
	_, err = e.svc.Refresh(context.Background(), legacy)
	assert.ErrorIs(t, err, services.ErrInvalidRefresh, "el JWT antiguo solo se canjea una vez")
}

func TestAuth_Refresh_LegacyDisabledOrAccessTokenRejected(t *testing.T) {
	e := newAuthEnv(t, false)
	e.sessions.RotateFn = func(context.Context, string, string) (*repositories.RefreshClaim, error) {
		return nil, repositories.ErrRefreshUnknown
	}
	legacy, _ := token.IssueRefreshToken(authSecret, "ana@example.com")
	_, err := e.svc.Refresh(context.Background(), legacy)
	assert.ErrorIs(t, err, services.ErrInvalidRefresh)

	e2 := newAuthEnv(t, true)
	e2.sessions.RotateFn = e.sessions.RotateFn
	access, _ := token.IssueAccessToken(authSecret, "ana@example.com")
	_, err = e2.svc.Refresh(context.Background(), access)
	assert.ErrorIs(t, err, services.ErrInvalidRefresh, "un access token no sirve como refresh")
}

// --- Contrasenas ------------------------------------------------------------

func TestAuth_ForgotPassword_NeutralAndHashedToken(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 3, "ana@example.com", "x")

	require.NoError(t, e.svc.ForgotPassword(context.Background(), "nadie@example.com"))
	_, got := e.mail.Next(150 * time.Millisecond)
	assert.False(t, got, "no se envia nada si la cuenta no existe")

	require.NoError(t, e.svc.ForgotPassword(context.Background(), " ANA@example.com "))
	msg, got := e.mail.Next(2 * time.Second)
	require.True(t, got)
	assert.Equal(t, "ana@example.com", msg.To)
	m := regexp.MustCompile(`restablecer-contrasena\?token=([A-Za-z0-9_-]+)`).FindStringSubmatch(msg.Body)
	require.Len(t, m, 2)
	assert.Equal(t, token.HashOpaque(m[1]), e.tokens.Created[repositories.PurposePasswordReset],
		"en BD solo se guarda el hash del token")
	assert.NotEqual(t, m[1], e.tokens.Created[repositories.PurposePasswordReset])
}

func TestAuth_ResetPassword_SetsPasswordAndRevokesSessions(t *testing.T) {
	e := newAuthEnv(t, true)
	var setHash string
	e.users.UpdatePasswordHashFn = func(_ context.Context, id int64, h string) error { setHash = h; return nil }
	verified := false
	e.users.MarkEmailVerifiedFn = func(context.Context, int64) error { verified = true; return nil }
	e.tokens.ConsumeFn = func(_ context.Context, purpose, hash string) (int64, error) {
		assert.Equal(t, repositories.PurposePasswordReset, purpose)
		assert.Equal(t, token.HashOpaque("tok"), hash)
		return 5, nil
	}
	require.NoError(t, e.svc.ResetPassword(context.Background(), "tok", "nueva-clave-segura"))
	assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(setHash), []byte("nueva-clave-segura")))
	assert.Equal(t, []string{"password_reset"}, e.sessions.RevokedAllReason)
	assert.True(t, verified)
}

func TestAuth_ResetPassword_InvalidTokenAndShortPassword(t *testing.T) {
	e := newAuthEnv(t, true)
	err := e.svc.ResetPassword(context.Background(), "tok", "nueva-clave-segura")
	assert.ErrorIs(t, err, services.ErrInvalidUserToken)
	err = e.svc.ResetPassword(context.Background(), "tok", "corta")
	assert.Error(t, err)
	assert.Empty(t, e.sessions.RevokedAllReason)
}

func TestAuth_ChangePassword_RevokesAllAndIssuesNewSession(t *testing.T) {
	e := newAuthEnv(t, true)
	e.withUser(t, 4, "ana@example.com", "actual-clave-1")
	e.users.UpdatePasswordHashFn = func(context.Context, int64, string) error { return nil }

	pair, err := e.svc.ChangePassword(context.Background(), 4, models.ChangePasswordRequest{
		CurrentPassword: "actual-clave-1", NewPassword: "otra-clave-nueva"})
	require.NoError(t, err)
	assert.NotEmpty(t, pair.RefreshToken)
	assert.Equal(t, []string{"password_changed"}, e.sessions.RevokedAllReason)

	_, err = e.svc.ChangePassword(context.Background(), 4, models.ChangePasswordRequest{
		CurrentPassword: "equivocada", NewPassword: "otra-clave-nueva"})
	assert.ErrorIs(t, err, services.ErrInvalidCredentials)

	_, err = e.svc.ChangePassword(context.Background(), 4, models.ChangePasswordRequest{
		CurrentPassword: "actual-clave-1", NewPassword: "corta"})
	assert.Error(t, err, "minimo 10 caracteres al cambiar")
}

func TestAuth_VerifyEmail(t *testing.T) {
	e := newAuthEnv(t, true)
	marked := int64(0)
	e.users.MarkEmailVerifiedFn = func(_ context.Context, id int64) error { marked = id; return nil }
	e.tokens.ConsumeFn = func(context.Context, string, string) (int64, error) { return 9, nil }
	require.NoError(t, e.svc.VerifyEmail(context.Background(), "t"))
	assert.Equal(t, int64(9), marked)

	e.tokens.ConsumeFn = func(context.Context, string, string) (int64, error) {
		return 0, repositories.ErrUserTokenInvalid
	}
	assert.ErrorIs(t, e.svc.VerifyEmail(context.Background(), "t"), services.ErrInvalidUserToken)
}

// --- Signup neutro ----------------------------------------------------------

func TestAuth_Signup_SameOutcomeForExistingAndNewEmail(t *testing.T) {
	e := newAuthEnv(t, true)
	e.users.FindByEmailFn = func(context.Context, string) (*models.UserWithPassword, error) { return nil, pgx.ErrNoRows }
	var createdName string
	e.users.CreateFn = func(_ context.Context, req models.CreateUserRequest, _ string) (*models.User, error) {
		createdName = req.Username
		return &models.User{ID: 1, Email: req.Email, Username: req.Username}, nil
	}
	require.NoError(t, e.svc.Signup(context.Background(), models.SignupRequest{Email: "nuevo@example.com", Password: "clave-larga-1", AgeConfirmed: true, AcceptTerms: true, TermsVersion: "v1"}))
	msg, ok := e.mail.Next(2 * time.Second)
	require.True(t, ok)
	assert.Contains(t, msg.Body, "verificar-email?token=")
	assert.Regexp(t, `^usuario-`, createdName)

	e.users.FindByEmailFn = func(context.Context, string) (*models.UserWithPassword, error) {
		return &models.UserWithPassword{}, nil
	}
	require.NoError(t, e.svc.Signup(context.Background(), models.SignupRequest{Email: "ya@example.com", Password: "clave-larga-1", AgeConfirmed: true, AcceptTerms: true, TermsVersion: "v1"}),
		"un email existente NO produce un error distinto")
	msg, ok = e.mail.Next(2 * time.Second)
	require.True(t, ok)
	assert.Contains(t, msg.Subject, "Intento de registro")
}

func TestAuth_Signup_ShortPassword(t *testing.T) {
	e := newAuthEnv(t, true)
	err := e.svc.Signup(context.Background(), models.SignupRequest{Email: "a@b.com", Password: "corta", AgeConfirmed: true, AcceptTerms: true})
	assert.Error(t, err)
}

func TestAuth_Signup_RequiresAgeAndTerms(t *testing.T) {
	e := newAuthEnv(t, true)
	for _, req := range []models.SignupRequest{
		{Email: "a@b.com", Password: "clave-larga-1", AcceptTerms: true},
		{Email: "a@b.com", Password: "clave-larga-1", AgeConfirmed: true},
	} {
		err := e.svc.Signup(context.Background(), req)
		assert.Error(t, err, "sin declaracion de edad o aceptacion no se crea la cuenta")
	}
	assert.Empty(t, e.users.SignupConsents)
}

func TestAuth_Signup_StoresTermsVersion(t *testing.T) {
	e := newAuthEnv(t, true)
	e.users.FindByEmailFn = func(context.Context, string) (*models.UserWithPassword, error) { return nil, pgx.ErrNoRows }
	e.users.CreateFn = func(_ context.Context, req models.CreateUserRequest, _ string) (*models.User, error) {
		return &models.User{ID: 1, Email: req.Email}, nil
	}
	require.NoError(t, e.svc.Signup(context.Background(), models.SignupRequest{
		Email: "n@example.com", Password: "clave-larga-1", AgeConfirmed: true, AcceptTerms: true, TermsVersion: "2026-12-borrador"}))
	assert.Equal(t, []string{"2026-12-borrador"}, e.users.SignupConsents)
}
