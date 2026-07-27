package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
)

// Connect serves the Cloudreve authorisation flow.
type Connect struct {
	connect     *service.Connect
	frontendURL string
	log         *slog.Logger
}

// NewConnect builds the connection handler.
func NewConnect(connect *service.Connect, frontendURL string, log *slog.Logger) *Connect {
	return &Connect{connect: connect, frontendURL: frontendURL, log: log}
}

// Status handles GET /api/admin/cloudreve/status.
func (h *Connect) Status(c *gin.Context) {
	status, err := h.connect.Status(c.Request.Context())
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, status)
}

// Start handles POST /api/admin/cloudreve/authorize and returns the consent URL
// for the browser to open.
func (h *Connect) Start(c *gin.Context) {
	url, state, err := h.connect.AuthorizeURL(c.Request.Context())
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, gin.H{"authorize_url": url, "state": state})
}

// Callback handles GET /api/admin/cloudreve/callback, the redirect target
// Cloudreve sends the operator back to.
//
// It is unauthenticated by necessity, since it is reached by a browser redirect
// rather than an API client. The state value is the credential: only a state
// this process issued minutes ago is accepted.
func (h *Connect) Callback(c *gin.Context) {
	if oauthErr := c.Query("error"); oauthErr != "" {
		h.log.Warn("cloudreve authorisation declined", "error", oauthErr)
		h.finish(c, false, "Cloudreve declined the request: "+oauthErr)
		return
	}

	status, err := h.connect.Complete(c.Request.Context(), c.Query("code"), c.Query("state"))
	if err != nil {
		h.log.Error("cloudreve authorisation failed", "error", err)
		h.finish(c, false, explainCallbackFailure(err))
		return
	}

	h.log.Info("cloudreve connected", "account", status.AccountLabel)
	h.finish(c, true, "Connected as "+fallback(status.AccountLabel, "your Cloudreve account"))
}

// finish returns the operator to the dashboard.
//
// The callback lands on the backend's origin, which is not where the operator
// was working. Redirecting to the frontend covers both routes into this flow:
// a popup lands on the dashboard, which closes it after telling the opener; a
// same-tab navigation, which is what happens when the popup is blocked, simply
// carries on in the dashboard instead of dead-ending on an API host.
func (h *Connect) finish(c *gin.Context, connected bool, detail string) {
	query := url.Values{}
	if connected {
		query.Set("cloudreve", "connected")
	} else {
		query.Set("cloudreve", "failed")
	}
	query.Set("detail", detail)

	c.Redirect(http.StatusFound, h.frontendURL+"/?"+query.Encode())
}

// explainCallbackFailure turns an authorisation failure into something the
// operator can act on. Each branch names the specific thing to check, because
// the alternative is a generic message and a long guess.
func explainCallbackFailure(err error) string {
	if errors.Is(err, service.ErrUnknownState) {
		return "This authorisation link had already been used or had expired, " +
			"which also happens if the server restarted while you were consenting. " +
			"Go back to the dashboard and start the connection again."
	}

	var apiErr *cloudreve.APIError
	if errors.As(err, &apiErr) {
		detail := apiErr.Message
		if apiErr.Detail != "" {
			detail += ": " + apiErr.Detail
		}
		return "Cloudreve refused to exchange the authorisation code (" + detail +
			"). Check that CLOUDREVE_CLIENT_SECRET is correct and that " +
			"CLOUDREVE_REDIRECT_URI matches the value registered on the OAuth client exactly."
	}

	return "The authorisation did not complete. Check the backend logs for the reason, " +
		"then start the connection again from the dashboard."
}

// Refresh handles POST /api/admin/cloudreve/refresh.
func (h *Connect) Refresh(c *gin.Context) {
	status, err := h.connect.Refresh(c.Request.Context())
	if err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.OK(c, status)
}

// Disconnect handles DELETE /api/admin/cloudreve.
func (h *Connect) Disconnect(c *gin.Context) {
	if err := h.connect.Disconnect(c.Request.Context()); err != nil {
		response.FromError(c, h.log, err)
		return
	}
	response.NoContent(c)
}

func fallback(value, alternative string) string {
	if value == "" {
		return alternative
	}
	return value
}
