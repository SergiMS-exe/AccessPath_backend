package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"accesspath/pkg/apperr"

	"github.com/gin-gonic/gin"
)

// RequestTimeout limita el tiempo total de una peticion, incluida la espera de
// una conexion libre del pool. Al vencer, los handlers responden 503.
func RequestTimeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if d <= 0 {
			c.Next()
			return
		}
		original := c.Request
		ctx, cancel := context.WithTimeout(original.Context(), d)
		defer cancel()
		c.Request = original.WithContext(ctx)
		c.Next()
		// Se restaura para que los middlewares exteriores (cache) no reciban un
		// contexto ya cancelado.
		c.Request = original
	}
}

// ConcurrencyLimit deja pasar como mucho n peticiones a la vez. Las demas
// esperan hasta wait y, si no queda sitio, reciben 503 con Retry-After. Evita
// que una ruta cara ocupe todas las conexiones a la base de datos.
func ConcurrencyLimit(n int, wait time.Duration) gin.HandlerFunc {
	if n < 1 {
		n = 1
	}
	slots := make(chan struct{}, n)
	return func(c *gin.Context) {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			c.Next()
		case <-timer.C:
			apperr.RespondInternal(c, apperr.Overloaded(opFromFullPath(c), nil))
		case <-c.Request.Context().Done():
			c.Abort()
		}
	}
}

// ExtendDeadlines amplia los plazos de lectura y escritura del servidor para
// una ruta que recibe cuerpos grandes por conexiones lentas. Debe ir despues de
// la autenticacion y del rate limit.
func ExtendDeadlines(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		rc := http.NewResponseController(c.Writer)
		deadline := time.Now().Add(d)
		if err := rc.SetReadDeadline(deadline); err != nil {
			slog.Debug("read_deadline_unsupported", slog.Any("err", err))
		}
		if err := rc.SetWriteDeadline(deadline); err != nil {
			slog.Debug("write_deadline_unsupported", slog.Any("err", err))
		}
		c.Next()
	}
}
