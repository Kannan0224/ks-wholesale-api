package middleware

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/auth"
	"ks-wholesale-api/internal/models"
)

const (
	ContextUserIDKey      = "auth_user_id"
	ContextRoleKey        = "auth_role"
	ContextAccountTypeKey = "auth_account_type"
	ContextMerchantIDKey  = "auth_merchant_id"

	AccessCookieName  = "ks_access_token"
	RefreshCookieName = "ks_refresh_token"
)

func parseAllowedOrigins(allowedOrigins string) (allowAll bool, allowed map[string]struct{}) {
	allowed = make(map[string]struct{})
	for _, raw := range strings.Split(allowedOrigins, ",") {
		o := strings.TrimRight(strings.TrimSpace(raw), "/")
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		allowed[o] = struct{}{}
	}
	return allowAll, allowed
}

// CORS enforces a strict origin allowlist and never reflects wildcard origins with credentials.
func CORS(allowedOrigins string) gin.HandlerFunc {
	allowAll, allowed := parseAllowedOrigins(allowedOrigins)

	return func(c *gin.Context) {
		c.Header("Vary", "Origin")
		origin := strings.TrimRight(strings.TrimSpace(c.GetHeader("Origin")), "/")

		if origin != "" {
			if _, ok := allowed[origin]; ok {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Credentials", "true")
			} else if allowAll {
				c.Header("Access-Control-Allow-Origin", "*")
			}
		}

		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Requested-With")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Max-Age", "600")

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// OriginCSRFGuard protects cookie-authenticated mutating requests from cross-site CSRF submissions.
func OriginCSRFGuard(allowedOrigins string) gin.HandlerFunc {
	allowAll, allowed := parseAllowedOrigins(allowedOrigins)

	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}

		origin := strings.TrimRight(strings.TrimSpace(c.GetHeader("Origin")), "/")
		if origin != "" && !allowAll {
			if _, ok := allowed[origin]; !ok {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin not allowed"})
				return
			}
		}

		_, hasAccessCookie := c.Cookie(AccessCookieName)
		_, hasRefreshCookie := c.Cookie(RefreshCookieName)
		hasBearer := strings.HasPrefix(c.GetHeader("Authorization"), "Bearer ")
		if (hasAccessCookie == nil || hasRefreshCookie == nil) && !hasBearer {
			if c.GetHeader("X-Requested-With") != "XMLHttpRequest" {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "missing CSRF protection header"})
				return
			}
		}

		c.Next()
	}
}

// SecurityHeaders attaches defensive HTTP security headers appropriate for APIs and static uploads.
func SecurityHeaders(env string) gin.HandlerFunc {
	isProd := env == "production"
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Permissions-Policy", "geolocation=(), microphone=(), camera=()")

		if isProd || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
			c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}

		if strings.HasPrefix(c.Request.URL.Path, "/uploads/") {
			c.Header("Cross-Origin-Resource-Policy", "cross-origin")
		} else {
			c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		}

		c.Next()
	}
}

// NoCache prevents intermediaries and browsers from caching sensitive auth or admin responses.
func NoCache() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private")
		c.Header("Pragma", "no-cache")
		c.Next()
	}
}

// MaxBodyBytes bounds incoming request payloads to protect against OOM / body-flood DoS.
func MaxBodyBytes(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && limit > 0 {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// RequestTimeout attaches a bounded deadline to each request's context so slow dependencies fail cleanly.
func RequestTimeout(limit time.Duration) gin.HandlerFunc {
	if limit <= 0 {
		limit = 15 * time.Second
	}
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), limit)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// AccessLog emits concise request logs without leaking Authorization headers, OTPs, or request bodies.
func AccessLog(env string) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		method := c.Request.Method

		c.Next()

		status := c.Writer.Status()
		latency := time.Since(start)
		clientIP := ExtractClientIP(c, env)
		log.Printf("http method=%s path=%s status=%d latency=%s ip=%s", method, path, status, latency.Round(time.Millisecond), clientIP)
	}
}

func extractAccessToken(c *gin.Context) string {
	if cookieToken, err := c.Cookie(AccessCookieName); err == nil {
		if trimmed := strings.TrimSpace(cookieToken); trimmed != "" {
			return trimmed
		}
	}
	header := c.GetHeader("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	return ""
}

// AuthRequired enforces a valid JWT from the HttpOnly access cookie or Bearer header on protected endpoints.
func AuthRequired(jwtMgr *auth.JWTManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenStr := extractAccessToken(c)
		if tokenStr == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		claims, err := jwtMgr.VerifyToken(tokenStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired token"})
			return
		}
		c.Set(ContextUserIDKey, claims.UserID)
		c.Set(ContextRoleKey, claims.Role)
		c.Set(ContextAccountTypeKey, claims.AccountType)
		c.Set(ContextMerchantIDKey, claims.MerchantID)
		c.Next()
	}
}

// OptionalAuth resolves JWT identity when provided via cookie or Bearer header without rejecting guests.
func OptionalAuth(jwtMgr *auth.JWTManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		if tokenStr := extractAccessToken(c); tokenStr != "" {
			if claims, err := jwtMgr.VerifyToken(tokenStr); err == nil {
				c.Set(ContextUserIDKey, claims.UserID)
				c.Set(ContextRoleKey, claims.Role)
				c.Set(ContextAccountTypeKey, claims.AccountType)
				c.Set(ContextMerchantIDKey, claims.MerchantID)
			}
		}
		c.Next()
	}
}

// AdminRequired ensures the authenticated JWT carries admin role.
func AdminRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		roleVal, exists := c.Get(ContextRoleKey)
		if !exists {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		role, ok := roleVal.(models.UserRole)
		if !ok || role != models.RoleAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "admin access required"})
			return
		}
		c.Next()
	}
}
