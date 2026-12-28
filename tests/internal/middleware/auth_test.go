package middleware_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"accesspath/internal/middleware"
	"accesspath/pkg/response"
	"accesspath/pkg/token"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	gin.SetMode(gin.TestMode)
}

const testSecret = "test-secret-32-chars-long-1234567890"
const testEmail = "ana@example.com"

func signWithSecret(t *testing.T, secret, email string, exp time.Time, withType string) string {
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

func resolverFor(email string, userID int64) middleware.EmailResolver {
	return func(_ context.Context, got string) (int64, error) {
		if got != email {
			return 0, errors.New("not found")
		}
		return userID, nil
	}
}

func newAuthRouter() *gin.Engine {
	r := gin.New()
	r.GET("/protected", middleware.Auth(testSecret, resolverFor(testEmail, 42)), func(c *gin.Context) {
		uid, ok := middleware.UserID(c)
		if !ok {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.Header("X-Test-UserID", strconv.FormatInt(uid, 10))
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func TestAuth_NoHeaderReturns401(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Header().Get("X-Test-UserID"))
}

func TestAuth_EmptyHeaderReturns401(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "")

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_NonBearerSchemeReturns401(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_BearerWithoutTokenReturns401(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer ")

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_TamperedTokenReturns401(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer not.a.valid.jwt")

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_TamperedEncryptedTokenReturns401(t *testing.T) {
	raw := signWithSecret(t, testSecret, testEmail, time.Now().Add(time.Hour), "")
	tampered := raw[:len(raw)-2] + "AA"
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+tampered)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_AlgNoneReturns401(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString(
		[]byte(`{"email":"ana@example.com","exp":9999999999}`),
	)
	noneToken := header + "." + payload + "."

	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+noneToken)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"tokens con alg=none deben rechazarse (algoritmo confusion attack)")
}

func TestAuth_TokenSignedWithDifferentSecretReturns401(t *testing.T) {
	wrongSecretToken := signWithSecret(t, "OTHER-SECRET-32-CHARS-LONG-XYZXY", testEmail, time.Now().Add(time.Hour), "")

	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+wrongSecretToken)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"token cifrado/firmado con otro secreto debe rechazarse")
}

func TestAuth_ExpiredTokenReturns401(t *testing.T) {
	expired := signWithSecret(t, testSecret, testEmail, time.Now().Add(-time.Hour), "")

	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+expired)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"token expirado debe rechazarse")
}

func TestAuth_RefreshTokenReturns401(t *testing.T) {
	refreshToken := signWithSecret(t, testSecret, testEmail, time.Now().Add(time.Hour), "refresh")

	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+refreshToken)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"refresh tokens no pueden pasar por rutas protegidas (solo /auth/refresh)")
}

func TestAuth_ValidTokenInjectsUserIDFromEmail(t *testing.T) {
	gotEmail := ""
	r := gin.New()
	r.GET("/protected", middleware.Auth(testSecret, func(_ context.Context, email string) (int64, error) {
		gotEmail = email
		return 42, nil
	}), func(c *gin.Context) {
		uid, ok := middleware.UserID(c)
		if !ok {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.Header("X-Test-UserID", strconv.FormatInt(uid, 10))
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	tok := signWithSecret(t, testSecret, testEmail, time.Now().Add(time.Hour), "")
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+tok)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "42", w.Header().Get("X-Test-UserID"))
	assert.Equal(t, testEmail, gotEmail)
}

func TestAuth_TokenOnlyCarriesEncryptedEmail(t *testing.T) {
	access, err := token.IssueAccessToken(testSecret, testEmail)
	require.NoError(t, err)
	assert.NotContains(t, access, ".")
	assert.NotContains(t, access, "ana@example.com")
	claims, err := token.ParseToken(testSecret, access)
	require.NoError(t, err)
	assert.Equal(t, testEmail, claims[token.ClaimEmail])
	assert.NotContains(t, claims, "user_id")
}

func TestAuth_UnknownEmailResolverReturns401(t *testing.T) {
	tok := signWithSecret(t, testSecret, "otro@example.com", time.Now().Add(time.Hour), "")
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+tok)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestAuth_ResponseEnvelopeOnFailure(t *testing.T) {
	r := newAuthRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)

	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	var env response.Envelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.NotEmpty(t, env.Error)
}

func TestUserID_ExtractsFromFloat64(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("user_id", float64(42))

	uid, ok := middleware.UserID(c)
	assert.True(t, ok)
	assert.Equal(t, int64(42), uid)
}

func TestUserID_AcceptsInt64(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("user_id", int64(42))

	uid, ok := middleware.UserID(c)
	assert.True(t, ok)
	assert.Equal(t, int64(42), uid)
}

func TestUserID_AcceptsInt(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("user_id", 42)

	uid, ok := middleware.UserID(c)
	assert.True(t, ok)
	assert.Equal(t, int64(42), uid)
}

func TestUserID_MissingReturnsFalse(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	uid, ok := middleware.UserID(c)
	assert.False(t, ok)
	assert.Equal(t, int64(0), uid)
}

func TestUserID_WrongTypeReturnsFalse(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("user_id", "not a number")

	uid, ok := middleware.UserID(c)
	assert.False(t, ok)
	assert.Equal(t, int64(0), uid)
}

func TestAuthWithSessions_RevokedSessionRejected(t *testing.T) {
	secret := "test-secret-for-session-middleware-32chars"
	tok, err := token.IssueSessionAccessToken(secret, "ana@example.com", "sess-1")
	require.NoError(t, err)
	legacy, err := token.IssueAccessToken(secret, "ana@example.com")
	require.NoError(t, err)

	active := true
	r := gin.New()
	r.GET("/me", middleware.AuthWithSessions(secret,
		func(context.Context, string) (int64, error) { return 1, nil },
		func(_ context.Context, sid string) (bool, error) { return active && sid == "sess-1", nil }),
		func(c *gin.Context) { c.Status(http.StatusOK) })

	do := func(tk string) int {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.Header.Set("Authorization", "Bearer "+tk)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	assert.Equal(t, http.StatusOK, do(tok))
	assert.Equal(t, http.StatusOK, do(legacy), "tokens anteriores sin sid siguen valiendo hasta caducar")
	active = false
	assert.Equal(t, http.StatusUnauthorized, do(tok), "sesion revocada => 401 aunque el token no haya caducado")
}
