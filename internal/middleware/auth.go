package middleware

import (
	"context"
	"strings"

	"accesspath/pkg/response"
	"accesspath/pkg/token"

	"github.com/gin-gonic/gin"
)

// EmailResolver traduce el email del claim a un user_id. En produccion se
// conecta con el repositorio de usuarios; en tests se inyecta un fake.
type EmailResolver func(ctx context.Context, email string) (int64, error)

// Auth valida el token Bearer cifrado, extrae el email del claim y resuelve el
// user_id del usuario. El resolver es opcional para facilitar tests unitarios
// del propio middleware, pero las rutas reales siempre lo pasan.
func Auth(jwtSecret string, resolvers ...EmailResolver) gin.HandlerFunc {
	var resolve EmailResolver
	if len(resolvers) > 0 {
		resolve = resolvers[0]
	}
	return func(c *gin.Context) {
		email, userID, ok := authenticateBearer(c, jwtSecret, resolve)
		if !ok {
			return
		}
		c.Set("email", email)
		if userID > 0 {
			c.Set("user_id", userID)
		}
		c.Next()
	}
}

// authenticateBearer valida la cabecera Authorization y devuelve el email (y
// el user_id si hay resolver). En caso de fallo emite la respuesta 401 con un
// unico punto de salida reutilizable.
func authenticateBearer(c *gin.Context, jwtSecret string, resolve EmailResolver) (string, int64, bool) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		rejectAuth(c, "token requerido")
		return "", 0, false
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || parts[0] != "Bearer" || strings.TrimSpace(parts[1]) == "" {
		rejectAuth(c, "formato de token inválido")
		return "", 0, false
	}

	claims, err := token.ParseToken(jwtSecret, parts[1])
	if err != nil {
		rejectAuth(c, "token inválido")
		return "", 0, false
	}
	if tokenType, _ := claims[token.ClaimType].(string); tokenType == token.TypeRefresh {
		rejectAuth(c, "token invalido")
		return "", 0, false
	}

	email, _ := claims[token.ClaimEmail].(string)
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		rejectAuth(c, "token inválido")
		return "", 0, false
	}

	var userID int64
	if resolve != nil {
		resolved, err := resolve(c.Request.Context(), email)
		if err != nil || resolved <= 0 {
			rejectAuth(c, "token inválido")
			return "", 0, false
		}
		userID = resolved
	}
	return email, userID, true
}

func rejectAuth(c *gin.Context, msg string) {
	response.Unauthorized(c, msg)
	c.Abort()
}

// UserID extrae el user_id (int64) del contexto que fijo el middleware Auth.
// Los claims JWT llegan como float64 en MapClaims; esta funcion lo normaliza.
func UserID(c *gin.Context) (int64, bool) {
	raw, ok := c.Get("user_id")
	if !ok {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	}
	return 0, false
}

// Email extrae el email autenticado del contexto (si el middleware Auth lo
// fijo). Util para logs/auditoria sin volver a tocar el token.
func Email(c *gin.Context) (string, bool) {
	raw, ok := c.Get("email")
	if !ok {
		return "", false
	}
	email, ok := raw.(string)
	return email, ok && email != ""
}
