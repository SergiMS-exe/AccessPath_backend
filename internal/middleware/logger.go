package middleware

import (
	"log/slog"
	"net"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
)

// Logger emite una linea estructurada por peticion con method, path, status,
// latencia y request id (si el middleware RequestID() se registro antes). El
// nivel sigue el codigo HTTP: 5xx=ERROR, 4xx=WARN, resto=INFO.
//
// Importante: NO loguea headers ni body (Authorization, payloads, etc).
// Privacidad: no se registra el query string (coordenadas, busquedas, tokens) y
// la IP se reduce (ver ReduceIP). Retencion: docs/RETENCION_LOGS.md.
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		c.Next()

		latency := time.Since(start)
		status := c.Writer.Status()

		slog.LogAttrs(c.Request.Context(), levelForStatus(status), "http_request",
			slog.String("method", c.Request.Method),
			slog.String("path", sanitizePath(c.Request.URL)),
			slog.Int("status", status),
			slog.Int64("latency_ms", latency.Milliseconds()),
			slog.String("client_net", ReduceIP(c.ClientIP())),
			slog.String("request_id", c.GetString("request_id")),
		)
	}
}

func levelForStatus(status int) slog.Level {
	if status >= 500 {
		return slog.LevelError
	}
	if status >= 400 {
		return slog.LevelWarn
	}
	return slog.LevelInfo
}

// sanitizePath devuelve SOLO la ruta: el query string se descarta por completo
// porque puede llevar coordenadas (lat, lng), textos de busqueda o tokens.
func sanitizePath(u *url.URL) string {
	return u.Path
}

// ReduceIP trunca la IP para el log: IPv4 a /24 (ultimo octeto a 0) e IPv6 a
// /48. Sirve para diagnostico de red sin identificar a una persona concreta.
func ReduceIP(raw string) string {
	ip := net.ParseIP(raw)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.Mask(net.CIDRMask(24, 32)).String()
	}
	return ip.Mask(net.CIDRMask(48, 128)).String()
}
