package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// OAuthStateRepo tracks in-flight authorisation attempts.
//
// The PKCE verifier is stored rather than kept in memory so that a restart
// between the consent redirect and the callback does not throw away a valid
// authorisation. The row is single use and short lived, and Consume deletes it
// in the same transaction that reads it, so a replayed callback finds nothing.
type OAuthStateRepo struct{ db *sql.DB }

// Create records a new attempt.
func (r *OAuthStateRepo) Create(ctx context.Context, state, verifier string, ttl time.Duration) error {
	const query = `
		INSERT INTO oauth_states (state, code_verifier, created_at, expires_at)
		VALUES (?, ?, ?, ?)`

	now := time.Now().UTC()
	if _, err := r.db.ExecContext(ctx, query, state, verifier, now, now.Add(ttl)); err != nil {
		return fmt.Errorf("store: create oauth state: %w", err)
	}
	return nil
}

// Consume returns the verifier for a state and deletes the row, so each state
// can be redeemed exactly once. It returns ErrNotFound for an unknown state and
// for one that has expired.
func (r *OAuthStateRepo) Consume(ctx context.Context, state string) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("store: begin oauth state read: %w", err)
	}
	defer tx.Rollback()

	var verifier string
	var expiresAt time.Time
	err = tx.QueryRowContext(ctx,
		`SELECT code_verifier, expires_at FROM oauth_states WHERE state = ?`, state,
	).Scan(&verifier, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: read oauth state: %w", err)
	}

	// Delete regardless of expiry: a spent or stale state must not linger.
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_states WHERE state = ?`, state); err != nil {
		return "", fmt.Errorf("store: consume oauth state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("store: commit oauth state: %w", err)
	}

	if time.Now().After(expiresAt) {
		return "", ErrNotFound
	}
	return verifier, nil
}

// DeleteExpired clears abandoned attempts.
func (r *OAuthStateRepo) DeleteExpired(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM oauth_states WHERE expires_at < ?`, time.Now().UTC()); err != nil {
		return fmt.Errorf("store: delete expired oauth states: %w", err)
	}
	return nil
}
