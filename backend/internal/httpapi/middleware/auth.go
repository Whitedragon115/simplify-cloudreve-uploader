// Package middleware holds the cross-cutting request concerns: authentication,
// logging, panic recovery and rate limiting.
package middleware

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// Context keys for values middleware attaches to a request.
const (
	ContextAdminUser = "admin_user"
	ContextAPIKey    = "api_key"
)

// AdminSession rejects requests without a valid operator session token.
func AdminSession(auth *service.Auth) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := bearerToken(c.GetHeader("Authorization"))
		if token == "" {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "sign in to continue")
			return
		}
		username, err := auth.VerifySession(token)
		if err != nil {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized, "your session expired, sign in again")
			return
		}
		c.Set(ContextAdminUser, username)
		c.Next()
	}
}

// APIKeyAuth guards the machine-facing upload endpoint. The key may arrive as a
// bearer token or in X-API-Key, since not every client can set both.
func APIKeyAuth(auth *service.Auth, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		presented := bearerToken(c.GetHeader("Authorization"))
		if presented == "" {
			presented = strings.TrimSpace(c.GetHeader("X-API-Key"))
		}
		if presented == "" {
			response.Fail(c, http.StatusUnauthorized, response.CodeUnauthorized,
				"provide an API key in the Authorization header as: Bearer <key>")
			return
		}

		key, err := auth.VerifyAPIKey(c.Request.Context(), presented)
		if err != nil {
			log.Warn("rejected api key", "remote_addr", c.ClientIP())
			response.FromError(c, log, err)
			return
		}
		c.Set(ContextAPIKey, key)
		c.Next()
	}
}

// APIKeyFrom returns the key that authenticated the current request.
func APIKeyFrom(c *gin.Context) *store.APIKey {
	if value, ok := c.Get(ContextAPIKey); ok {
		if key, ok := value.(*store.APIKey); ok {
			return key
		}
	}
	return nil
}

// bearerToken extracts the credential from an Authorization header, accepting
// a bare value for clients that omit the scheme.
func bearerToken(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return ""
	}
	if len(header) >= 7 && strings.EqualFold(header[:7], "bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return header
}
