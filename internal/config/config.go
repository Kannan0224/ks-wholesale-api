package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

const devJWTSecret = "ks-wholesale-dev-jwt-secret-change-me"

// Config holds runtime settings for the API server.
type Config struct {
	Port            string
	Env             string
	JWTSecret       string
	JWTTTL          time.Duration
	CORSOrigin      string
	UploadDir       string
	StoreType       string // "mongodb", "memory", or "file"
	StoreFile       string
	MongoURI        string
	MongoDB         string
	ShutdownTimeout time.Duration
}

// Load reads configuration from environment variables with safe defaults for local development.
func Load() Config {
	env := strings.ToLower(strings.TrimSpace(getEnv("APP_ENV", "development")))
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" && env != "production" {
		secret = devJWTSecret
	}

	ttl := 12 * time.Hour
	if rawTTL := strings.TrimSpace(os.Getenv("JWT_TTL")); rawTTL != "" {
		if parsed, err := time.ParseDuration(rawTTL); err == nil && parsed > 0 {
			ttl = parsed
		}
	}

	defaultCORS := "http://localhost:4200"
	if env == "production" {
		defaultCORS = ""
	}

	return Config{
		Port:            getEnv("PORT", "8080"),
		Env:             env,
		JWTSecret:       secret,
		JWTTTL:          ttl,
		CORSOrigin:      getEnv("CORS_ORIGIN", defaultCORS),
		UploadDir:       getEnv("UPLOAD_DIR", "uploads"),
		StoreType:       strings.ToLower(getEnv("STORE_TYPE", "mongodb")),
		StoreFile:       getEnv("STORE_FILE", "data/store.json"),
		MongoURI:        getEnv("MONGO_URI", "mongodb://localhost:27017"),
		MongoDB:         getEnv("MONGO_DB", "ks_store"),
		ShutdownTimeout: 10 * time.Second,
	}
}

// ValidateForServer enforces strict security invariants before starting the HTTP server.
func (c Config) ValidateForServer() error {
	if c.Env == "production" {
		if len(c.JWTSecret) < 32 {
			return errors.New("JWT_SECRET must be set to at least 32 characters in production")
		}
		if c.JWTSecret == devJWTSecret {
			return errors.New("JWT_SECRET must not use the development placeholder in production")
		}
		for _, origin := range strings.Split(c.CORSOrigin, ",") {
			if strings.TrimSpace(origin) == "*" {
				return errors.New("CORS_ORIGIN must not contain wildcard '*' in production")
			}
		}
		if (c.StoreType == "mongodb" || c.StoreType == "") && strings.TrimSpace(c.MongoURI) == "" {
			return errors.New("MONGO_URI must be set in production when STORE_TYPE=mongodb")
		}
	}
	if c.JWTSecret == "" {
		return errors.New("JWT_SECRET must not be empty")
	}
	return nil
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
