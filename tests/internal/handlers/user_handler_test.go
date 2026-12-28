package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"accesspath/internal/handlers"
	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/token"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"accesspath/tests/internal/fakes"
)

const testJWTSecret = "test-secret-for-handler-tests-32+chars"

func userDo(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// --- Register (heredado) --------------------------------------------------

func newAuthRouter(auth *fakes.SvcAuth, svc *fakes.SvcUser) (*gin.Engine, *handlers.UserHandler) {
	h := handlers.NewUserHandler(svc, auth)
	return gin.New(), h
}

func TestUserHandler_Register_InvalidJSONReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/register", h.Register)
	assert.Equal(t, http.StatusBadRequest, userDo(r, http.MethodPost, "/auth/register", `{`).Code)
}

func TestUserHandler_Register_ShortPasswordReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/register", h.Register)
	// 9 caracteres: por debajo del minimo de 10.
	w := userDo(r, http.MethodPost, "/auth/register", `{"email":"a@b.com","password":"123456789"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUserHandler_Register_EmailTakenReturns400(t *testing.T) {
	auth := &fakes.SvcAuth{LegacyRegisterFn: func(context.Context, models.CreateUserRequest) (*models.LoginResponse, error) {
		return nil, services.ErrEmailAlreadyUsed
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/register", h.Register)
	w := userDo(r, http.MethodPost, "/auth/register", `{"email":"juan@example.com","password":"abcdefghij"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUserHandler_Register_HappyPathReturns201WithTokens(t *testing.T) {
	auth := &fakes.SvcAuth{LegacyRegisterFn: func(_ context.Context, req models.CreateUserRequest) (*models.LoginResponse, error) {
		return &models.LoginResponse{Token: "a", RefreshToken: "r", User: models.User{ID: 7, Email: req.Email}}, nil
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/register", h.Register)
	w := userDo(r, http.MethodPost, "/auth/register", `{"email":"juan@example.com","password":"abcdefghij"}`)
	assert.Equal(t, http.StatusCreated, w.Code)
	assert.Contains(t, w.Body.String(), `"refresh_token":"r"`)
}

// --- Signup (neutro) ------------------------------------------------------

func TestUserHandler_Signup_NeutralResponseRegardlessOfService(t *testing.T) {
	auth := &fakes.SvcAuth{SignupFn: func(context.Context, models.SignupRequest) error { return nil }}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/signup", h.Signup)
	w := userDo(r, http.MethodPost, "/auth/signup", `{"email":"a@b.com","password":"abcdefghij"}`)
	assert.Equal(t, http.StatusAccepted, w.Code)
	assert.NotContains(t, w.Body.String(), "token")
}

func TestUserHandler_Signup_ShortPasswordReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/signup", h.Signup)
	w := userDo(r, http.MethodPost, "/auth/signup", `{"email":"a@b.com","password":"corta"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// --- Login ----------------------------------------------------------------

func TestUserHandler_Login_InvalidJSONReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/login", h.Login)
	assert.Equal(t, http.StatusBadRequest, userDo(r, http.MethodPost, "/auth/login", `{`).Code)
}

func TestUserHandler_Login_AcceptsShortLegacyPassword(t *testing.T) {
	auth := &fakes.SvcAuth{LoginFn: func(context.Context, models.LoginRequest, string) (*models.LoginResponse, error) {
		return &models.LoginResponse{Token: "a", RefreshToken: "r"}, nil
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/login", h.Login)
	// Cuentas antiguas con contrasena de 6 caracteres siguen pudiendo entrar.
	w := userDo(r, http.MethodPost, "/auth/login", `{"email":"a@b.com","password":"abcdef"}`)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestUserHandler_Login_BadCredentialsReturns401(t *testing.T) {
	auth := &fakes.SvcAuth{LoginFn: func(context.Context, models.LoginRequest, string) (*models.LoginResponse, error) {
		return nil, services.ErrInvalidCredentials
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/login", h.Login)
	w := userDo(r, http.MethodPost, "/auth/login", `{"email":"a@b.com","password":"abcdef"}`)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestUserHandler_Login_ThrottledReturns429(t *testing.T) {
	auth := &fakes.SvcAuth{LoginFn: func(context.Context, models.LoginRequest, string) (*models.LoginResponse, error) {
		return nil, services.ErrTooManyAttempts
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/login", h.Login)
	w := userDo(r, http.MethodPost, "/auth/login", `{"email":"a@b.com","password":"abcdef"}`)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
}

// --- Refresh / logout -----------------------------------------------------

func TestUserHandler_Refresh_MissingTokenReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/refresh", h.Refresh)
	assert.Equal(t, http.StatusBadRequest, userDo(r, http.MethodPost, "/auth/refresh", `{}`).Code)
}

func TestUserHandler_Refresh_InvalidReturns401(t *testing.T) {
	auth := &fakes.SvcAuth{RefreshFn: func(context.Context, string) (*models.TokenPair, error) {
		return nil, services.ErrInvalidRefresh
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/refresh", h.Refresh)
	w := userDo(r, http.MethodPost, "/auth/refresh", `{"refresh_token":"x"}`)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestUserHandler_Refresh_OKReturnsPair(t *testing.T) {
	auth := &fakes.SvcAuth{RefreshFn: func(_ context.Context, raw string) (*models.TokenPair, error) {
		assert.Equal(t, "old", raw)
		return &models.TokenPair{Token: "n", RefreshToken: "nr"}, nil
	}}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/refresh", h.Refresh)
	w := userDo(r, http.MethodPost, "/auth/refresh", `{"refresh_token":"old"}`)
	assert.Equal(t, http.StatusOK, w.Code)
	var body models.TokenPair
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "nr", body.RefreshToken)
}

func TestUserHandler_Logout_Returns204(t *testing.T) {
	called := ""
	auth := &fakes.SvcAuth{LogoutFn: func(_ context.Context, raw string) error { called = raw; return nil }}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/logout", h.Logout)
	w := userDo(r, http.MethodPost, "/auth/logout", `{"refresh_token":"tok"}`)
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, "tok", called)
}

func TestUserHandler_LogoutAll_RequiresUser(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/logout-all", h.LogoutAll)
	assert.Equal(t, http.StatusUnauthorized, userDo(r, http.MethodPost, "/auth/logout-all", "").Code)
}

// --- Contrasena / verificacion -------------------------------------------

func TestUserHandler_ForgotPassword_AlwaysNeutral202(t *testing.T) {
	for _, svcErr := range []error{nil, errors.New("boom")} {
		auth := &fakes.SvcAuth{ForgotFn: func(context.Context, string) error { return svcErr }}
		r, h := newAuthRouter(auth, &fakes.SvcUser{})
		r.POST("/auth/forgot-password", h.ForgotPassword)
		w := userDo(r, http.MethodPost, "/auth/forgot-password", `{"email":"x@y.com"}`)
		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Contains(t, w.Body.String(), "Si existe una cuenta")
	}
}

func TestUserHandler_ResetPassword_ShortPasswordReturns400(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/auth/reset-password", h.ResetPassword)
	w := userDo(r, http.MethodPost, "/auth/reset-password", `{"token":"t","new_password":"corta"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUserHandler_ResetPassword_InvalidTokenReturns400(t *testing.T) {
	auth := &fakes.SvcAuth{ResetFn: func(context.Context, string, string) error { return services.ErrInvalidUserToken }}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/reset-password", h.ResetPassword)
	w := userDo(r, http.MethodPost, "/auth/reset-password", `{"token":"t","new_password":"abcdefghij"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUserHandler_VerifyEmail_OK(t *testing.T) {
	auth := &fakes.SvcAuth{VerifyFn: func(context.Context, string) error { return nil }}
	r, h := newAuthRouter(auth, &fakes.SvcUser{})
	r.POST("/auth/verify-email", h.VerifyEmail)
	assert.Equal(t, http.StatusNoContent, userDo(r, http.MethodPost, "/auth/verify-email", `{"token":"t"}`).Code)
}

func TestUserHandler_ChangePassword_RequiresUserAndMinLength(t *testing.T) {
	r, h := newAuthRouter(&fakes.SvcAuth{}, &fakes.SvcUser{})
	r.POST("/me/password", h.ChangePassword)
	assert.Equal(t, http.StatusUnauthorized,
		userDo(r, http.MethodPost, "/me/password", `{"current_password":"a","new_password":"abcdefghij"}`).Code)

	r2 := gin.New()
	r2.POST("/me/password", func(c *gin.Context) { c.Set("user_id", int64(3)) }, h.ChangePassword)
	assert.Equal(t, http.StatusBadRequest,
		userDo(r2, http.MethodPost, "/me/password", `{"current_password":"a","new_password":"corta"}`).Code)
}

// --- GetProfile -----------------------------------------------------------

func profileRouter(h *handlers.UserHandler, uid int64) *gin.Engine {
	r := gin.New()
	r.GET("/users/:id", func(c *gin.Context) {
		if uid > 0 {
			c.Set("user_id", uid)
		}
	}, h.GetProfile)
	return r
}

func TestUserHandler_GetProfile_InvalidIDReturns400(t *testing.T) {
	h := handlers.NewUserHandler(&fakes.SvcUser{}, &fakes.SvcAuth{})
	w := userDo(profileRouter(h, 1), http.MethodGet, "/users/abc", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUserHandler_GetProfile_RequiresSession(t *testing.T) {
	h := handlers.NewUserHandler(&fakes.SvcUser{}, &fakes.SvcAuth{})
	w := userDo(profileRouter(h, 0), http.MethodGet, "/users/7", "")
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestUserHandler_GetProfile_OtherUsersAre404SoIdsCannotBeEnumerated(t *testing.T) {
	svc := &fakes.SvcUser{}
	svc.GetByIDFn = func(_ context.Context, id int64) (*models.User, error) {
		t.Fatal("no debe consultar a otro usuario")
		return nil, nil
	}
	h := handlers.NewUserHandler(svc, &fakes.SvcAuth{})
	w := userDo(profileRouter(h, 3), http.MethodGet, "/users/7", "")
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestUserHandler_GetProfile_SelfReturnsMinimalData(t *testing.T) {
	svc := &fakes.SvcUser{}
	svc.GetByIDFn = func(_ context.Context, id int64) (*models.User, error) {
		return &models.User{ID: id, Code: "uuid-interno", Username: "x", Email: "privado@example.com"}, nil
	}
	h := handlers.NewUserHandler(svc, &fakes.SvcAuth{})
	w := userDo(profileRouter(h, 7), http.MethodGet, "/users/7", "")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "privado@example.com")
	assert.NotContains(t, w.Body.String(), "uuid-interno")
	assert.NotContains(t, w.Body.String(), "updated_at")
}

// --- helpers --------------------------------------------------------------

func signTestToken(t *testing.T, secret, email string, exp time.Time, withType string) string {
	t.Helper()
	claims := jwt.MapClaims{
		token.ClaimEmail: email,
		"exp":            exp.Unix(),
	}
	if withType != "" {
		claims[token.ClaimType] = withType
	}
	signed, err := token.IssueToken(secret, claims)
	require.NoError(t, err)
	return signed
}
