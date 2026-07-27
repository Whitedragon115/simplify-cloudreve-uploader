// Package response renders every HTTP body this service returns, so success
// and failure shapes stay identical across the public and admin APIs.
package response

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/tokens"
)

// Error codes clients can branch on. These are stable; the messages are not.
const (
	CodeBadRequest     = "bad_request"
	CodeUnauthorized   = "unauthorized"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeTooLarge       = "payload_too_large"
	CodeUnsupported    = "unsupported_media_type"
	CodeRateLimited    = "rate_limited"
	CodeNotConnected   = "cloudreve_not_connected"
	CodeUpstreamFailed = "cloudreve_error"
	CodeInternal       = "internal_error"
)

// ErrorBody is the failure envelope.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

// OK writes a 200 with the given payload.
func OK(c *gin.Context, payload any) { c.JSON(http.StatusOK, payload) }

// Created writes a 201 with the given payload.
func Created(c *gin.Context, payload any) { c.JSON(http.StatusCreated, payload) }

// NoContent writes an empty 204.
func NoContent(c *gin.Context) { c.Status(http.StatusNoContent) }

// Fail writes an explicit status and code.
func Fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, ErrorBody{Code: code, Message: message})
}

// FailField writes a validation failure naming the offending field.
func FailField(c *gin.Context, status int, code, field, message string) {
	c.AbortWithStatusJSON(status, ErrorBody{Code: code, Message: message, Field: field})
}

// FromError maps a domain error onto the right status and code. It is the one
// place that decides what a client is told, which keeps internal details such
// as SQL errors from leaking into responses.
func FromError(c *gin.Context, log *slog.Logger, err error) {
	var validation service.ValidationError
	if errors.As(err, &validation) {
		FailField(c, http.StatusBadRequest, CodeBadRequest, validation.Field, validation.Message)
		return
	}

	var tooLarge service.PayloadTooLargeError
	if errors.As(err, &tooLarge) {
		Fail(c, http.StatusRequestEntityTooLarge, CodeTooLarge, tooLarge.Error())
		return
	}

	var unsupported service.UnsupportedMediaError
	if errors.As(err, &unsupported) {
		Fail(c, http.StatusUnsupportedMediaType, CodeUnsupported, unsupported.Error())
		return
	}

	switch {
	case errors.Is(err, store.ErrNotFound):
		Fail(c, http.StatusNotFound, CodeNotFound, "not found")
		return
	case errors.Is(err, tokens.ErrNotConnected):
		Fail(c, http.StatusServiceUnavailable, CodeNotConnected,
			"this service is not connected to Cloudreve yet, authorise it from the admin dashboard")
		return
	case errors.Is(err, tokens.ErrRefreshExpired):
		Fail(c, http.StatusServiceUnavailable, CodeNotConnected,
			"the Cloudreve authorisation expired, reconnect the service from the admin dashboard")
		return
	case errors.Is(err, service.ErrInvalidCredentials), errors.Is(err, service.ErrInvalidSession):
		Fail(c, http.StatusUnauthorized, CodeUnauthorized, "invalid credentials")
		return
	case errors.Is(err, service.ErrInvalidAPIKey):
		Fail(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or revoked API key")
		return
	case errors.Is(err, service.ErrUnknownState):
		Fail(c, http.StatusBadRequest, CodeBadRequest,
			"this authorisation link is no longer valid, start the connection again")
		return
	}

	// An upstream failure is Cloudreve's problem, not the caller's; report it
	// as a bad gateway with the upstream message so the operator can act.
	var apiErr *cloudreve.APIError
	if errors.As(err, &apiErr) {
		log.Error("cloudreve request failed", "error", err, "path", c.FullPath())
		Fail(c, http.StatusBadGateway, CodeUpstreamFailed, "Cloudreve rejected the request: "+apiErr.Message)
		return
	}

	log.Error("unhandled request failure", "error", err, "path", c.FullPath(), "method", c.Request.Method)
	Fail(c, http.StatusInternalServerError, CodeInternal, "something went wrong on our side")
}
