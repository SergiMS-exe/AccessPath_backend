package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/response"
	"accesspath/pkg/token"

	"github.com/gin-gonic/gin"
)

type UserHandler struct {
	service   services.UserService
	jwtSecret string
}

func NewUserHandler(service services.UserService, jwtSecret string) *UserHandler {
	return &UserHandler{service: service, jwtSecret: jwtSecret}
}

// issueTokens genera el par (access + refresh) para un usuario. Usado por
// Login y Register para que ambos endpoints devuelvan exactamente la misma
// forma de respuesta y el cliente no necesite una llamada extra tras registrarse.
// Los tokens solo llevan el email del usuario (nunca su id) y van cifrados.
func (h *UserHandler) issueTokens(user *models.User) (*models.LoginResponse, *apperr.AppError) {
	accessTokenString, err := token.IssueAccessToken(h.jwtSecret, user.Email)
	if err != nil {
		return nil, apperr.Internal("users.tokens", err)
	}

	refreshTokenString, err := token.IssueRefreshToken(h.jwtSecret, user.Email)
	if err != nil {
		return nil, apperr.Internal("users.tokens", err)
	}

	return &models.LoginResponse{
		Token:        accessTokenString,
		RefreshToken: refreshTokenString,
		User:         *user,
	}, nil
}

func (h *UserHandler) Register(c *gin.Context) {
	var req models.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.register", "users.invalid_body", err.Error()))
		return
	}

	user, err := h.service.Register(c.Request.Context(), req)
	if Respond(c, err) {
		return
	}

	resp, apierr := h.issueTokens(user)
	if apierr != nil {
		Respond(c, apierr)
		return
	}
	c.JSON(http.StatusCreated, resp)
}

func (h *UserHandler) Login(c *gin.Context) {
	var req models.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.login", "users.invalid_body", err.Error()))
		return
	}

	user, err := h.service.Login(c.Request.Context(), req)
	if Respond(c, err) {
		return
	}

	resp, apierr := h.issueTokens(user)
	if apierr != nil {
		Respond(c, apierr)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *UserHandler) Refresh(c *gin.Context) {
	var req models.RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("users.refresh", "users.invalid_body", err.Error()))
		return
	}

	claims, err := token.ParseToken(h.jwtSecret, req.RefreshToken)
	if err != nil {
		Respond(c, apperr.Unauthorized("users.refresh", "refresh token invalido"))
		return
	}
	if tokenType, _ := claims[token.ClaimType].(string); tokenType != token.TypeRefresh {
		Respond(c, apperr.Unauthorized("users.refresh", "token invalido"))
		return
	}
	email, ok := claims[token.ClaimEmail].(string)
	if !ok || email == "" {
		Respond(c, apperr.Unauthorized("users.refresh", "token invalido"))
		return
	}

	// Verifica que el usuario siga existiendo/activo y emite tokens nuevos con
	// el email normalizado del usuario.
	user, err := h.service.GetByEmail(c.Request.Context(), email)
	if err != nil {
		var ae *apperr.AppError
		if errors.As(err, &ae) && ae.HTTPStatus == http.StatusNotFound {
			Respond(c, apperr.Unauthorized("users.refresh", "refresh token invalido"))
			return
		}
		Respond(c, err)
		return
	}

	newAccessTokenString, err := token.IssueAccessToken(h.jwtSecret, user.Email)
	if err != nil {
		Respond(c, apperr.Internal("users.refresh", err))
		return
	}
	newRefreshTokenString, err := token.IssueRefreshToken(h.jwtSecret, user.Email)
	if err != nil {
		Respond(c, apperr.Internal("users.refresh", err))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token":         newAccessTokenString,
		"refresh_token": newRefreshTokenString,
	})
}

func (h *UserHandler) GetProfile(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("users.profile", "users.invalid_id",
			"Invalid user ID"))
		return
	}

	user, err := h.service.GetByID(c.Request.Context(), id)
	if Respond(c, err) {
		return
	}

	// Endpoint publico: solo exponemos datos publicos (sin email ni otros PII).
	response.OK(c, user.Public())
}
