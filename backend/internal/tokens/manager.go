// Package tokens keeps the service account's Cloudreve grant valid without
// operator involvement.
//
// Two mechanisms cooperate. On the request path, AccessToken refreshes lazily
// whenever the cached token is within the configured skew of expiring. In the
// background, a ticker refreshes ahead of time so a long idle period is never
// followed by a slow first upload, and so a refresh failure is reported in the
// logs long before it breaks a request.
package tokens

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// ErrNotConnected means no operator has authorised the service yet, or the
// grant was revoked. It is a setup problem, not a transient failure.
var ErrNotConnected = errors.New("tokens: not connected to Cloudreve, authorise the service first")

// ErrRefreshExpired means the refresh token itself aged out. Only a new
// authorisation can recover from this.
var ErrRefreshExpired = errors.New("tokens: refresh token expired, re-authorise the service")

// Refresher is the subset of the Cloudreve client the manager needs.
type Refresher interface {
	RefreshToken(ctx context.Context, refreshToken string) (*cloudreve.RefreshedToken, error)
}

// Options tune refresh timing.
type Options struct {
	// Skew is how long before expiry a token is considered stale.
	Skew time.Duration
	// Interval is how often the background loop inspects the token.
	Interval time.Duration
	Logger   *slog.Logger
}

// Manager owns the in-memory copy of the grant and serialises refreshes so a
// burst of concurrent uploads triggers exactly one refresh call.
type Manager struct {
	repo      *store.TokenRepo
	refresher Refresher
	opts      Options
	log       *slog.Logger

	mu     sync.Mutex
	cached *store.OAuthToken
	loaded bool
}

// NewManager builds a manager over the token repository.
func NewManager(repo *store.TokenRepo, refresher Refresher, opts Options) *Manager {
	if opts.Skew <= 0 {
		opts.Skew = 5 * time.Minute
	}
	if opts.Interval <= 0 {
		opts.Interval = 10 * time.Minute
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Manager{repo: repo, refresher: refresher, opts: opts, log: log.With("component", "tokens")}
}

// Status is the connection state surfaced to the admin UI.
type Status struct {
	Connected      bool      `json:"connected"`
	AccountLabel   string    `json:"account_label,omitempty"`
	AccessExpires  time.Time `json:"access_expires,omitempty"`
	RefreshExpires time.Time `json:"refresh_expires,omitempty"`
	RefreshValid   bool      `json:"refresh_valid"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
}

// Status reports whether the service can currently reach Cloudreve.
func (m *Manager) Status(ctx context.Context) (*Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	token, err := m.load(ctx)
	if errors.Is(err, ErrNotConnected) {
		return &Status{Connected: false}, nil
	}
	if err != nil {
		return nil, err
	}
	return &Status{
		Connected:      true,
		AccountLabel:   token.AccountLabel,
		AccessExpires:  token.AccessExpires,
		RefreshExpires: token.RefreshExpires,
		RefreshValid:   time.Now().Before(token.RefreshExpires),
		UpdatedAt:      token.UpdatedAt,
	}, nil
}

// Store replaces the grant, for example right after an authorisation callback.
func (m *Manager) Store(ctx context.Context, token *store.OAuthToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.repo.Save(ctx, token); err != nil {
		return err
	}
	m.cached = token
	m.loaded = true
	m.log.Info("cloudreve connection stored",
		"account", token.AccountLabel,
		"access_expires", token.AccessExpires,
		"refresh_expires", token.RefreshExpires)
	return nil
}

// Disconnect drops the grant.
func (m *Manager) Disconnect(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.repo.Delete(ctx); err != nil {
		return err
	}
	m.cached = nil
	m.loaded = true
	m.log.Info("cloudreve connection removed")
	return nil
}

// AccessToken returns a token valid for at least the configured skew,
// refreshing first when necessary. It satisfies cloudreve.TokenSource.
func (m *Manager) AccessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	token, err := m.load(ctx)
	if err != nil {
		return "", err
	}
	if time.Now().Add(m.opts.Skew).Before(token.AccessExpires) {
		return token.AccessToken, nil
	}
	refreshed, err := m.refreshLocked(ctx, token)
	if err != nil {
		return "", err
	}
	return refreshed.AccessToken, nil
}

// ForceRefresh renews the grant regardless of the cached expiry. It satisfies
// cloudreve.TokenSource and is the recovery path for a server-side revocation.
func (m *Manager) ForceRefresh(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	token, err := m.load(ctx)
	if err != nil {
		return "", err
	}
	refreshed, err := m.refreshLocked(ctx, token)
	if err != nil {
		return "", err
	}
	return refreshed.AccessToken, nil
}

// load returns the cached grant, reading from storage on first use. The caller
// must hold the mutex.
func (m *Manager) load(ctx context.Context) (*store.OAuthToken, error) {
	if m.loaded {
		if m.cached == nil {
			return nil, ErrNotConnected
		}
		return m.cached, nil
	}

	token, err := m.repo.Get(ctx)
	if errors.Is(err, store.ErrNotFound) {
		m.loaded = true
		m.cached = nil
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	m.cached = token
	m.loaded = true
	return token, nil
}

// refreshLocked performs the refresh round trip and persists the rotated pair.
// The caller must hold the mutex.
func (m *Manager) refreshLocked(ctx context.Context, current *store.OAuthToken) (*store.OAuthToken, error) {
	if !time.Now().Before(current.RefreshExpires) {
		return nil, ErrRefreshExpired
	}

	refreshed, err := m.refresher.RefreshToken(ctx, current.RefreshToken)
	if err != nil {
		return nil, fmt.Errorf("tokens: refresh failed: %w", err)
	}

	updated := &store.OAuthToken{
		AccessToken:    refreshed.AccessToken,
		RefreshToken:   refreshed.RefreshToken,
		AccessExpires:  refreshed.AccessExpires,
		RefreshExpires: refreshed.RefreshExpires,
		AccountLabel:   current.AccountLabel,
		UpdatedAt:      time.Now().UTC(),
	}
	// Cloudreve may rotate only the access token; keep the working refresh
	// token rather than storing an empty one.
	if updated.RefreshToken == "" {
		updated.RefreshToken = current.RefreshToken
		updated.RefreshExpires = current.RefreshExpires
	}

	if err := m.repo.Save(ctx, updated); err != nil {
		return nil, err
	}
	m.cached = updated
	m.log.Info("access token refreshed",
		"access_expires", updated.AccessExpires,
		"refresh_expires", updated.RefreshExpires)
	return updated, nil
}

// Run drives proactive refreshes until the context is cancelled. It is meant to
// be started once in a goroutine at boot.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(m.opts.Interval)
	defer ticker.Stop()

	m.log.Info("token refresher started", "interval", m.opts.Interval, "skew", m.opts.Skew)
	for {
		select {
		case <-ctx.Done():
			m.log.Info("token refresher stopped")
			return
		case <-ticker.C:
			m.tick(ctx)
		}
	}
}

// tick refreshes ahead of the request path. It uses a wider margin than the
// request path so ordinary uploads virtually never pay for a refresh.
func (m *Manager) tick(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()

	token, err := m.load(ctx)
	if errors.Is(err, ErrNotConnected) {
		return
	}
	if err != nil {
		m.log.Error("token refresher could not read grant", "error", err)
		return
	}

	if remaining := time.Until(token.RefreshExpires); remaining < 7*24*time.Hour {
		m.log.Warn("refresh token nearing expiry, re-authorise soon",
			"expires_in", remaining.Truncate(time.Minute),
			"refresh_expires", token.RefreshExpires)
	}

	margin := m.opts.Skew + m.opts.Interval
	if time.Now().Add(margin).Before(token.AccessExpires) {
		return
	}
	if _, err := m.refreshLocked(ctx, token); err != nil {
		m.log.Error("proactive token refresh failed", "error", err)
	}
}
