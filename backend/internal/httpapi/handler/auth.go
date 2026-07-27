package handler

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/middleware"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
)

// Auth serves the admin sign-in flow and API key management.
type Auth struct {
	auth *service.Auth
	log  *slog.Logger
}

// NewAuth builds the auth handler.
func NewAuth(auth *service.Auth, log *slog.Logger) *Auth {
	return &Auth{auth: auth, log: log}
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login handles POST /api/admin/login.
func (h *Auth) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, 400, response.CodeBadRequest, "enter your username and password")
		return
	}

	result, err := h.auth.Login(req.Username, req.Password)
	if err != nil {
		h.log.Warn("failed sign in attempt", "remote_addr", c.ClientIP())
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, result)
}

// Me handles GET /api/admin/me, letting the UI confirm a stored token is still
// good before rendering the dashboard.
func (h *Auth) Me(c *gin.Context) {
	response.OK(c, gin.H{"username": c.GetString(middleware.ContextAdminUser)})
}

type createAPIKeyRequest struct {
	Name string `json:"name" binding:"required"`
}

// CreateAPIKey handles POST /api/admin/api-keys.
func (h *Auth) CreateAPIKey(c *gin.Context) {
	var req createAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailField(c, 400, response.CodeBadRequest, "name", "give the key a name so you can recognise it later")
		return
	}

	key, err := h.auth.CreateAPIKey(c.Request.Context(), req.Name)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	h.log.Info("api key created", "id", key.ID, "name", key.Name)
	response.Created(c, key)
}

// ListAPIKeys handles GET /api/admin/api-keys.
func (h *Auth) ListAPIKeys(c *gin.Context) {
	keys, err := h.auth.ListAPIKeys(c.Request.Context())
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, gin.H{"items": keys})
}

// RevokeAPIKey handles POST /api/admin/api-keys/:id/revoke. The key stops
// working immediately but stays in the list.
func (h *Auth) RevokeAPIKey(c *gin.Context) {
	if err := h.auth.RevokeAPIKey(c.Request.Context(), c.Param("id")); err != nil {
		response.FromError(c, h.log, err)
		return
	}
	h.log.Info("api key revoked", "id", c.Param("id"))
	response.NoContent(c)
}

// DeleteAPIKey handles DELETE /api/admin/api-keys/:id, removing the record
// entirely. A deleted key is just as dead as a revoked one; the difference is
// only whether you keep the evidence.
func (h *Auth) DeleteAPIKey(c *gin.Context) {
	if err := h.auth.DeleteAPIKey(c.Request.Context(), c.Param("id")); err != nil {
		response.FromError(c, h.log, err)
		return
	}
	h.log.Info("api key deleted", "id", c.Param("id"))
	response.NoContent(c)
}
