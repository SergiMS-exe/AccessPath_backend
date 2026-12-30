package middleware

import (
	"context"
	"strings"

	"accesspath/pkg/apperr"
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
	return AuthWithSessions(jwtSecret, resolve, nil)
}

// SessionValidator indica si la sesion de servidor sigue activa (no revocada
// ni caducada). Los access tokens emitidos antes de existir las sesiones no
// llevan sid y se aceptan hasta que caducan (1 h).
type SessionValidator func(ctx context.Context, sessionID string) (bool, error)

// AuthWithSessions es Auth con comprobacion de sesion revocada.
func AuthWithSessions(jwtSecret string, resolve EmailResolver, validate SessionValidator) gin.HandlerFunc {
	return func(c *gin.Context) {
		email, userID, ok := authenticateBearer(c, jwtSecret, resolve, validate)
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

// OptionalAuth identifica al usuario si hay un Bearer valido, pero nunca
// rechaza la peticion: pensado para rutas publicas que muestran mas datos a su
// propietario (p. ej. un lugar pendiente a su autor).
func OptionalAuth(jwtSecret string, resolve EmailResolver, validate SessionValidator) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		parts := strings.Split(h, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			c.Next()
			return
		}
		claims, err := token.ParseToken(jwtSecret, parts[1])
		if err != nil {
			c.Next()
			return
		}
		if tt, _ := claims[token.ClaimType].(string); tt == token.TypeRefresh {
			c.Next()
			return
		}
		if sid, _ := claims[token.ClaimSession].(string); sid != "" && validate != nil {
			if ok, err := validate(c.Request.Context(), sid); err != nil || !ok {
				c.Next()
				return
			}
		}
		email, _ := claims[token.ClaimEmail].(string)
		if resolve != nil && email != "" {
			if uid, err := resolve(c.Request.Context(), strings.ToLower(strings.TrimSpace(email))); err == nil && uid > 0 {
				c.Set("user_id", uid)
				c.Set("email", strings.ToLower(strings.TrimSpace(email)))
			}
		}
		c.Next()
	}
}

// authenticateBearer valida la cabecera Authorization y devuelve el email (y
// el user_id si hay resolver). En caso de fallo emite la respuesta 401 con un
// unico punto de salida reutilizable.
func authenticateBearer(c *gin.Context, jwtSecret string, resolve EmailResolver, validate SessionValidator) (string, int64, bool) {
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

	if sid, _ := claims[token.ClaimSession].(string); sid != "" && validate != nil {
		active, err := validate(c.Request.Context(), sid)
		if rejectIfTimeout(c, err) {
			return "", 0, false
		}
		if err != nil || !active {
			rejectAuth(c, "sesión no válida")
			return "", 0, false
		}
	}

	var userID int64
	if resolve != nil {
		resolved, err := resolve(c.Request.Context(), email)
		if rejectIfTimeout(c, err) {
			return "", 0, false
		}
		if err != nil || resolved <= 0 {
			rejectAuth(c, "token inválido")
			return "", 0, false
		}
		userID = resolved
	}
	return email, userID, true
}

// rejectIfTimeout responde 503 si no dio tiempo a comprobar la sesion. Un 401
// haria que la app cerrara una sesion que sigue siendo valida.
func rejectIfTimeout(c *gin.Context, err error) bool {
	if err == nil || !apperr.IsTimeout(err) {
		return false
	}
	apperr.RespondInternal(c, apperr.Overloaded("auth.session", err))
	return true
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

// ModeratorCheck indica si el usuario tiene rol de moderador (consulta BD).
type ModeratorCheck func(ctx context.Context, userID int64) (bool, error)

// RequireModerator exige el rol de moderador, comprobado en servidor en cada
// peticion (el rol nunca viaja en el token). Debe ir detras de Auth.
func RequireModerator(check ModeratorCheck) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, ok := UserID(c)
		if !ok || uid <= 0 {
			response.Unauthorized(c, "token requerido")
			c.Abort()
			return
		}
		is, err := check(c.Request.Context(), uid)
		if err != nil || !is {
			// 404 para no revelar que existe el panel.
			c.AbortWithStatus(404)
			return
		}
		c.Next()
	}
}
