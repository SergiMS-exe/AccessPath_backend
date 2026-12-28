package middleware_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"accesspath/internal/middleware"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestReduceIP(t *testing.T) {
	assert.Equal(t, "203.0.113.0", middleware.ReduceIP("203.0.113.77"))
	assert.Equal(t, "2001:db8:abcd::", middleware.ReduceIP("2001:db8:abcd:1234:5678::1"))
	assert.Equal(t, "", middleware.ReduceIP("no-es-ip"))
}

func TestLogger_NeverLogsCoordinatesSearchTextOrFullIP(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	r := gin.New()
	r.Use(middleware.Logger())
	r.GET("/api/v1/places/nearby", func(c *gin.Context) { c.Status(200) })
	req := httptest.NewRequest(http.MethodGet, "/api/v1/places/nearby?lat=43.36&lng=-5.84&q=hospital+cardiologia", nil)
	req.RemoteAddr = "203.0.113.77:5555"
	r.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	assert.Contains(t, out, "/api/v1/places/nearby")
	for _, leaked := range []string{"43.36", "-5.84", "lat=", "lng=", "hospital", "cardiologia", "203.0.113.77"} {
		assert.NotContains(t, out, leaked)
	}
	assert.Contains(t, out, "203.0.113.0")
}

func TestRequireModerator_ChecksRoleOnServer(t *testing.T) {
	role := map[int64]bool{1: true}
	r := gin.New()
	r.GET("/m", func(c *gin.Context) {
		if id := c.Query("u"); id == "1" {
			c.Set("user_id", int64(1))
		} else if id == "2" {
			c.Set("user_id", int64(2))
		}
	}, middleware.RequireModerator(func(_ context.Context, uid int64) (bool, error) { return role[uid], nil }),
		func(c *gin.Context) { c.Status(200) })
	code := func(q string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/m"+q, nil))
		return w.Code
	}
	assert.Equal(t, 200, code("?u=1"))
	assert.Equal(t, 404, code("?u=2"), "un usuario normal no ve el panel")
	assert.Equal(t, 401, code(""))
}
