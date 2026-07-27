package store

import (
	"database/sql"
	"fmt"
)

// migrations are applied in order and recorded by index, so adding a new entry
// at the end is the only supported way to change the schema.
var migrations = []string{
	`CREATE TABLE IF NOT EXISTS oauth_tokens (
		id               INTEGER PRIMARY KEY CHECK (id = 1),
		access_token     TEXT    NOT NULL,
		refresh_token    TEXT    NOT NULL,
		access_expires   TIMESTAMP NOT NULL,
		refresh_expires  TIMESTAMP NOT NULL,
		account_label    TEXT    NOT NULL DEFAULT '',
		updated_at       TIMESTAMP NOT NULL
	)`,

	`CREATE TABLE IF NOT EXISTS settings (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,

	`CREATE TABLE IF NOT EXISTS api_keys (
		id           TEXT PRIMARY KEY,
		name         TEXT NOT NULL,
		key_hash     TEXT NOT NULL UNIQUE,
		key_prefix   TEXT NOT NULL,
		created_at   TIMESTAMP NOT NULL,
		last_used_at TIMESTAMP,
		revoked_at   TIMESTAMP
	)`,

	`CREATE TABLE IF NOT EXISTS uploads (
		id            TEXT PRIMARY KEY,
		file_name     TEXT NOT NULL,
		uri           TEXT NOT NULL,
		url           TEXT NOT NULL,
		mime_type     TEXT NOT NULL,
		size_bytes    INTEGER NOT NULL,
		source        TEXT NOT NULL,
		api_key_id    TEXT,
		created_at    TIMESTAMP NOT NULL
	)`,

	`CREATE INDEX IF NOT EXISTS idx_uploads_created_at ON uploads (created_at DESC)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_uploads_uri ON uploads (uri)`,

	// In-flight OAuth attempts. These outlive a process restart on purpose: a
	// deploy or a hot reload between the consent redirect and the callback
	// would otherwise reject a valid authorisation code.
	`CREATE TABLE IF NOT EXISTS oauth_states (
		state         TEXT PRIMARY KEY,
		code_verifier TEXT NOT NULL,
		created_at    TIMESTAMP NOT NULL,
		expires_at    TIMESTAMP NOT NULL
	)`,
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return fmt.Errorf("store: create migration table: %w", err)
	}

	var applied int
	// COALESCE turns the empty-table NULL into 0 so a fresh database starts at
	// version zero rather than failing the scan.
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&applied); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}

	for i := applied; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("store: begin migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: apply migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, i+1); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: record migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %d: %w", i+1, err)
		}
	}
	return nil
}
