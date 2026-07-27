package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// OAuthToken is the service account credential set. Exactly one row exists,
// which is what makes unattended long-term operation possible: an operator
// authorises once and the process keeps that single grant alive.
type OAuthToken struct {
	AccessToken    string    `json:"-"`
	RefreshToken   string    `json:"-"`
	AccessExpires  time.Time `json:"access_expires"`
	RefreshExpires time.Time `json:"refresh_expires"`
	AccountLabel   string    `json:"account_label"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TokenRepo persists the single OAuth grant.
type TokenRepo struct{ db *sql.DB }

// Get returns the stored token, or ErrNotFound when the service has never been
// connected to Cloudreve.
func (r *TokenRepo) Get(ctx context.Context) (*OAuthToken, error) {
	const query = `
		SELECT access_token, refresh_token, access_expires, refresh_expires, account_label, updated_at
		FROM oauth_tokens WHERE id = 1`

	var t OAuthToken
	err := r.db.QueryRowContext(ctx, query).Scan(
		&t.AccessToken, &t.RefreshToken, &t.AccessExpires,
		&t.RefreshExpires, &t.AccountLabel, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get oauth token: %w", err)
	}
	return &t, nil
}

// Save writes the token, replacing any previous grant.
func (r *TokenRepo) Save(ctx context.Context, t *OAuthToken) error {
	const query = `
		INSERT INTO oauth_tokens (id, access_token, refresh_token, access_expires, refresh_expires, account_label, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			access_token    = excluded.access_token,
			refresh_token   = excluded.refresh_token,
			access_expires  = excluded.access_expires,
			refresh_expires = excluded.refresh_expires,
			account_label   = excluded.account_label,
			updated_at      = excluded.updated_at`

	_, err := r.db.ExecContext(ctx, query,
		t.AccessToken, t.RefreshToken, t.AccessExpires,
		t.RefreshExpires, t.AccountLabel, time.Now().UTC(),
	)
	if err != nil {
		return fmt.Errorf("store: save oauth token: %w", err)
	}
	return nil
}

// Delete removes the grant, disconnecting the service from Cloudreve.
func (r *TokenRepo) Delete(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE id = 1`); err != nil {
		return fmt.Errorf("store: delete oauth token: %w", err)
	}
	return nil
}
