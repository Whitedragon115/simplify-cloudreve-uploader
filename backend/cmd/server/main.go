// Command server runs the Cloudreve uploader API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/service"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/tokens"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := newLogger(cfg)
	slog.SetDefault(log)
	log.Info("starting", "version", version, "env", cfg.Env, "addr", cfg.Addr)

	// Signal-driven shutdown context: everything long-running hangs off this.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	// The client and the token manager depend on each other: the client needs
	// tokens to authenticate, the manager needs the client to refresh them.
	// Constructing the client first and injecting the source afterwards keeps
	// that cycle out of the type graph.
	client := cloudreve.New(cfg.Cloudreve.BaseURL, cfg.Cloudreve.Timeout)
	tokenManager := tokens.NewManager(db.Tokens, client, tokens.Options{
		Skew:     cfg.Cloudreve.RefreshSkew,
		Interval: cfg.Cloudreve.RefreshInterval,
		Logger:   log,
	})
	client.SetTokenSource(tokenManager)

	settings, err := service.NewSettingsService(ctx, db.Settings, cfg.Upload)
	if err != nil {
		return err
	}

	router, err := httpapi.New(httpapi.Deps{
		Config:   cfg,
		Store:    db,
		Auth:     service.NewAuth(cfg.Admin, cfg.Session, db.APIKeys),
		Settings: settings,
		Uploader: service.NewUploader(client, settings, db.Uploads, log),
		Gallery:  service.NewGallery(db.Uploads),
		Connect:  service.NewConnect(client, cfg.Cloudreve, tokenManager, db.OAuthStates),
		Tokens:   tokenManager,
		Logger:   log,
		Version:  version,
	})
	if err != nil {
		return err
	}

	// Keep the grant fresh for as long as the process lives.
	go tokenManager.Run(ctx)

	if status, err := tokenManager.Status(ctx); err != nil {
		log.Warn("could not read the Cloudreve connection", "error", err)
	} else if !status.Connected {
		log.Warn("not connected to Cloudreve yet, sign in to the dashboard and authorise the service")
	} else {
		log.Info("connected to Cloudreve",
			"account", status.AccountLabel,
			"refresh_expires", status.RefreshExpires)
	}

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: router,
		// Uploads can be large and slow, so the write timeout is generous while
		// the header timeout stays tight against slowloris.
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("http server: %w", err)
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
}

// newLogger emits JSON in production for log aggregation, and human readable
// text in development.
func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelDebug
	if cfg.IsProduction() {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}

	if cfg.IsProduction() {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
