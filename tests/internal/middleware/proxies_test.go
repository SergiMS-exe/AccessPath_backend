package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/middleware"
	"accesspath/pkg/ratelimit"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func limitedEngine(t *testing.T, proxies []string, limit int) *gin.Engine {
	t.Helper()
	r := gin.New()
	require.NoError(t, middleware.ConfigureProxies(r, proxies))
	store := ratelimit.NewMemoryStore()
	r.GET("/x", middleware.RateLimitStore(store, middleware.KeyByIP, limit, time.Minute),
		func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	return r
}

func hit(r *gin.Engine, remote, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.RemoteAddr = remote + ":4000"
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestProxies_TrustedProxyCountsClientsSeparately(t *testing.T) {
	r := limitedEngine(t, []string{"10.0.0.0/8"}, 2)

	// Dos clientes distintos tras el mismo proxy de confianza.
	for i := 0; i < 2; i++ {
		assert.Equal(t, http.StatusOK, hit(r, "10.0.0.5", "203.0.113.1").Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, hit(r, "10.0.0.5", "203.0.113.1").Code, "el cliente A agota su cupo")
	w := hit(r, "10.0.0.5", "203.0.113.2")
	assert.Equal(t, http.StatusOK, w.Code, "el cliente B tiene su propio contador")
	assert.Equal(t, "203.0.113.2", w.Body.String())
}

func TestProxies_UntrustedOriginXFFIgnored(t *testing.T) {
	r := limitedEngine(t, []string{"10.0.0.0/8"}, 2)
	// Origen NO confiable que falsea X-Forwarded-For para esquivar el limite.
	for i := 0; i < 2; i++ {
		w := hit(r, "198.51.100.9", "1.1.1."+string(rune('1'+i)))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "198.51.100.9", w.Body.String(), "se usa la IP de la conexion")
	}
	assert.Equal(t, http.StatusTooManyRequests, hit(r, "198.51.100.9", "9.9.9.9").Code)
}

func TestProxies_EmptyListTrustsNobody(t *testing.T) {
	r := limitedEngine(t, nil, 1)
	assert.Equal(t, "10.0.0.5", hit(r, "10.0.0.5", "203.0.113.1").Body.String())
}

func TestProxies_RejectsTrustEveryone(t *testing.T) {
	for _, bad := range []string{"0.0.0.0/0", "::/0", "no-es-ip"} {
		r := gin.New()
		assert.Error(t, middleware.ConfigureProxies(r, []string{bad}), bad)
	}
	_, err := config.ValidateTrustedProxies([]string{"10.0.0.0/8", "192.168.1.1", "fd00::/8"})
	assert.NoError(t, err)
}

func TestRateLimitStrict_EnforcesWithoutRedis(t *testing.T) {
	r := gin.New()
	store := ratelimit.NewFallbackStore(ratelimit.NewRedisStore(nil)) // Redis caido
	r.GET("/x", middleware.RateLimitStrict(store, middleware.KeyByIP, 2, time.Minute),
		func(c *gin.Context) { c.Status(http.StatusOK) })
	codes := []int{}
	for i := 0; i < 4; i++ {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "192.0.2.1:1"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		codes = append(codes, w.Code)
	}
	assert.Equal(t, []int{200, 200, 429, 429}, codes, "con Redis caido el limite de autenticacion sigue activo")
}
