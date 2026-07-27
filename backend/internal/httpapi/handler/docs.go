package handler

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/docs"
)

// Docs serves the API reference and the OpenAPI document behind it.
type Docs struct {
	log *slog.Logger
}

// NewDocs builds the docs handler.
func NewDocs(log *slog.Logger) *Docs { return &Docs{log: log} }

// Spec handles GET /api/openapi.yaml.
func (h *Docs) Spec(c *gin.Context) {
	c.Header("Content-Type", "application/yaml; charset=utf-8")
	// The reference page fetches this from the browser, which for a separately
	// deployed frontend is a cross-origin read.
	c.Header("Access-Control-Allow-Origin", "*")
	c.String(http.StatusOK, "%s", docs.Spec())
}

// Page handles GET /docs, rendering the Scalar reference.
func (h *Docs) Page(c *gin.Context) {
	page, err := docs.Page("/api/openapi.yaml")
	if err != nil {
		h.log.Error("could not render the API reference", "error", err)
		c.String(http.StatusInternalServerError, "The API reference could not be rendered.")
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, "%s", page)
}
