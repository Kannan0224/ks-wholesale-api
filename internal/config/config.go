package config

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config holds runtime settings for the API server.
type Config struct {
	Port              string
	Env               string
	JWTSecret         string
	JWTTTL            time.Duration
	RefreshTTL        time.Duration
	CORSOrigin        string
	UploadDir         string
	StoreType         string // "postgres", "neon", "memory", or "file"
	StoreFile         string
	DatabaseURL       string
	DatabaseDirectURL string
	ResendAPIKey      string
	EmailFrom         string
	AdminNotifyEmail  string
	RequestTimeout    time.Duration
	ShutdownTimeout   time.Duration
}

// Load reads configuration from environment variables (with local .env/.env.local/.env.production fallback for keys unset in OS env).
func Load() Config {
	env := strings.ToLower(strings.TrimSpace(getEnv("APP_ENV", "development")))
	if env == "production" {
		loadEnvFilesIfUnset(".env.production", ".env")
	} else {
		loadEnvFilesIfUnset(".env.local", ".env")
	}
	env = strings.ToLower(strings.TrimSpace(getEnv("APP_ENV", "development")))
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" && env != "production" {
		generated, err := RandomHex(32)
		if err != nil {
			log.Fatalf("failed to generate ephemeral development JWT secret: %v", err)
		}
		log.Println("[config] JWT_SECRET not set; using ephemeral per-process secret for non-production")
		secret = generated
	}

	ttl := 15 * time.Minute
	if rawTTL := strings.TrimSpace(os.Getenv("ACCESS_TOKEN_TTL")); rawTTL != "" {
		if parsed, err := time.ParseDuration(rawTTL); err == nil && parsed > 0 {
			ttl = parsed
		}
	} else if rawJWT := strings.TrimSpace(os.Getenv("JWT_TTL")); rawJWT != "" {
		if parsed, err := time.ParseDuration(rawJWT); err == nil && parsed > 0 {
			ttl = parsed
		}
	}

	refreshTTL := 30 * 24 * time.Hour
	if rawRefreshTTL := strings.TrimSpace(os.Getenv("REFRESH_TOKEN_TTL")); rawRefreshTTL != "" {
		if parsed, err := time.ParseDuration(rawRefreshTTL); err == nil && parsed > 0 {
			refreshTTL = parsed
		}
	}

	defaultCORS := "http://localhost:4200"
	if env == "production" {
		defaultCORS = ""
	}

	dbURL := getEnv("DATABASE_URL", "")
	dbDirect := getEnv("DATABASE_URL_UNPOOLED", dbURL)

	reqTimeout := 15 * time.Second
	if rawReqTO := strings.TrimSpace(os.Getenv("REQUEST_TIMEOUT")); rawReqTO != "" {
		if parsed, err := time.ParseDuration(rawReqTO); err == nil && parsed > 0 {
			reqTimeout = parsed
		}
	}

	resendAPIKey := getEnv("RESEND_API_KEY", "")
	emailFrom := getEnv("EMAIL_FROM", "")
	adminNotifyEmail := getEnv("ADMIN_NOTIFY_EMAIL", "")

	return Config{
		Port:              getEnv("PORT", "8080"),
		Env:               env,
		JWTSecret:         secret,
		JWTTTL:            ttl,
		RefreshTTL:        refreshTTL,
		CORSOrigin:        getEnv("CORS_ORIGIN", defaultCORS),
		UploadDir:         getEnv("UPLOAD_DIR", "uploads"),
		StoreType:         strings.ToLower(getEnv("STORE_TYPE", "postgres")),
		StoreFile:         getEnv("STORE_FILE", "data/store.json"),
		DatabaseURL:       dbURL,
		DatabaseDirectURL: dbDirect,
		ResendAPIKey:      resendAPIKey,
		EmailFrom:         emailFrom,
		AdminNotifyEmail:  adminNotifyEmail,
		RequestTimeout:    reqTimeout,
		ShutdownTimeout:   10 * time.Second,
	}
}

// ValidateForServer enforces strict security invariants before starting the HTTP server.
func (c Config) ValidateForServer() error {
	if c.Env == "production" {
		if len(c.JWTSecret) < 32 {
			return errors.New("JWT_SECRET must be set to at least 32 characters in production")
		}
		if strings.TrimSpace(c.CORSOrigin) == "" {
			return errors.New("CORS_ORIGIN must be set in production")
		}
		for _, origin := range strings.Split(c.CORSOrigin, ",") {
			if strings.TrimSpace(origin) == "*" {
				return errors.New("CORS_ORIGIN must not contain wildcard '*' in production")
			}
		}
	}
	if (c.StoreType == "postgres" || c.StoreType == "neon" || c.StoreType == "") && strings.TrimSpace(c.DatabaseURL) == "" && strings.TrimSpace(c.DatabaseDirectURL) == "" {
		return errors.New("DATABASE_URL must be set when STORE_TYPE=postgres")
	}
	if c.JWTSecret == "" {
		return errors.New("JWT_SECRET must not be empty")
	}
	return nil
}

func loadEnvFilesIfUnset(names ...string) {
	dir, _ := os.Getwd()
	for _, name := range names {
		var clean string
		cur := dir
		for i := 0; i < 5 && cur != ""; i++ {
			candidate := filepath.Join(cur, name)
			if _, err := os.Stat(candidate); err == nil {
				clean = filepath.Clean(candidate)
				break
			}
			if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
		if clean == "" {
			clean = filepath.Clean(name)
		}
		f, err := os.Open(clean)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key := strings.TrimSpace(k)
			if key == "" {
				continue
			}
			if _, exists := os.LookupEnv(key); exists {
				continue
			}
			val := strings.TrimSpace(v)
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			_ = os.Setenv(key, val)
		}
		_ = f.Close()
	}
}

// RedactURI masks username/password credentials in database URIs before logging.
func RedactURI(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.UserPassword("***", "***")
	return u.String()
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// RandomHex generates cryptographically random hex bytes or returns an error.
func RandomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("crypto/rand failed: %w", err)
	}
	return hex.EncodeToString(b), nil
}
