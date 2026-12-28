package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/response"

	"github.com/gin-gonic/gin"
)

type UserHandler struct {
	service services.UserService
	auth    services.AuthService
}

func NewUserHandler(service services.UserService, auth services.AuthService) *UserHandler {
	return &UserHandler{service: service, auth: auth}
}

// Register godoc
// @Summary      Alta heredada (deprecada)
// @Description  Mantiene el contrato antiguo (201 + tokens; 400 si el email existe) para apps ya instaladas. Se puede desactivar con LEGACY_REGISTER_ENABLED=false. Usar POST /auth/signup.
// @Tags         auth
// @Accept       json
// @Produce      json
// @Param        body  body      models.CreateUserRequest  true  "Email, contraseña (mínimo 10) y alias opcional"
// @Success      201   {object}  models.LoginResponse
// @Failure      400   {object}  map[string]string
// @Failure      429   {object}  map[string]string
// @Deprecated
// @Router       /auth/register [post]
func (h *UserHandler) Register(c *gin.Context) {
	var req models.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.register", "users.invalid_body", err.Error()))
		return
	}
	resp, err := h.auth.LegacyRegister(c.Request.Context(), req)
	if Respond(c, err) {
		return
	}
	c.JSON(http.StatusCreated, resp)
}

// Signup godoc
// @Summary      Alta con respuesta neutra
// @Description  Crea la cuenta (contraseña mínima de 10 caracteres) y responde siempre 202 con el mismo texto, exista o no el email. Después hay que iniciar sesión con POST /auth/login.
// @Tags         auth
// @Accept       json
// @Produce      json
// @Param        body  body      models.SignupRequest  true  "Datos de alta"
// @Success      202   {object}  models.MessageResponse
// @Failure      400   {object}  map[string]string
// @Failure      429   {object}  map[string]string
// @Router       /auth/signup [post]
func (h *UserHandler) Signup(c *gin.Context) {
	var req models.SignupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.signup", "users.invalid_body", err.Error()))
		return
	}
	if err := h.auth.Signup(c.Request.Context(), req); Respond(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, models.MessageResponse{
		Message: "Si los datos son válidos, tu cuenta está lista. Ya puedes iniciar sesión; te hemos enviado un correo de confirmación.",
	})
}

// Login godoc
// @Summary      Iniciar sesión
// @Description  Devuelve access token (1 h) y refresh token opaco (30 días, rotatorio). Limitado por IP y por cuenta (429 con Retry-After).
// @Tags         auth
// @Accept       json
// @Produce      json
// @Param        body  body      models.LoginRequest  true  "Credenciales"
// @Success      200   {object}  models.LoginResponse
// @Failure      401   {object}  map[string]string
// @Failure      429   {object}  map[string]string
// @Router       /auth/login [post]
func (h *UserHandler) Login(c *gin.Context) {
	var req models.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.login", "users.invalid_body", err.Error()))
		return
	}
	resp, err := h.auth.Login(c.Request.Context(), req, c.ClientIP())
	if errors.Is(err, services.ErrTooManyAttempts) {
		c.Header("Retry-After", "900")
	}
	if Respond(c, err) {
		return
	}
	c.JSON(http.StatusOK, resp)
}

// Refresh godoc
// @Summary      Renovar sesión
// @Description  Canjea el refresh token por un par nuevo (rotación). Reutilizar un token ya rotado revoca la sesión entera. Acepta una sola vez los refresh tokens JWT antiguos. Tolera refrescos simultáneos legítimos.
// @Tags         auth
// @Accept       json
// @Produce      json
// @Param        body  body      models.RefreshRequest  true  "Refresh token"
// @Success      200   {object}  models.TokenPair
// @Failure      401   {object}  map[string]string
// @Router       /auth/refresh [post]
func (h *UserHandler) Refresh(c *gin.Context) {
	var req models.RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.refresh", "users.invalid_body", err.Error()))
		return
	}
	pair, err := h.auth.Refresh(c.Request.Context(), req.RefreshToken)
	if Respond(c, err) {
		return
	}
	c.JSON(http.StatusOK, pair)
}

// Logout godoc
// @Summary      Cerrar sesión
// @Description  Revoca la sesión del refresh token. Idempotente.
// @Tags         auth
// @Accept       json
// @Param        body  body  models.LogoutRequest  true  "Refresh token"
// @Success      204
// @Router       /auth/logout [post]
func (h *UserHandler) Logout(c *gin.Context) {
	var req models.LogoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.logout", "users.invalid_body", err.Error()))
		return
	}
	if err := h.auth.Logout(c.Request.Context(), req.RefreshToken); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// LogoutAll godoc
// @Summary      Cerrar todas las sesiones
// @Tags         auth
// @Security     BearerAuth
// @Success      204
// @Failure      401  {object}  map[string]string
// @Router       /auth/logout-all [post]
func (h *UserHandler) LogoutAll(c *gin.Context) {
	userID, ok := RequireUserID(c, "users.logout_all")
	if !ok {
		return
	}
	if err := h.auth.LogoutAll(c.Request.Context(), userID); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ChangePassword godoc
// @Summary      Cambiar contraseña
// @Description  Exige la contraseña actual, revoca todas las sesiones y devuelve una sesión nueva para el dispositivo actual.
// @Tags         me
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        body  body      models.ChangePasswordRequest  true  "Contraseñas"
// @Success      200   {object}  models.TokenPair
// @Failure      400   {object}  map[string]string
// @Failure      401   {object}  map[string]string
// @Router       /me/password [post]
func (h *UserHandler) ChangePassword(c *gin.Context) {
	userID, ok := RequireUserID(c, "users.change_password")
	if !ok {
		return
	}
	var req models.ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.change_password", "users.invalid_body", err.Error()))
		return
	}
	pair, err := h.auth.ChangePassword(c.Request.Context(), userID, req)
	if Respond(c, err) {
		return
	}
	c.JSON(http.StatusOK, pair)
}

// ForgotPassword godoc
// @Summary      Recuperar contraseña por email
// @Description  Responde siempre 202 con el mismo texto. Si la cuenta existe se envía un enlace de un solo uso que caduca en 1 hora.
// @Tags         auth
// @Accept       json
// @Produce      json
// @Param        body  body      models.ForgotPasswordRequest  true  "Email"
// @Success      202   {object}  models.MessageResponse
// @Router       /auth/forgot-password [post]
func (h *UserHandler) ForgotPassword(c *gin.Context) {
	var req models.ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.forgot_password", "users.invalid_body", err.Error()))
		return
	}
	_ = h.auth.ForgotPassword(c.Request.Context(), req.Email)
	c.JSON(http.StatusAccepted, models.MessageResponse{
		Message: "Si existe una cuenta con ese correo, recibirás un mensaje con instrucciones.",
	})
}

// ResetPassword godoc
// @Summary      Fijar nueva contraseña con el token del correo
// @Description  Token de un solo uso. Revoca todas las sesiones.
// @Tags         auth
// @Accept       json
// @Param        body  body  models.ResetPasswordRequest  true  "Token y nueva contraseña (mínimo 10)"
// @Success      204
// @Failure      400  {object}  map[string]string
// @Router       /auth/reset-password [post]
func (h *UserHandler) ResetPassword(c *gin.Context) {
	var req models.ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.reset_password", "users.invalid_body", err.Error()))
		return
	}
	if err := h.auth.ResetPassword(c.Request.Context(), req.Token, req.NewPassword); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// VerifyEmail godoc
// @Summary      Verificar el email
// @Tags         auth
// @Accept       json
// @Param        body  body  models.VerifyEmailRequest  true  "Token del correo"
// @Success      204
// @Failure      400  {object}  map[string]string
// @Router       /auth/verify-email [post]
func (h *UserHandler) VerifyEmail(c *gin.Context) {
	var req models.VerifyEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.verify_email", "users.invalid_body", err.Error()))
		return
	}
	if err := h.auth.VerifyEmail(c.Request.Context(), req.Token); Respond(c, err) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ResendVerification godoc
// @Summary      Reenviar el correo de verificación
// @Tags         me
// @Security     BearerAuth
// @Produce      json
// @Success      202  {object}  models.MessageResponse
// @Router       /me/verify-email/resend [post]
func (h *UserHandler) ResendVerification(c *gin.Context) {
	userID, ok := RequireUserID(c, "users.resend_verification")
	if !ok {
		return
	}
	if err := h.auth.ResendVerification(c.Request.Context(), userID); Respond(c, err) {
		return
	}
	c.JSON(http.StatusAccepted, models.MessageResponse{Message: "Si tu correo aún no está confirmado, te hemos enviado un nuevo enlace."})
}

// Me godoc
// @Summary      Cuenta del usuario autenticado
// @Tags         me
// @Security     BearerAuth
// @Produce      json
// @Success      200  {object}  models.User
// @Failure      401  {object}  map[string]string
// @Router       /me [get]
func (h *UserHandler) Me(c *gin.Context) {
	userID, ok := RequireUserID(c, "users.me")
	if !ok {
		return
	}
	user, err := h.service.GetByID(c.Request.Context(), userID)
	if Respond(c, err) {
		return
	}
	response.OK(c, user)
}

// GetProfile devuelve el perfil minimo (alias y fecha de alta) SOLO del propio
// usuario autenticado. Para cualquier otro id responde 404, de modo que no se
// puede recorrer la tabla de usuarios probando ids.
func (h *UserHandler) GetProfile(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("users.profile", "users.invalid_id",
			"Invalid user ID"))
		return
	}
	userID, ok := RequireUserID(c, "users.profile")
	if !ok {
		return
	}
	if userID != id {
		Respond(c, apperr.NotFound("users.profile", "User"))
		return
	}
	user, err := h.service.GetByID(c.Request.Context(), id)
	if Respond(c, err) {
		return
	}
	response.OK(c, user.Public())
}
