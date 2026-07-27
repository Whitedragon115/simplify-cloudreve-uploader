package middleware

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/httpapi/response"
	"golang.org/x/time/rate"
)

// RateLimitConfig describes one bucket policy.
type RateLimitConfig struct {
	// RequestsPerSecond is the sustained rate.
	RequestsPerSecond float64
	// Burst is how many requests may arrive at once.
	Burst int
}

// keyFunc decides which bucket a request belongs to.
type keyFunc func(*gin.Context) string

// limiterSet is a map of buckets with idle eviction, so a long-running process
// does not accumulate one limiter per client address forever.
type limiterSet struct {
	mu       sync.Mutex
	entries  map[string]*limiterEntry
	cfg      RateLimitConfig
	lastGC   time.Time
	idleFor  time.Duration
	gcPeriod time.Duration
}

type limiterEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

func newLimiterSet(cfg RateLimitConfig) *limiterSet {
	return &limiterSet{
		entries:  make(map[string]*limiterEntry),
		cfg:      cfg,
		lastGC:   time.Now(),
		idleFor:  10 * time.Minute,
		gcPeriod: time.Minute,
	}
}

func (s *limiterSet) allow(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if now.Sub(s.lastGC) > s.gcPeriod {
		for k, entry := range s.entries {
			if now.Sub(entry.lastSeen) > s.idleFor {
				delete(s.entries, k)
			}
		}
		s.lastGC = now
	}

	entry, ok := s.entries[key]
	if !ok {
		entry = &limiterEntry{limiter: rate.NewLimiter(rate.Limit(s.cfg.RequestsPerSecond), s.cfg.Burst)}
		s.entries[key] = entry
	}
	entry.lastSeen = now
	return entry.limiter.Allow()
}

// RateLimitByIP throttles per client address. It protects the login endpoint
// from credential stuffing.
func RateLimitByIP(cfg RateLimitConfig) gin.HandlerFunc {
	return rateLimit(cfg, func(c *gin.Context) string { return c.ClientIP() })
}

// RateLimitByAPIKey throttles per credential, falling back to the client
// address when the key is not yet resolved.
func RateLimitByAPIKey(cfg RateLimitConfig) gin.HandlerFunc {
	return rateLimit(cfg, func(c *gin.Context) string {
		if key := APIKeyFrom(c); key != nil {
			return "key:" + key.ID
		}
		return "ip:" + c.ClientIP()
	})
}

func rateLimit(cfg RateLimitConfig, key keyFunc) gin.HandlerFunc {
	set := newLimiterSet(cfg)
	return func(c *gin.Context) {
		if !set.allow(key(c)) {
			response.Fail(c, http.StatusTooManyRequests, response.CodeRateLimited,
				"too many requests, slow down and try again shortly")
			return
		}
		c.Next()
	}
}
