package handlers

import (
	"accesspath/internal/middleware"
	"accesspath/pkg/apperr"

	"github.com/gin-gonic/gin"
)

// RequireUserID obtiene el user_id inyectado por middleware.Auth y, si no
// existe, emite la respuesta 401 de forma centralizada. Los handlers solo
// hacen:
//
//	userID, ok := RequireUserID(c, "recurso.accion")
//	if !ok { return }
func RequireUserID(c *gin.Context, op string) (int64, bool) {
	userID, ok := middleware.UserID(c)
	if !ok || userID <= 0 {
		Respond(c, apperr.Unauthorized(op, "token requerido"))
		return 0, false
	}
	return userID, true
}

// RequireUserIDMatch exige que el id de la ruta coincida con el usuario del
// token; si no, responde 403 con el mensaje dado.
func RequireUserIDMatch(c *gin.Context, op string, expected int64, forbiddenMsg string) (int64, bool) {
	userID, ok := RequireUserID(c, op)
	if !ok {
		return 0, false
	}
	if userID != expected {
		Respond(c, apperr.Forbidden(op, forbiddenMsg))
		return 0, false
	}
	return userID, true
}
