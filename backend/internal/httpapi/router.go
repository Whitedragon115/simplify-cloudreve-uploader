// Package httpapi assembles the HTTP surface. The full route table lives in
// New, so the whole API can be read in one place.
package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/handler"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/middleware"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/tokens"
)

// Deps are everything the HTTP layer needs, injected rather than constructed
// so the router stays testable.
type Deps struct {
	Config   *config.Config
	Store    *store.Store
	Auth     *service.Auth
	Settings *service.SettingsService
	Uploader *service.Uploader
	Gallery  *service.Gallery
	Connect  *service.Connect
	Tokens   *tokens.Manager
	Logger   *slog.Logger
	Version  string
}

// New builds the router.
//
// Route groups map to the three trust levels this service has: /api/v1 is the
// machine-facing surface guarded by API keys, /api/admin is the dashboard
// guarded by an operator session, and the OAuth callback sits outside both
// because it is reached by a browser redirect.
func New(d Deps) (*gin.Engine, error) {
	if d.Config.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	// Gin trusts all proxies by default, which would let any client spoof its
	// address through X-Forwarded-For and defeat per-IP rate limiting.
	if err := r.SetTrustedProxies(d.Config.TrustedProxies); err != nil {
		return nil, err
	}

	uploadLimit := d.Config.Upload.MaxSizeBytes + (1 << 20) // headroom for multipart framing

	r.Use(
		middleware.RequestID(),
		middleware.Recovery(d.Logger),
		middleware.Logger(d.Logger),
	)

	// With no configured origins there is nothing to negotiate: the dashboard
	// is served from the same host as the API, so the browser never makes a
	// cross-origin request. Attaching the middleware anyway would panic, since
	// an empty allow list is a configuration error to the CORS package.
	if len(d.Config.AllowedOrigins) > 0 {
		r.Use(cors.New(corsConfig(d.Config.AllowedOrigins)))
		d.Logger.Info("cross-origin requests enabled", "origins", d.Config.AllowedOrigins)
	} else {
		d.Logger.Info("cross-origin requests disabled; serving the dashboard and API from one origin")
	}

	uploadHandler := handler.NewUpload(d.Uploader, d.Logger)
	authHandler := handler.NewAuth(d.Auth, d.Logger)
	connectHandler := handler.NewConnect(d.Connect, d.Config.FrontendURL, d.Logger)
	galleryHandler := handler.NewGallery(d.Gallery, d.Logger)
	settingsHandler := handler.NewSettings(d.Settings, d.Logger)
	healthHandler := handler.NewHealth(d.Store, d.Tokens, d.Version)
	docsHandler := handler.NewDocs(d.Logger)

	// The API reference and its spec are public: they document the interface and
	// contain no credentials, and requiring a session would make them useless
	// to whoever is integrating against the service.
	r.GET("/docs", docsHandler.Page)
	r.GET("/api/openapi.yaml", docsHandler.Spec)

	// Public, machine-facing API. This is the endpoint a blog build script or
	// an editor plugin calls: post an image, get a URL back.
	v1 := r.Group("/api/v1")
	{
		v1.GET("/health", healthHandler.Live)
		v1.GET("/ready", healthHandler.Ready)

		authed := v1.Group("")
		authed.Use(
			middleware.APIKeyAuth(d.Auth, d.Logger),
			middleware.RateLimitByAPIKey(middleware.RateLimitConfig{RequestsPerSecond: 5, Burst: 20}),
		)
		authed.GET("/limits", uploadHandler.Limits(d.Settings))
		authed.POST("/upload", middleware.MaxBodySize(uploadLimit), uploadHandler.Create)
	}

	admin := r.Group("/api/admin")
	{
		// Sign in is rate limited per address because it is the one endpoint
		// that can be attacked without a credential.
		admin.POST("/login",
			middleware.RateLimitByIP(middleware.RateLimitConfig{RequestsPerSecond: 0.2, Burst: 5}),
			authHandler.Login)

		// The OAuth callback authenticates itself with the state value it
		// carries, so it cannot sit behind the session middleware.
		admin.GET("/cloudreve/callback", connectHandler.Callback)

		session := admin.Group("")
		session.Use(middleware.AdminSession(d.Auth))
		{
			session.GET("/me", authHandler.Me)

			session.GET("/cloudreve/status", connectHandler.Status)
			session.POST("/cloudreve/authorize", connectHandler.Start)
			session.POST("/cloudreve/refresh", connectHandler.Refresh)
			session.DELETE("/cloudreve", connectHandler.Disconnect)

			session.GET("/settings", settingsHandler.Get)
			session.PATCH("/settings", settingsHandler.Update)

			session.GET("/gallery", galleryHandler.List)
			session.GET("/gallery/stats", galleryHandler.Stats)
			session.DELETE("/gallery/:id", galleryHandler.Remove)

			session.POST("/uploads", middleware.MaxBodySize(uploadLimit), uploadHandler.CreateFromDashboard)
			session.POST("/uploads/:id/refresh-link", uploadHandler.RefreshLink)

			session.GET("/api-keys", authHandler.ListAPIKeys)
			session.POST("/api-keys", authHandler.CreateAPIKey)
			// Revoke keeps the record; delete removes it entirely.
			session.POST("/api-keys/:id/revoke", authHandler.RevokeAPIKey)
			session.DELETE("/api-keys/:id", authHandler.DeleteAPIKey)
		}
	}

	r.NoRoute(func(c *gin.Context) {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "no such endpoint")
	})
	return r, nil
}

// corsConfig builds the CORS policy for the configured origins.
func corsConfig(allowedOrigins []string) cors.Config {
	return cors.Config{
		AllowOrigins: allowedOrigins,
		// Desktop editors and browser extensions call this API from origins
		// like app://obsidian.md or chrome-extension://..., which the CORS
		// package rejects as malformed unless their scheme is declared.
		// Deriving them from the configured origins means adding such a
		// client is a config change, not a code change.
		CustomSchemas: nonStandardSchemes(allowedOrigins),
		AllowMethods:  []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodOptions},
		// This library answers every preflight with this exact list — it does
		// not reflect back whatever the browser actually asked for — so any
		// header a client's preflight requests has to be named here or the
		// browser blocks the real request even though everything else about
		// the response is correct. Access-Control-Allow-Origin is normally a
		// response-only header, but some HTTP clients (observed: an Obsidian
		// plugin) send it as a request header anyway; allowing it costs
		// nothing; it does not grant the client any capability it didn't
		// already have.
		AllowHeaders: []string{
			"Authorization", "Content-Type", "X-API-Key", "X-File-Name",
			middleware.HeaderRequestID, "Access-Control-Allow-Origin",
		},
		ExposeHeaders:    []string{middleware.HeaderRequestID},
		AllowCredentials: false,
		MaxAge:           12 * time.Hour,
	}
}

// nonStandardSchemes collects the scheme prefixes among the configured origins
// that are not plain HTTP. The CORS package validates configured origins
// against a list of known schemes and refuses to start on anything else, so
// each one has to be declared before it can be allowed.
func nonStandardSchemes(origins []string) []string {
	known := map[string]bool{"http://": true, "https://": true}
	schemes := make([]string, 0, 2)

	for _, origin := range origins {
		index := strings.Index(origin, "://")
		if index < 0 {
			continue
		}
		scheme := origin[:index+len("://")]
		if known[scheme] {
			continue
		}
		known[scheme] = true
		schemes = append(schemes, scheme)
	}
	return schemes
}
