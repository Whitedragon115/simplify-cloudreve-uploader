package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/tokens"
)

// ErrUnknownState means the callback carried a state value this process never
// issued, or one that already expired. Both are treated as an attack.
var ErrUnknownState = errors.New("service: unrecognised or expired authorisation state")

// stateTTL bounds how long an authorisation attempt may stay open.
const stateTTL = 10 * time.Minute

// Connect drives the operator-facing OAuth flow that establishes the long-lived
// service account grant.
type Connect struct {
	client *cloudreve.Client
	cfg    config.CloudreveConfig
	tokens *tokens.Manager
	states *store.OAuthStateRepo
}

// NewConnect builds the OAuth connection service.
func NewConnect(
	client *cloudreve.Client,
	cfg config.CloudreveConfig,
	mgr *tokens.Manager,
	states *store.OAuthStateRepo,
) *Connect {
	return &Connect{client: client, cfg: cfg, tokens: mgr, states: states}
}

// AuthorizeURL starts an attempt and returns the consent URL to visit.
//
// The state and PKCE verifier are persisted rather than held in memory, so a
// restart between the redirect and the callback does not discard a valid
// authorisation. Rows are single use and expire after stateTTL.
func (c *Connect) AuthorizeURL(ctx context.Context) (string, string, error) {
	state, err := randomURLSafe(24)
	if err != nil {
		return "", "", err
	}
	verifier, err := randomURLSafe(48)
	if err != nil {
		return "", "", err
	}
	challenge := sha256.Sum256([]byte(verifier))

	// Opportunistic cleanup; a failure here must not block a new attempt.
	_ = c.states.DeleteExpired(ctx)

	if err := c.states.Create(ctx, state, verifier, stateTTL); err != nil {
		return "", "", err
	}

	url := c.client.AuthorizeURL(cloudreve.AuthorizeParams{
		ClientID:            c.cfg.ClientID,
		RedirectURI:         c.cfg.RedirectURI,
		Scopes:              c.cfg.Scopes,
		State:               state,
		CodeChallenge:       base64.RawURLEncoding.EncodeToString(challenge[:]),
		CodeChallengeMethod: "S256",
	})
	return url, state, nil
}

// Complete exchanges the callback code for tokens and stores the grant.
func (c *Connect) Complete(ctx context.Context, code, state string) (*tokens.Status, error) {
	verifier, err := c.states.Consume(ctx, state)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrUnknownState
	}
	if err != nil {
		return nil, err
	}
	if code == "" {
		return nil, ValidationError{Field: "code", Message: "authorisation code is missing"}
	}

	tokenSet, err := c.client.ExchangeCode(ctx, cloudreve.ExchangeParams{
		ClientID:     c.cfg.ClientID,
		ClientSecret: c.cfg.ClientSecret,
		Code:         code,
		CodeVerifier: verifier,
		RedirectURI:  c.cfg.RedirectURI,
	})
	if err != nil {
		return nil, fmt.Errorf("service: exchange authorisation code: %w", err)
	}

	now := time.Now().UTC()
	grant := &store.OAuthToken{
		AccessToken:    tokenSet.AccessToken,
		RefreshToken:   tokenSet.RefreshToken,
		AccessExpires:  tokenSet.AccessExpiry(now),
		RefreshExpires: tokenSet.RefreshExpiry(now),
		UpdatedAt:      now,
	}
	if err := c.tokens.Store(ctx, grant); err != nil {
		return nil, err
	}

	// Label the connection so the UI can show which account is in use. A
	// failure here is cosmetic and must not undo a working grant.
	if info, err := c.client.UserInfo(ctx); err == nil {
		grant.AccountLabel = info.Label()
		_ = c.tokens.Store(ctx, grant)
	}

	return c.tokens.Status(ctx)
}

// Status reports the current connection state.
func (c *Connect) Status(ctx context.Context) (*tokens.Status, error) {
	return c.tokens.Status(ctx)
}

// Refresh forces a token renewal, giving operators a way to verify the
// long-term refresh path without waiting for expiry.
func (c *Connect) Refresh(ctx context.Context) (*tokens.Status, error) {
	if _, err := c.tokens.ForceRefresh(ctx); err != nil {
		return nil, err
	}
	return c.tokens.Status(ctx)
}

// Disconnect drops the grant.
func (c *Connect) Disconnect(ctx context.Context) error {
	return c.tokens.Disconnect(ctx)
}

func randomURLSafe(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("service: generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
