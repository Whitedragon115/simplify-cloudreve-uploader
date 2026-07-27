package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// APIKey is a credential for the machine-facing upload endpoint. Only the hash
// is stored, so a leaked database cannot be used to upload.
type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

// Active reports whether the key may still authenticate a request.
func (k *APIKey) Active() bool { return k.RevokedAt == nil }

// APIKeyRepo persists API keys.
type APIKeyRepo struct{ db *sql.DB }

// Create stores a new key. The caller hashes the secret and keeps the plaintext
// to show once.
func (r *APIKeyRepo) Create(ctx context.Context, k *APIKey, keyHash string) error {
	const query = `
		INSERT INTO api_keys (id, name, key_hash, key_prefix, created_at)
		VALUES (?, ?, ?, ?, ?)`

	if _, err := r.db.ExecContext(ctx, query, k.ID, k.Name, keyHash, k.KeyPrefix, k.CreatedAt); err != nil {
		return fmt.Errorf("store: create api key: %w", err)
	}
	return nil
}

// List returns every key, newest first.
func (r *APIKeyRepo) List(ctx context.Context) ([]APIKey, error) {
	const query = `
		SELECT id, name, key_prefix, created_at, last_used_at, revoked_at
		FROM api_keys ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("store: list api keys: %w", err)
	}
	defer rows.Close()

	keys := make([]APIKey, 0)
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt); err != nil {
			return nil, fmt.Errorf("store: scan api key: %w", err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate api keys: %w", err)
	}
	return keys, nil
}

// FindByHash resolves a presented key to its record.
func (r *APIKeyRepo) FindByHash(ctx context.Context, keyHash string) (*APIKey, error) {
	const query = `
		SELECT id, name, key_prefix, created_at, last_used_at, revoked_at
		FROM api_keys WHERE key_hash = ?`

	var k APIKey
	err := r.db.QueryRowContext(ctx, query, keyHash).Scan(
		&k.ID, &k.Name, &k.KeyPrefix, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: find api key: %w", err)
	}
	return &k, nil
}

// TouchLastUsed records that a key just authenticated a request.
func (r *APIKeyRepo) TouchLastUsed(ctx context.Context, id string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, time.Now().UTC(), id); err != nil {
		return fmt.Errorf("store: touch api key: %w", err)
	}
	return nil
}

// Delete removes a key permanently, including its audit trail. Revoke is the
// safer option; this exists for clearing out keys that were never really used.
func (r *APIKeyRepo) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete api key: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete api key: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Revoke disables a key without deleting its audit trail.
func (r *APIKeyRepo) Revoke(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, time.Now().UTC(), id)
	if err != nil {
		return fmt.Errorf("store: revoke api key: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: revoke api key: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}
