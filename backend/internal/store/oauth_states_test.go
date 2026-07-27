package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestOAuthStateRoundTrip(t *testing.T) {
	db, _ := newTestStore(t)
	ctx := context.Background()

	if err := db.OAuthStates.Create(ctx, "state-1", "verifier-1", time.Minute); err != nil {
		t.Fatalf("create: %v", err)
	}

	verifier, err := db.OAuthStates.Consume(ctx, "state-1")
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if verifier != "verifier-1" {
		t.Fatalf("got verifier %q, want verifier-1", verifier)
	}
}

// The reason this table exists: air, a deploy or a crash between the consent
// redirect and the callback must not throw away a valid authorisation.
func TestOAuthStateSurvivesAProcessRestart(t *testing.T) {
	db, path := newTestStore(t)
	ctx := context.Background()

	if err := db.OAuthStates.Create(ctx, "state-restart", "verifier-restart", time.Minute); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Close and reopen, standing in for the process going away and coming back.
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	verifier, err := reopened.OAuthStates.Consume(ctx, "state-restart")
	if err != nil {
		t.Fatalf("a pending authorisation must survive a restart, got: %v", err)
	}
	if verifier != "verifier-restart" {
		t.Fatalf("got verifier %q, want verifier-restart", verifier)
	}
}

func TestOAuthStateIsSingleUse(t *testing.T) {
	db, _ := newTestStore(t)
	ctx := context.Background()

	if err := db.OAuthStates.Create(ctx, "state-replay", "verifier", time.Minute); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := db.OAuthStates.Consume(ctx, "state-replay"); err != nil {
		t.Fatalf("first consume: %v", err)
	}

	if _, err := db.OAuthStates.Consume(ctx, "state-replay"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a replayed state must be rejected, got %v", err)
	}
}

func TestOAuthStateRejectsUnknownAndExpired(t *testing.T) {
	db, _ := newTestStore(t)
	ctx := context.Background()

	if _, err := db.OAuthStates.Consume(ctx, "never-issued"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown state should be ErrNotFound, got %v", err)
	}

	// A negative TTL is already expired.
	if err := db.OAuthStates.Create(ctx, "state-old", "verifier", -time.Minute); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := db.OAuthStates.Consume(ctx, "state-old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired state should be ErrNotFound, got %v", err)
	}
}

func TestDeleteExpiredLeavesLiveAttempts(t *testing.T) {
	db, _ := newTestStore(t)
	ctx := context.Background()

	if err := db.OAuthStates.Create(ctx, "live", "v1", time.Minute); err != nil {
		t.Fatalf("create live: %v", err)
	}
	if err := db.OAuthStates.Create(ctx, "stale", "v2", -time.Minute); err != nil {
		t.Fatalf("create stale: %v", err)
	}

	if err := db.OAuthStates.DeleteExpired(ctx); err != nil {
		t.Fatalf("delete expired: %v", err)
	}

	if _, err := db.OAuthStates.Consume(ctx, "live"); err != nil {
		t.Fatalf("a live attempt must be kept, got %v", err)
	}
	if _, err := db.OAuthStates.Consume(ctx, "stale"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stale attempt should be gone, got %v", err)
	}
}
