package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"ks-wholesale-api/internal/models"
)

const tokenIssuer = "ks-wholesale-api"

var (
	ErrInvalidToken = errors.New("invalid or expired authentication token")
)

type Claims struct {
	UserID      string             `json:"uid"`
	Role        models.UserRole    `json:"role"`
	AccountType models.AccountType `json:"acct"`
	MerchantID  string             `json:"mid,omitempty"`
	Phone       string             `json:"phone"`
	jwt.RegisteredClaims
}

// JWTManager issues and validates HS256 JWT tokens and HMAC OTP hashes.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
}

func NewJWTManager(secret string, ttl time.Duration) *JWTManager {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &JWTManager{
		secret: []byte(secret),
		ttl:    ttl,
	}
}

func (m *JWTManager) GenerateToken(user models.User) (string, error) {
	now := time.Now().UTC()
	acct := user.AccountType
	if acct == "" {
		acct = models.AccountTypeUser
	}
	claims := Claims{
		UserID:      user.ID,
		Role:        user.Role,
		AccountType: acct,
		MerchantID:  user.MerchantID,
		Phone:       user.Phone,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   user.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(m.secret)
}

func (m *JWTManager) VerifyToken(tokenStr string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(
		tokenStr,
		&Claims{},
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, ErrInvalidToken
			}
			return m.secret, nil
		},
		jwt.WithIssuer(tokenIssuer),
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil || !token.Valid {
		return nil, ErrInvalidToken
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || claims.UserID == "" {
		return nil, ErrInvalidToken
	}
	if claims.Role != models.RoleUser && claims.Role != models.RoleAdmin {
		return nil, ErrInvalidToken
	}
	if claims.AccountType == "" {
		claims.AccountType = models.AccountTypeUser
	}
	if claims.AccountType != models.AccountTypeUser && claims.AccountType != models.AccountTypeMerchant {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

func (m *JWTManager) TTL() time.Duration {
	return m.ttl
}

// GenerateOpaqueToken creates a 256-bit cryptographically random URL-safe refresh token.
func GenerateOpaqueToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashRefreshToken computes a domain-separated HMAC-SHA256 digest for storing refresh tokens safely.
func (m *JWTManager) HashRefreshToken(raw string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("ks-refresh-v1:"))
	mac.Write([]byte(raw))
	return hex.EncodeToString(mac.Sum(nil))
}

// HashOTP computes a domain-separated HMAC-SHA256 digest so OTPs are never stored in plaintext.
func (m *JWTManager) HashOTP(phone, code string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("ks-otp-v1:"))
	mac.Write([]byte(phone))
	mac.Write([]byte(":"))
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

// ConstantTimeEqual compares OTP or secret values safely against timing attacks.
func ConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
