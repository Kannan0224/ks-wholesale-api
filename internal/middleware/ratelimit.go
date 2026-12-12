package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type rateBucket struct {
	count   int
	resetAt time.Time
}

// RateLimiter provides bounded, thread-safe fixed-window rate limiting per key.
type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]rateBucket
	limit       int
	window      time.Duration
	lastSweepAt time.Time
}

func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		buckets:     make(map[string]rateBucket),
		limit:       limit,
		window:      window,
		lastSweepAt: time.Now(),
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastSweepAt) >= rl.window {
		for k, b := range rl.buckets {
			if now.After(b.resetAt) {
				delete(rl.buckets, k)
			}
		}
		rl.lastSweepAt = now
	}

	b, ok := rl.buckets[key]
	if !ok || now.After(b.resetAt) {
		rl.buckets[key] = rateBucket{count: 1, resetAt: now.Add(rl.window)}
		return true
	}
	if b.count >= rl.limit {
		return false
	}
	b.count++
	rl.buckets[key] = b
	return true
}

// LimitByIP enforces a per-client-IP rate limit on sensitive endpoints.
func (rl *RateLimiter) LimitByIP(env string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := ExtractClientIP(c, env)
		if !rl.Allow(ip) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "too many requests, please wait a moment and try again",
			})
			return
		}
		c.Next()
	}
}

// ExtractClientIP extracts the client IP safely behind a reverse proxy or load balancer
// that appends the verified client IP at the end of X-Forwarded-For.
func ExtractClientIP(c *gin.Context, env string) string {
	if env == "production" {
		if xff := strings.TrimSpace(c.GetHeader("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if parsed := net.ParseIP(candidate); parsed != nil {
					return parsed.String()
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(c.Request.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return c.ClientIP()
}
