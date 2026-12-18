package handlers

import (
	"strconv"
	"strings"

	"accesspath/internal/models"
	"accesspath/internal/services"
	"accesspath/pkg/apperr"
	"accesspath/pkg/limits"
	"accesspath/pkg/response"
	"accesspath/pkg/validate"

	"github.com/gin-gonic/gin"
)

type CollectionHandler struct {
	service services.CollectionService
}

func NewCollectionHandler(service services.CollectionService) *CollectionHandler {
	return &CollectionHandler{service: service}
}

func parseID(c *gin.Context, param, what string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil {
		Respond(c, apperr.BadRequest("collections", "collections.invalid_id",
			"Invalid "+what+" ID"))
		return 0, false
	}
	return id, true
}

func (h *CollectionHandler) GetByUser(c *gin.Context) {
	id, ok := parseID(c, "id", "user")
	if !ok {
		return
	}
	if _, ok := RequireUserIDMatch(c, "collections.list", id, "no autorizado"); !ok {
		return
	}

	cols, err := h.service.GetByUser(c.Request.Context(), id)
	if Respond(c, err) {
		return
	}

	response.OK(c, cols)
}

func (h *CollectionHandler) Create(c *gin.Context) {
	userID, ok := RequireUserID(c, "collections.create")
	if !ok {
		return
	}
	var req models.CreateCollectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Respond(c, apperr.BadRequest("collections.create", "collections.invalid_body", err.Error()))
		return
	}
	// El propietario siempre sale del token, nunca del body.
	req.UserID = userID
	req.Name = strings.TrimSpace(req.Name)
	if err := validate.NonEmpty(req.Name, "name"); err != nil {
		Respond(c, apperr.Validation("collections.create", "name", err.Error()))
		return
	}
	if err := validate.MaxLen(req.Name, "name", limits.MaxCollectionName); err != nil {
		Respond(c, apperr.Validation("collections.create", "name", err.Error()))
		return
	}

	col, err := h.service.Create(c.Request.Context(), req)
	if Respond(c, err) {
		return
	}

	response.Created(c, col)
}

func (h *CollectionHandler) Delete(c *gin.Context) {
	userID, ok := RequireUserID(c, "collections.delete")
	if !ok {
		return
	}
	id, ok := parseID(c, "id", "collection")
	if !ok {
		return
	}

	if err := h.service.Delete(c.Request.Context(), id, userID); Respond(c, err) {
		return
	}

	c.Status(204)
}

func (h *CollectionHandler) GetPlaces(c *gin.Context) {
	userID, ok := RequireUserID(c, "collections.places")
	if !ok {
		return
	}
	id, ok := parseID(c, "id", "collection")
	if !ok {
		return
	}

	places, err := h.service.GetPlaces(c.Request.Context(), id, userID)
	if Respond(c, err) {
		return
	}

	response.OK(c, places)
}

func (h *CollectionHandler) AddPlace(c *gin.Context) {
	userID, ok := RequireUserID(c, "collections.add_place")
	if !ok {
		return
	}
	collectionID, ok := parseID(c, "id", "collection")
	if !ok {
		return
	}
	placeID, ok := parseID(c, "placeId", "place")
	if !ok {
		return
	}

	if err := h.service.AddPlace(c.Request.Context(), collectionID, placeID, userID); Respond(c, err) {
		return
	}

	c.Status(201)
}

func (h *CollectionHandler) RemovePlace(c *gin.Context) {
	userID, ok := RequireUserID(c, "collections.remove_place")
	if !ok {
		return
	}
	collectionID, ok := parseID(c, "id", "collection")
	if !ok {
		return
	}
	placeID, ok := parseID(c, "placeId", "place")
	if !ok {
		return
	}

	if err := h.service.RemovePlace(c.Request.Context(), collectionID, placeID, userID); Respond(c, err) {
		return
	}

	c.Status(204)
}
