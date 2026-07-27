// Package handler contains the Gin handlers. Each one parses its request,
// delegates to a service, and renders the result; business rules live in
// internal/service.
package handler

import (
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/middleware"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// Upload serves both upload surfaces: the token-authenticated public endpoint
// and the session-authenticated dashboard upload.
type Upload struct {
	uploader *service.Uploader
	log      *slog.Logger
}

// NewUpload builds the upload handler.
func NewUpload(uploader *service.Uploader, log *slog.Logger) *Upload {
	return &Upload{uploader: uploader, log: log}
}

// UploadResponse is what a successful upload returns. The url field is the
// point of the whole service, so it comes first.
type UploadResponse struct {
	URL       string `json:"url"`
	ID        string `json:"id"`
	FileName  string `json:"file_name"`
	URI       string `json:"uri"`
	MIMEType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
}

func newUploadResponse(u *store.Upload) UploadResponse {
	return UploadResponse{
		URL:       u.URL,
		ID:        u.ID,
		FileName:  u.FileName,
		URI:       u.URI,
		MIMEType:  u.MIMEType,
		SizeBytes: u.SizeBytes,
		CreatedAt: u.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

// Create handles POST /api/v1/upload, the public token-authenticated endpoint.
//
// It accepts either a multipart form with a "file" part or a raw binary body,
// so a browser, a curl one-liner and a blog build script can all use it.
func (h *Upload) Create(c *gin.Context) {
	input, cleanup, err := h.readUpload(c)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	defer cleanup()

	input.Source = store.SourceAPI
	if key := middleware.APIKeyFrom(c); key != nil {
		input.APIKeyID = key.ID
	}

	record, err := h.uploader.Upload(c.Request.Context(), input)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.Created(c, newUploadResponse(record))
}

// CreateFromDashboard handles POST /api/admin/uploads, used by the web UI. It
// is the same pipeline, tagged with a different source for the audit trail.
func (h *Upload) CreateFromDashboard(c *gin.Context) {
	input, cleanup, err := h.readUpload(c)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	defer cleanup()

	input.Source = store.SourceWeb
	record, err := h.uploader.Upload(c.Request.Context(), input)
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.Created(c, newUploadResponse(record))
}

// noCleanup is the cleanup function for inputs that own no resources.
func noCleanup() {}

// readUpload normalises the two accepted request shapes into one input. The
// returned cleanup must be called once the input has been consumed.
func (h *Upload) readUpload(c *gin.Context) (service.UploadInput, func(), error) {
	contentType := c.GetHeader("Content-Type")

	if strings.HasPrefix(strings.ToLower(contentType), "multipart/form-data") {
		fileHeader, err := c.FormFile("file")
		if err != nil {
			return service.UploadInput{}, noCleanup, service.ValidationError{
				Field:   "file",
				Message: `attach the image as a multipart field named "file"`,
			}
		}
		file, err := fileHeader.Open()
		if err != nil {
			return service.UploadInput{}, noCleanup, service.ValidationError{
				Field:   "file",
				Message: "could not read the uploaded file",
			}
		}

		name := fileHeader.Filename
		if override := strings.TrimSpace(c.PostForm("filename")); override != "" {
			name = override
		}
		input := service.UploadInput{
			Content:  file,
			Size:     fileHeader.Size,
			FileName: filepath.Base(name),
			MIMEType: fileHeader.Header.Get("Content-Type"),
		}
		return input, func() { file.Close() }, nil
	}

	// Raw body upload: the filename comes from a query parameter or a header.
	name := strings.TrimSpace(c.Query("filename"))
	if name == "" {
		name = strings.TrimSpace(c.GetHeader("X-File-Name"))
	}
	if name == "" {
		name = "image"
	}
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return service.UploadInput{}, noCleanup, service.ValidationError{
			Field:   "file",
			Message: `send the image as a multipart "file" field or as the raw request body`,
		}
	}
	input := service.UploadInput{
		Content:  c.Request.Body,
		Size:     c.Request.ContentLength,
		FileName: filepath.Base(name),
		MIMEType: contentType,
	}
	return input, noCleanup, nil
}

// RefreshLink handles POST /api/admin/uploads/:id/refresh-link.
func (h *Upload) RefreshLink(c *gin.Context) {
	record, err := h.uploader.RefreshLink(c.Request.Context(), c.Param("id"))
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, newUploadResponse(record))
}

// Limits handles GET /api/v1/limits so API clients can check size and type
// rules before sending a large body.
func (h *Upload) Limits(settings *service.SettingsService) gin.HandlerFunc {
	return func(c *gin.Context) {
		current := settings.Current()
		c.JSON(http.StatusOK, gin.H{
			"max_size_bytes": current.MaxSizeBytes,
			"allowed_mime":   current.AllowedMIME,
		})
	}
}
