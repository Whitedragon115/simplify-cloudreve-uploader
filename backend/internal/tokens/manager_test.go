package tokens

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// fakeRefresher counts refreshes so tests can assert that concurrent callers
// collapse into a single upstream call.
type fakeRefresher struct {
	mu    sync.Mutex
	calls int
	err   error
	delay time.Duration
}

func (f *fakeRefresher) RefreshToken(_ context.Context, refresh string) (*cloudreve.RefreshedToken, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()

	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.err != nil {
		return nil, f.err
	}
	return &cloudreve.RefreshedToken{
		AccessToken:    "access-" + itoa(call),
		RefreshToken:   "refresh-" + itoa(call),
		AccessExpires:  time.Now().Add(time.Hour),
		RefreshExpires: time.Now().Add(90 * 24 * time.Hour),
	}, nil
}

func (f *fakeRefresher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func newTestManager(t *testing.T, refresher Refresher) (*Manager, *store.Store) {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return NewManager(db.Tokens, refresher, Options{Skew: time.Minute, Interval: time.Minute}), db
}

func TestAccessTokenWithoutGrantReportsNotConnected(t *testing.T) {
	mgr, _ := newTestManager(t, &fakeRefresher{})

	if _, err := mgr.AccessToken(context.Background()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestAccessTokenReturnsCachedTokenWhileFresh(t *testing.T) {
	refresher := &fakeRefresher{}
	mgr, _ := newTestManager(t, refresher)
	ctx := context.Background()

	storeGrant(t, mgr, "still-good", time.Now().Add(time.Hour))

	token, err := mgr.AccessToken(ctx)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	if token != "still-good" {
		t.Fatalf("want the cached token, got %q", token)
	}
	if refresher.callCount() != 0 {
		t.Fatalf("a fresh token must not trigger a refresh, got %d calls", refresher.callCount())
	}
}

func TestAccessTokenRefreshesInsideTheSkewWindow(t *testing.T) {
	refresher := &fakeRefresher{}
	mgr, db := newTestManager(t, refresher)
	ctx := context.Background()

	// Expires in 30s, which is inside the 1m skew.
	storeGrant(t, mgr, "nearly-stale", time.Now().Add(30*time.Second))

	token, err := mgr.AccessToken(ctx)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	if token != "access-1" {
		t.Fatalf("want the refreshed token, got %q", token)
	}

	// The rotated pair must be persisted, or a restart would replay a spent
	// refresh token.
	saved, err := db.Tokens.Get(ctx)
	if err != nil {
		t.Fatalf("read stored token: %v", err)
	}
	if saved.AccessToken != "access-1" || saved.RefreshToken != "refresh-1" {
		t.Fatalf("rotated pair was not persisted: %+v", saved)
	}
}

func TestConcurrentCallersTriggerOneRefresh(t *testing.T) {
	refresher := &fakeRefresher{delay: 20 * time.Millisecond}
	mgr, _ := newTestManager(t, refresher)

	storeGrant(t, mgr, "nearly-stale", time.Now().Add(time.Second))

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := mgr.AccessToken(context.Background()); err != nil {
				t.Errorf("access token: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := refresher.callCount(); got != 1 {
		t.Fatalf("want exactly one refresh for a burst of callers, got %d", got)
	}
}

func TestExpiredRefreshTokenIsNotRetried(t *testing.T) {
	refresher := &fakeRefresher{}
	mgr, _ := newTestManager(t, refresher)
	ctx := context.Background()

	grant := &store.OAuthToken{
		AccessToken:    "dead",
		RefreshToken:   "dead",
		AccessExpires:  time.Now().Add(-time.Hour),
		RefreshExpires: time.Now().Add(-time.Minute),
		UpdatedAt:      time.Now(),
	}
	if err := mgr.Store(ctx, grant); err != nil {
		t.Fatalf("store grant: %v", err)
	}

	if _, err := mgr.AccessToken(ctx); !errors.Is(err, ErrRefreshExpired) {
		t.Fatalf("want ErrRefreshExpired, got %v", err)
	}
	if refresher.callCount() != 0 {
		t.Fatal("an expired refresh token must not be sent upstream")
	}
}

func TestRefreshKeepsCurrentRefreshTokenWhenUpstreamOmitsIt(t *testing.T) {
	refresher := &partialRefresher{}
	mgr, db := newTestManager(t, refresher)
	ctx := context.Background()

	storeGrant(t, mgr, "nearly-stale", time.Now().Add(time.Second))

	if _, err := mgr.ForceRefresh(ctx); err != nil {
		t.Fatalf("force refresh: %v", err)
	}
	saved, err := db.Tokens.Get(ctx)
	if err != nil {
		t.Fatalf("read stored token: %v", err)
	}
	if saved.RefreshToken != "original-refresh" {
		t.Fatalf("the working refresh token must be kept, got %q", saved.RefreshToken)
	}
}

// partialRefresher mimics a server that rotates only the access token.
type partialRefresher struct{}

func (partialRefresher) RefreshToken(context.Context, string) (*cloudreve.RefreshedToken, error) {
	return &cloudreve.RefreshedToken{
		AccessToken:   "new-access",
		AccessExpires: time.Now().Add(time.Hour),
	}, nil
}

func storeGrant(t *testing.T, mgr *Manager, accessToken string, accessExpires time.Time) {
	t.Helper()

	err := mgr.Store(context.Background(), &store.OAuthToken{
		AccessToken:    accessToken,
		RefreshToken:   "original-refresh",
		AccessExpires:  accessExpires,
		RefreshExpires: time.Now().Add(90 * 24 * time.Hour),
		UpdatedAt:      time.Now(),
	})
	if err != nil {
		t.Fatalf("store grant: %v", err)
	}
}
