// Package store owns all persistence. It wraps a single SQLite file that keeps
// the OAuth token for the service account, the mutable settings, the issued API
// keys and the record of every uploaded image.
//
// SQLite is used through a pure Go driver so the service builds and ships as a
// single static binary with no CGO toolchain.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned by every repository when a lookup misses.
var ErrNotFound = errors.New("store: not found")

// Store is the database handle plus the repositories built on top of it.
type Store struct {
	db *sql.DB

	Tokens      *TokenRepo
	Settings    *SettingsRepo
	APIKeys     *APIKeyRepo
	Uploads     *UploadRepo
	OAuthStates *OAuthStateRepo
}

// Open creates the database file and its parent directory when needed, applies
// migrations, and returns a ready to use Store.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("store: create data directory: %w", err)
		}
	}

	// WAL keeps the background token refresher from blocking request handlers,
	// and busy_timeout absorbs the brief contention that remains.
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open database: %w", err)
	}

	// SQLite serialises writers anyway; a small pool avoids lock churn.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping database: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}

	s := &Store{db: db}
	s.Tokens = &TokenRepo{db: db}
	s.Settings = &SettingsRepo{db: db}
	s.APIKeys = &APIKeyRepo{db: db}
	s.Uploads = &UploadRepo{db: db}
	s.OAuthStates = &OAuthStateRepo{db: db}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the raw handle for health checks.
func (s *Store) DB() *sql.DB { return s.db }
