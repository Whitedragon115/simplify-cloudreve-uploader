package handler

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
)

// Settings serves the upload configuration panel.
type Settings struct {
	settings *service.SettingsService
	log      *slog.Logger
}

// NewSettings builds the settings handler.
func NewSettings(settings *service.SettingsService, log *slog.Logger) *Settings {
	return &Settings{settings: settings, log: log}
}

// Get handles GET /api/admin/settings.
func (h *Settings) Get(c *gin.Context) {
	response.OK(c, h.settings.Current())
}

// updateRequest uses pointers so an omitted field keeps its stored value and
// a field explicitly set to a zero value is still applied.
type updateRequest struct {
	BaseURI          *string   `json:"base_uri"`
	PolicyID         *string   `json:"policy_id"`
	MaxSizeBytes     *int64    `json:"max_size_bytes"`
	AllowedMIME      *[]string `json:"allowed_mime"`
	FilenameStrategy *string   `json:"filename_strategy"`
	DateSubfolder    *bool     `json:"date_subfolder"`
}

// Update handles PATCH /api/admin/settings.
func (h *Settings) Update(c *gin.Context) {
	var req updateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, 400, response.CodeBadRequest, "the settings payload could not be read")
		return
	}

	next := h.settings.Current()
	if req.BaseURI != nil {
		next.BaseURI = *req.BaseURI
	}
	if req.PolicyID != nil {
		next.PolicyID = *req.PolicyID
	}
	if req.MaxSizeBytes != nil {
		next.MaxSizeBytes = *req.MaxSizeBytes
	}
	if req.AllowedMIME != nil {
		next.AllowedMIME = *req.AllowedMIME
	}
	if req.FilenameStrategy != nil {
		next.FilenameStrategy = *req.FilenameStrategy
	}
	if req.DateSubfolder != nil {
		next.DateSubfolder = *req.DateSubfolder
	}

	updated, err := h.settings.Update(c.Request.Context(), next)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	h.log.Info("upload settings updated", "base_uri", updated.BaseURI, "strategy", updated.FilenameStrategy)
	response.OK(c, updated)
}
