package middleware_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"accesspath/internal/handlers"
	"accesspath/internal/middleware"
	"accesspath/pkg/token"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConcurrencyLimit_RejectsWithRetryAfterAndRecovers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	release := make(chan struct{})
	var running atomic.Int32
	r.GET("/search", middleware.ConcurrencyLimit(2, 20*time.Millisecond), func(c *gin.Context) {
		running.Add(1)
		<-release
		c.Status(http.StatusOK)
	})
	r.GET("/other", func(c *gin.Context) { c.Status(http.StatusOK) })
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { assert.Equal(t, http.StatusOK, get("/search").Code) })
	}
	require.Eventually(t, func() bool { return running.Load() == 2 }, time.Second, time.Millisecond)

	full := get("/search")
	assert.Equal(t, http.StatusServiceUnavailable, full.Code)
	assert.NotEmpty(t, full.Header().Get("Retry-After"))
	assert.Equal(t, http.StatusOK, get("/other").Code, "el resto de rutas no se ve afectado")

	close(release)
	wg.Wait()
	assert.Equal(t, http.StatusOK, get("/search").Code, "los huecos se liberan")
}

func TestRequestTimeout_Answers503AndRestoresContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var outer error
	r.GET("/slow", func(c *gin.Context) {
		c.Next()
		outer = c.Request.Context().Err()
	}, middleware.RequestTimeout(10*time.Millisecond), func(c *gin.Context) {
		<-c.Request.Context().Done()
		handlers.Respond(c, c.Request.Context().Err())
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/slow", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.NoError(t, outer, "la cache exterior necesita un contexto vivo")
}

// Una subida mas lenta que ReadTimeout solo llega entera si la ruta amplia sus
// plazos.
func TestExtendDeadlines_AllowsSlowUploads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	read := func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusOK)
	}
	r.PUT("/short", read)
	r.PUT("/upload", middleware.ExtendDeadlines(5*time.Second), read)
	srv := httptest.NewUnstartedServer(r)
	srv.Config.ReadTimeout = 150 * time.Millisecond
	srv.Config.WriteTimeout = 150 * time.Millisecond
	srv.Start()
	defer srv.Close()

	send := func(path string) string {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck
		_, _ = io.WriteString(conn, "PUT "+path+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\nContent-Length: 2\r\n\r\na")
		time.Sleep(400 * time.Millisecond)
		_, _ = io.WriteString(conn, "b")
		out, _ := io.ReadAll(conn)
		return string(out)
	}
	assert.NotContains(t, send("/short"), "200 OK")
	assert.Contains(t, send("/upload"), "200 OK")
}

func TestAuth_TimeoutIsNotAnInvalidSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const secret = "secreto-de-prueba-0123456789abcdef" //nolint:gosec // solo prueba
	tok, err := token.IssueSessionAccessToken(secret, "a@example.com", "sid")
	require.NoError(t, err)
	for want, cause := range map[int]error{
		http.StatusServiceUnavailable: context.DeadlineExceeded,
		http.StatusUnauthorized:       errors.New("sesion desconocida"),
	} {
		r := gin.New()
		r.GET("/me", middleware.AuthWithSessions(secret, nil, func(context.Context, string) (bool, error) {
			return false, cause
		}), func(c *gin.Context) { c.Status(http.StatusOK) })
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, want, w.Code)
	}
}
