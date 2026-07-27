package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Setting keys. These are the values an operator can change from the admin UI
// without redeploying; config.go supplies their initial values.
const (
	KeyUploadBaseURI       = "upload.base_uri"
	KeyUploadPolicyID      = "upload.policy_id"
	KeyUploadMaxSize       = "upload.max_size_bytes"
	KeyUploadAllowedMIME   = "upload.allowed_mime"
	KeyUploadFilenameMode  = "upload.filename_strategy"
	KeyUploadDateSubfolder = "upload.date_subfolder"
)

// SettingsRepo is a small key/value table for mutable configuration.
type SettingsRepo struct{ db *sql.DB }

// All returns every stored setting.
func (r *SettingsRepo) All(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("store: list settings: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("store: scan setting: %w", err)
		}
		out[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate settings: %w", err)
	}
	return out, nil
}

// Put writes a batch of settings in one transaction.
func (r *SettingsRepo) Put(ctx context.Context, values map[string]string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin settings write: %w", err)
	}
	defer tx.Rollback()

	const query = `
		INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`

	now := time.Now().UTC()
	for key, value := range values {
		if _, err := tx.ExecContext(ctx, query, key, value, now); err != nil {
			return fmt.Errorf("store: write setting %q: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit settings: %w", err)
	}
	return nil
}

// PutMissing seeds defaults without overwriting operator changes.
func (r *SettingsRepo) PutMissing(ctx context.Context, values map[string]string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin settings seed: %w", err)
	}
	defer tx.Rollback()

	const query = `INSERT OR IGNORE INTO settings (key, value, updated_at) VALUES (?, ?, ?)`
	now := time.Now().UTC()
	for key, value := range values {
		if _, err := tx.ExecContext(ctx, query, key, value, now); err != nil {
			return fmt.Errorf("store: seed setting %q: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit settings seed: %w", err)
	}
	return nil
}
