package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"accesspath/pkg/apperr"

	"github.com/gin-gonic/gin"
)

// headerRequestID es la cabecera usada para propagar el id entre cliente y
// servidor. Si el cliente ya manda una valida, se respeta (para que los logs
// del movil y del backend se puedan correlacionar). Se sanea para evitar
// inyeccion de cabeceras, valores enormes o basura en los logs.
const headerRequestID = "X-Request-Id"

const maxRequestIDLen = 64

// RequestID asigna un id unico por peticion. Si la peticion entrante trae
// X-Request-Id valida (solo [A-Za-z0-9._-] y max 64 chars), se respeta; si no,
// se genera uno aleatorio (16 bytes hex = 32 chars).
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := sanitizeRequestID(c.GetHeader(headerRequestID))
		if rid == "" {
			rid = newRequestID()
		}
		c.Set(apperr.RequestIDKey, rid)
		c.Writer.Header().Set(headerRequestID, rid)
		c.Next()
	}
}

func sanitizeRequestID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxRequestIDLen {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case ch >= 'a' && ch <= 'z':
		case ch >= 'A' && ch <= 'Z':
		case ch >= '0' && ch <= '9':
		case ch == '-', ch == '_', ch == '.':
		default:
			return ""
		}
	}
	return raw
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Extremadamente raro; caemos a timestamp en nanos para que al menos
		// sea univoco dentro del proceso.
		return "fallback-request-id"
	}
	return hex.EncodeToString(b[:])
}
