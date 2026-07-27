package handler

import (
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
)

// Gallery serves the image library shown in the dashboard.
type Gallery struct {
	gallery *service.Gallery
	log     *slog.Logger
}

// NewGallery builds the gallery handler.
func NewGallery(gallery *service.Gallery, log *slog.Logger) *Gallery {
	return &Gallery{gallery: gallery, log: log}
}

// List handles GET /api/admin/gallery.
func (h *Gallery) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "24"))

	result, err := h.gallery.List(c.Request.Context(), page, pageSize, c.Query("q"))
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, result)
}

// Stats handles GET /api/admin/gallery/stats.
func (h *Gallery) Stats(c *gin.Context) {
	stats, err := h.gallery.Stats(c.Request.Context())
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, stats)
}

// Remove handles DELETE /api/admin/gallery/:id. It removes the gallery entry
// only; the file stays in Cloudreve.
func (h *Gallery) Remove(c *gin.Context) {
	if err := h.gallery.Forget(c.Request.Context(), c.Param("id")); err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.NoContent(c)
}
