package middleware

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const maxRateBuckets = 10000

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
	allowed, _, _ := rl.AllowWithInfo(key)
	return allowed
}

// AllowWithInfo checks whether the key may proceed and returns remaining quota and retry delay.
func (rl *RateLimiter) AllowWithInfo(key string) (allowed bool, remaining int, retryAfter time.Duration) {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastSweepAt) >= rl.window || len(rl.buckets) > maxRateBuckets {
		for k, b := range rl.buckets {
			if now.After(b.resetAt) {
				delete(rl.buckets, k)
			}
		}
		if len(rl.buckets) > maxRateBuckets {
			clear(rl.buckets)
		}
		rl.lastSweepAt = now
	}

	b, ok := rl.buckets[key]
	if !ok || now.After(b.resetAt) {
		rl.buckets[key] = rateBucket{count: 1, resetAt: now.Add(rl.window)}
		return true, max(0, rl.limit-1), 0
	}
	if b.count >= rl.limit {
		wait := time.Until(b.resetAt)
		if wait < time.Second {
			wait = time.Second
		}
		return false, 0, wait
	}
	b.count++
	rl.buckets[key] = b
	return true, max(0, rl.limit-b.count), 0
}

// LimitByIP enforces a per-client-IP rate limit on endpoints and sets rate-limit headers.
func (rl *RateLimiter) LimitByIP(env string) gin.HandlerFunc {
	return func(c *gin.Context) {
		rl.enforce(c, ExtractClientIP(c, env))
	}
}

// LimitWritesByIP enforces a stricter per-client-IP rate limit only on state-mutating HTTP methods.
func (rl *RateLimiter) LimitWritesByIP(env string) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		rl.enforce(c, ExtractClientIP(c, env))
	}
}

func (rl *RateLimiter) enforce(c *gin.Context, key string) {
	allowed, remaining, retryAfter := rl.AllowWithInfo(key)
	c.Header("X-RateLimit-Limit", strconv.Itoa(rl.limit))
	c.Header("X-RateLimit-Remaining", strconv.Itoa(remaining))
	if !allowed {
		sec := int(math.Ceil(retryAfter.Seconds()))
		if sec < 1 {
			sec = 1
		}
		c.Header("Retry-After", strconv.Itoa(sec))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":      "too many requests, please wait a moment and try again",
			"retryAfter": sec,
		})
		return
	}
	c.Next()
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
