package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/tokens"
)

// Health answers liveness and readiness probes.
type Health struct {
	store   *store.Store
	tokens  *tokens.Manager
	version string
}

// NewHealth builds the health handler.
func NewHealth(s *store.Store, mgr *tokens.Manager, version string) *Health {
	return &Health{store: s, tokens: mgr, version: version}
}

// Live handles GET /api/v1/health. It reports only that the process is
// serving, so an orchestrator does not restart the container merely because
// Cloudreve is unreachable.
func (h *Health) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "version": h.version})
}

// Ready handles GET /api/v1/ready. It reports whether uploads can actually
// succeed right now, which means the database responds and a Cloudreve grant
// is present and refreshable.
func (h *Health) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()

	body := gin.H{"version": h.version}
	status := http.StatusOK

	if err := h.store.DB().PingContext(ctx); err != nil {
		body["database"] = "unavailable"
		status = http.StatusServiceUnavailable
	} else {
		body["database"] = "ok"
	}

	connection, err := h.tokens.Status(ctx)
	switch {
	case err != nil:
		body["cloudreve"] = "unknown"
		status = http.StatusServiceUnavailable
	case !connection.Connected:
		body["cloudreve"] = "not_connected"
		status = http.StatusServiceUnavailable
	case !connection.RefreshValid:
		body["cloudreve"] = "authorisation_expired"
		status = http.StatusServiceUnavailable
	default:
		body["cloudreve"] = "ok"
	}

	if status == http.StatusOK {
		body["status"] = "ready"
	} else {
		body["status"] = "not_ready"
	}
	c.JSON(status, body)
}
