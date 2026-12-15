package handlers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"math"
	"math/big"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"ks-wholesale-api/internal/auth"
	"ks-wholesale-api/internal/mailer"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

const (
	maxOTPAttempts = 5
	otpTTL         = 10 * time.Minute
	bcryptCost     = 12
)

var phoneRegex = regexp.MustCompile(`^[6-9]\d{9}$`)

type AuthHandler struct {
	users         repository.UserRepository
	refreshTokens repository.RefreshTokenRepository
	merchants     repository.MerchantRepository
	addresses     repository.AddressRepository
	mailer        mailer.Sender
	jwtMgr        *auth.JWTManager
	refreshTTL    time.Duration
	phoneLimit    *middleware.RateLimiter
	env           string
}

func NewAuthHandler(
	users repository.UserRepository,
	refreshTokens repository.RefreshTokenRepository,
	merchants repository.MerchantRepository,
	addresses repository.AddressRepository,
	mailSender mailer.Sender,
	jwtMgr *auth.JWTManager,
	refreshTTL time.Duration,
	env string,
) *AuthHandler {
	if refreshTTL <= 0 {
		refreshTTL = 30 * 24 * time.Hour
	}
	return &AuthHandler{
		users:         users,
		refreshTokens: refreshTokens,
		merchants:     merchants,
		addresses:     addresses,
		mailer:        mailSender,
		jwtMgr:        jwtMgr,
		refreshTTL:    refreshTTL,
		phoneLimit:    middleware.NewRateLimiter(5, 10*time.Minute),
		env:           env,
	}
}

type sendOTPRequest struct {
	Phone   string `json:"phone" binding:"required"`
	Email   string `json:"email" binding:"max=120"`
	Purpose string `json:"purpose" binding:"max=20"`
}

func (h *AuthHandler) SendOTP(c *gin.Context) {
	var req sendOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mobile number is required"})
		return
	}
	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}

	purpose := strings.ToLower(strings.TrimSpace(req.Purpose))
	if allowed, _, retryAfter := h.phoneLimit.AllowWithInfo(phone); !allowed {
		sec := int(math.Ceil(retryAfter.Seconds()))
		if sec < 1 {
			sec = 1
		}
		c.Header("Retry-After", strconv.Itoa(sec))
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":      "too many OTP requests for this mobile number, please wait before retrying",
			"retryAfter": sec,
		})
		return
	}

	existingUser, lookupErr := h.users.FindByPhone(phone)

	var targetEmail string
	switch purpose {
	case "signup":
		if lookupErr == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "mobile number is already registered, please sign in"})
			return
		}
		email, ok := normalizeAndValidateEmail(req.Email)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid Gmail / email address"})
			return
		}
		if _, err := h.users.FindByEmail(email); err == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "email address is already registered, please sign in"})
			return
		}
		targetEmail = email

	case "reset":
		if lookupErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "no account found for this mobile number"})
			return
		}
		if strings.TrimSpace(existingUser.Email) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "no email address is registered for this account"})
			return
		}
		targetEmail = strings.TrimSpace(existingUser.Email)

	case "login":
		if lookupErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "no account found for this mobile number, please sign up first"})
			return
		}
		if strings.TrimSpace(existingUser.Email) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "no email address is registered for this account"})
			return
		}
		targetEmail = strings.TrimSpace(existingUser.Email)

	default:
		purpose = "login"
		if lookupErr == nil && strings.TrimSpace(existingUser.Email) != "" {
			targetEmail = strings.TrimSpace(existingUser.Email)
		} else if strings.TrimSpace(req.Email) != "" {
			email, ok := normalizeAndValidateEmail(req.Email)
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid Gmail / email address"})
				return
			}
			targetEmail = email
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "email address is required"})
			return
		}
	}

	code, err := randomSixDigits()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to generate otp"})
		return
	}

	hashed := h.jwtMgr.HashOTP(phone, code)
	if err := h.users.SaveOTP(phone, hashed, time.Now().UTC().Add(otpTTL)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to issue otp"})
		return
	}

	if targetEmail != "" && h.mailer != nil {
		if err := h.mailer.SendOTP(targetEmail, code, purpose); err != nil {
			_ = h.users.DeleteOTP(phone)
			log.Printf("error sending OTP email to %s: %v", maskEmail(targetEmail), err)
			if os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
				c.JSON(http.StatusGatewayTimeout, gin.H{"error": "email service timed out, please try again shortly"})
				return
			}
			c.JSON(http.StatusBadGateway, gin.H{"error": "unable to send OTP email, please try again"})
			return
		}
	} else if h.env != "production" {
		log.Printf("[OTP] %s -> %s", phone, code)
	}

	resp := gin.H{
		"sent":      true,
		"expiresIn": int(otpTTL.Seconds()),
	}
	if targetEmail != "" {
		resp["delivery"] = "email"
		resp["maskedEmail"] = maskEmail(targetEmail)
	}
	c.JSON(http.StatusOK, resp)
}

type signupRequest struct {
	Name     string `json:"name" binding:"required,max=80"`
	Phone    string `json:"phone" binding:"required"`
	Email    string `json:"email" binding:"required,max=120"`
	Password string `json:"password" binding:"required,max=72"`
	Address  string `json:"address" binding:"max=300"`
	City     string `json:"city" binding:"max=80"`
	State    string `json:"state" binding:"max=80"`
	Country  string `json:"country" binding:"max=80"`
	Pincode  string `json:"pincode" binding:"max=12"`
	OTP      string `json:"otp" binding:"required,len=6"`
}

func (h *AuthHandler) Signup(c *gin.Context) {
	var req signupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name, mobile, Gmail, password, and 6-digit OTP are required"})
		return
	}
	trimmedName := strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(trimmedName) < 4 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "full name must be at least 4 characters"})
		return
	}
	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}
	email, ok := normalizeAndValidateEmail(req.Email)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid Gmail / email address"})
		return
	}
	if errMsg := validatePassword(req.Password); errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	if !h.verifyOTP(phone, req.OTP) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired OTP"})
		return
	}
	_ = h.users.DeleteOTP(phone)

	if _, err := h.users.FindByEmail(email); err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "email address is already registered, please sign in"})
		return
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process password"})
		return
	}

	country := strings.TrimSpace(req.Country)
	if country == "" {
		country = "India"
	}
	pincode := strings.TrimSpace(req.Pincode)
	if pincode != "" && len(pincode) < 4 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid pincode / postal code"})
		return
	}

	// Self-signup always creates a standard customer account; role cannot be escalated.
	user, err := h.users.Create(models.User{
		Name:           trimmedName,
		Phone:          phone,
		Email:          email,
		EmailVerified:  true,
		PasswordHash:   string(pwHash),
		Role:           models.RoleUser,
		AccountType:    models.AccountTypeUser,
		Address:        strings.TrimSpace(req.Address),
		City:           strings.TrimSpace(req.City),
		State:          strings.TrimSpace(req.State),
		Country:        country,
		Pincode:        pincode,
		Language:       "en",
		WhatsappAlerts: true,
	})
	if err != nil {
		if err == repository.ErrAlreadyExists {
			c.JSON(http.StatusConflict, gin.H{"error": "mobile number or email is already registered, please sign in"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create account"})
		return
	}

	if h.addresses != nil && (user.Address != "" || user.City != "") {
		addrLine := user.Address
		if addrLine == "" {
			addrLine = user.City
		}
		city := user.City
		if city == "" {
			city = "Madurai"
		}
		pin := user.Pincode
		if pin == "" {
			pin = "625001"
		}
		if _, addrErr := h.addresses.Create(models.UserAddress{
			UserID:        user.ID,
			Label:         "Primary",
			RecipientName: user.Name,
			Phone:         user.Phone,
			AddressLine:   addrLine,
			City:          city,
			State:         user.State,
			Country:       user.Country,
			Pincode:       pin,
			IsDefault:     true,
		}); addrErr != nil {
			log.Printf("warn: failed to seed initial address for user %s: %v", user.ID, addrErr)
		}
	}

	h.issueAuthResponseWithStatus(c, user, http.StatusCreated)
}

type loginRequest struct {
	Phone string `json:"phone" binding:"required"`
	OTP   string `json:"otp" binding:"required,len=6"`
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mobile number and 6-digit OTP are required"})
		return
	}
	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}
	if !h.verifyOTP(phone, req.OTP) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired OTP"})
		return
	}
	_ = h.users.DeleteOTP(phone)

	user, err := h.users.FindByPhone(phone)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "no account found for this phone, please sign up first"})
		return
	}

	h.issueAuthResponse(c, user)
}

type loginPasswordRequest struct {
	Identifier string `json:"identifier" binding:"required,max=120"`
	Password   string `json:"password" binding:"required,max=72"`
}

func (h *AuthHandler) LoginWithPassword(c *gin.Context) {
	var req loginPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mobile number or email and password are required"})
		return
	}

	ident := strings.TrimSpace(req.Identifier)
	var (
		user models.User
		err  error
	)
	if strings.Contains(ident, "@") {
		email, ok := normalizeAndValidateEmail(ident)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid email address"})
			return
		}
		user, err = h.users.FindByEmail(email)
	} else {
		phone := normalizePhone(ident)
		if !phoneRegex.MatchString(phone) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number or email"})
			return
		}
		user, err = h.users.FindByPhone(phone)
	}

	if err != nil || user.PasswordHash == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid mobile/email or password"})
		return
	}

	if cmpErr := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); cmpErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid mobile/email or password"})
		return
	}

	h.issueAuthResponse(c, user)
}

type resetPasswordRequest struct {
	Phone       string `json:"phone" binding:"required"`
	OTP         string `json:"otp" binding:"required,len=6"`
	NewPassword string `json:"newPassword" binding:"required,max=72"`
}

func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req resetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mobile number, 6-digit OTP, and new password are required"})
		return
	}
	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}
	if errMsg := validatePassword(req.NewPassword); errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	if !h.verifyOTP(phone, req.OTP) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired OTP"})
		return
	}
	_ = h.users.DeleteOTP(phone)

	user, err := h.users.FindByPhone(phone)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "account not found"})
		return
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcryptCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update password"})
		return
	}
	if err := h.users.UpdatePassword(user.ID, string(pwHash)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save new password"})
		return
	}

	user.PasswordHash = string(pwHash)
	user.HasPassword = true
	h.issueAuthResponse(c, user)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" binding:"max=72"`
	NewPassword     string `json:"newPassword" binding:"required,max=72"`
}

func (h *AuthHandler) ChangePassword(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "new password is required"})
		return
	}
	if errMsg := validatePassword(req.NewPassword); errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	if user.PasswordHash != "" {
		if req.CurrentPassword == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "current password is required"})
			return
		}
		if cmpErr := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.CurrentPassword)); cmpErr != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "current password is incorrect"})
			return
		}
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcryptCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process password"})
		return
	}
	if err := h.users.UpdatePassword(user.ID, string(pwHash)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save password"})
		return
	}
	if h.refreshTokens != nil {
		_ = h.refreshTokens.RevokeAllForUser(user.ID)
	}
	c.JSON(http.StatusOK, gin.H{"updated": true})
}

func (h *AuthHandler) cookiePolicy(c *gin.Context) (secure bool, sameSite http.SameSite) {
	isHTTPS := c.Request.TLS != nil ||
		strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") ||
		h.env == "production"
	if isHTTPS {
		return true, http.SameSiteNoneMode
	}
	return false, http.SameSiteLaxMode
}

func (h *AuthHandler) setAuthCookies(c *gin.Context, accessJWT, refreshRaw string) {
	secure, sameSite := h.cookiePolicy(c)

	accessMaxAge := int(h.jwtMgr.TTL().Seconds())
	if accessMaxAge < 60 {
		accessMaxAge = 60
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.AccessCookieName,
		Value:    accessJWT,
		Path:     "/api/v1",
		MaxAge:   accessMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})

	if refreshRaw != "" {
		refreshMaxAge := int(h.refreshTTL.Seconds())
		if refreshMaxAge < 60 {
			refreshMaxAge = 60
		}
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     middleware.RefreshCookieName,
			Value:    refreshRaw,
			Path:     "/api/v1/auth",
			MaxAge:   refreshMaxAge,
			HttpOnly: true,
			Secure:   secure,
			SameSite: sameSite,
		})
	}
}

func (h *AuthHandler) clearAuthCookies(c *gin.Context) {
	secure, sameSite := h.cookiePolicy(c)
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.AccessCookieName,
		Value:    "",
		Path:     "/api/v1",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.RefreshCookieName,
		Value:    "",
		Path:     "/api/v1/auth",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})
}

func (h *AuthHandler) loadActiveMerchantSummary(user models.User) (*models.MerchantSummary, int, string) {
	if user.AccountType == models.AccountTypeMerchant && user.MerchantID != "" && h.merchants != nil {
		m, mErr := h.merchants.FindByID(user.MerchantID)
		if mErr != nil {
			return nil, http.StatusForbidden, "linked merchant account not found"
		}
		if m.Status == models.MerchantSuspended {
			return nil, http.StatusForbidden, "merchant account is suspended, please contact support"
		}
		return buildMerchantSummary(m), 0, ""
	}
	return nil, 0, ""
}

func (h *AuthHandler) issueAuthResponse(c *gin.Context, user models.User) {
	h.issueAuthResponseWithStatus(c, user, http.StatusOK)
}

func (h *AuthHandler) issueAuthResponseWithStatus(c *gin.Context, user models.User, status int) {
	merchantSummary, errStatus, errMsg := h.loadActiveMerchantSummary(user)
	if errStatus != 0 {
		c.JSON(errStatus, gin.H{"error": errMsg})
		return
	}

	accessToken, err := h.jwtMgr.GenerateToken(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	var refreshRaw string
	if h.refreshTokens != nil {
		raw, rErr := auth.GenerateOpaqueToken()
		if rErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create refresh session"})
			return
		}
		rec := repository.RefreshTokenRecord{
			UserID:    user.ID,
			TokenHash: h.jwtMgr.HashRefreshToken(raw),
			ExpiresAt: time.Now().UTC().Add(h.refreshTTL),
		}
		if err := h.refreshTokens.Create(rec); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to persist refresh session"})
			return
		}
		refreshRaw = raw
	}

	h.setAuthCookies(c, accessToken, refreshRaw)

	resp := gin.H{"user": user}
	if merchantSummary != nil {
		resp["merchant"] = merchantSummary
	}
	c.JSON(status, resp)
}

func (h *AuthHandler) rotateRefreshSession(c *gin.Context) (models.User, *models.MerchantSummary, int, string) {
	rawRefresh, err := c.Cookie(middleware.RefreshCookieName)
	rawRefresh = strings.TrimSpace(rawRefresh)
	if err != nil || rawRefresh == "" || h.refreshTokens == nil {
		return models.User{}, nil, http.StatusUnauthorized, "refresh session missing"
	}

	hash := h.jwtMgr.HashRefreshToken(rawRefresh)
	rec, err := h.refreshTokens.FindByTokenHash(hash)
	if err != nil {
		return models.User{}, nil, http.StatusUnauthorized, "invalid refresh session"
	}
	if rec.RevokedAt != nil {
		// Token reuse detected — revoke the entire session family to contain theft.
		_ = h.refreshTokens.RevokeFamily(rec.FamilyID)
		return models.User{}, nil, http.StatusUnauthorized, "refresh session revoked"
	}
	if !rec.ExpiresAt.After(time.Now().UTC()) {
		return models.User{}, nil, http.StatusUnauthorized, "refresh session expired"
	}

	user, err := h.users.FindByID(rec.UserID)
	if err != nil {
		_ = h.refreshTokens.RevokeFamily(rec.FamilyID)
		return models.User{}, nil, http.StatusUnauthorized, "account not found"
	}

	merchantSummary, errStatus, errMsg := h.loadActiveMerchantSummary(user)
	if errStatus != 0 {
		_ = h.refreshTokens.RevokeFamily(rec.FamilyID)
		return models.User{}, nil, errStatus, errMsg
	}

	nextRefreshRaw, err := auth.GenerateOpaqueToken()
	if err != nil {
		return models.User{}, nil, http.StatusInternalServerError, "failed to rotate refresh token"
	}
	replacement := repository.RefreshTokenRecord{
		UserID:    user.ID,
		FamilyID:  rec.FamilyID,
		TokenHash: h.jwtMgr.HashRefreshToken(nextRefreshRaw),
		ExpiresAt: time.Now().UTC().Add(h.refreshTTL),
	}
	if err := h.refreshTokens.Rotate(rec.ID, replacement); err != nil {
		_ = h.refreshTokens.RevokeFamily(rec.FamilyID)
		return models.User{}, nil, http.StatusUnauthorized, "refresh session could not be rotated"
	}

	accessToken, err := h.jwtMgr.GenerateToken(user)
	if err != nil {
		return models.User{}, nil, http.StatusInternalServerError, "failed to generate access token"
	}

	h.setAuthCookies(c, accessToken, nextRefreshRaw)
	return user, merchantSummary, 0, ""
}

// Refresh rotates the HttpOnly refresh cookie and issues a fresh short-lived access cookie.
func (h *AuthHandler) Refresh(c *gin.Context) {
	user, merchantSummary, errStatus, errMsg := h.rotateRefreshSession(c)
	if errStatus != 0 {
		if errStatus == http.StatusUnauthorized || errStatus == http.StatusForbidden {
			h.clearAuthCookies(c)
		}
		c.JSON(errStatus, gin.H{"error": errMsg})
		return
	}

	resp := gin.H{"user": user}
	if merchantSummary != nil {
		resp["merchant"] = merchantSummary
	}
	c.JSON(http.StatusOK, resp)
}

// Session silently restores an active user session on browser refresh (falling back to refresh cookie rotation).
func (h *AuthHandler) Session(c *gin.Context) {
	if accessCookie, err := c.Cookie(middleware.AccessCookieName); err == nil {
		if trimmed := strings.TrimSpace(accessCookie); trimmed != "" {
			if claims, vErr := h.jwtMgr.VerifyToken(trimmed); vErr == nil {
				if user, uErr := h.users.FindByID(claims.UserID); uErr == nil {
					merchantSummary, errStatus, _ := h.loadActiveMerchantSummary(user)
					if errStatus == 0 {
						resp := gin.H{"authenticated": true, "user": user}
						if merchantSummary != nil {
							resp["merchant"] = merchantSummary
						}
						c.JSON(http.StatusOK, resp)
						return
					}
				}
			}
		}
	}

	user, merchantSummary, errStatus, _ := h.rotateRefreshSession(c)
	if errStatus != 0 {
		h.clearAuthCookies(c)
		c.JSON(http.StatusOK, gin.H{"authenticated": false, "user": nil})
		return
	}

	resp := gin.H{"authenticated": true, "user": user}
	if merchantSummary != nil {
		resp["merchant"] = merchantSummary
	}
	c.JSON(http.StatusOK, resp)
}

// Logout revokes the current refresh token family and clears both HttpOnly auth cookies.
func (h *AuthHandler) Logout(c *gin.Context) {
	if rawRefresh, err := c.Cookie(middleware.RefreshCookieName); err == nil {
		if trimmed := strings.TrimSpace(rawRefresh); trimmed != "" && h.refreshTokens != nil {
			hash := h.jwtMgr.HashRefreshToken(trimmed)
			if rec, fErr := h.refreshTokens.FindByTokenHash(hash); fErr == nil {
				_ = h.refreshTokens.RevokeFamily(rec.FamilyID)
			}
		}
	}
	h.clearAuthCookies(c)
	c.JSON(http.StatusOK, gin.H{"loggedOut": true})
}

func (h *AuthHandler) Me(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	resp := gin.H{"user": user}
	if user.AccountType == models.AccountTypeMerchant && user.MerchantID != "" && h.merchants != nil {
		if m, mErr := h.merchants.FindByID(user.MerchantID); mErr == nil {
			resp["merchant"] = buildMerchantSummary(m)
		}
	}
	c.JSON(http.StatusOK, resp)
}

type updateProfileRequest struct {
	Name           *string `json:"name"`
	City           *string `json:"city"`
	Language       *string `json:"language"`
	WhatsappAlerts *bool   `json:"whatsappAlerts"`
}

func (h *AuthHandler) UpdateMe(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	var req updateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid profile update payload"})
		return
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if len(trimmed) < 2 || len(trimmed) > 80 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name must be between 2 and 80 characters"})
			return
		}
		user.Name = trimmed
	}
	if req.City != nil {
		trimmedCity := strings.TrimSpace(*req.City)
		if len(trimmedCity) > 80 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "city must be 80 characters or fewer"})
			return
		}
		user.City = trimmedCity
	}
	if req.Language != nil && (*req.Language == "en" || *req.Language == "ta") {
		user.Language = *req.Language
	}
	if req.WhatsappAlerts != nil {
		user.WhatsappAlerts = *req.WhatsappAlerts
	}

	updated, err := h.users.Update(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update profile"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": updated})
}

func (h *AuthHandler) verifyOTP(phone, otp string) bool {
	rec, err := h.users.ClaimOTPAttempt(phone, maxOTPAttempts)
	if err != nil {
		return false
	}
	expectedHash := h.jwtMgr.HashOTP(phone, otp)
	return auth.ConstantTimeEqual(rec.Code, expectedHash)
}

func normalizeAndValidateEmail(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return "", false
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || parsed.Address != trimmed || !strings.Contains(trimmed, "@") {
		return "", false
	}
	return trimmed, true
}

func maskEmail(email string) string {
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return email
	}
	local, domain := parts[0], parts[1]
	if len(local) <= 2 {
		return local[:1] + "***@" + domain
	}
	return local[:2] + "***@" + domain
}

func validatePassword(pw string) string {
	if strings.TrimSpace(pw) == "" {
		return "password cannot be blank"
	}
	if utf8.RuneCountInString(pw) < 8 {
		return "password must be at least 8 characters"
	}
	if len([]byte(pw)) > 72 {
		return "password must be 72 bytes or fewer"
	}
	return ""
}

func normalizePhone(raw string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, raw)
	if len(digits) > 10 {
		digits = digits[len(digits)-10:]
	}
	return digits
}

func randomSixDigits() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", 100000+n.Int64()), nil
}

func buildMerchantSummary(m models.Merchant) *models.MerchantSummary {
	avail := m.CreditLimit - m.OutstandingDebt
	if avail < 0 {
		avail = 0
	}
	return &models.MerchantSummary{
		ID:              m.ID,
		BusinessName:    m.BusinessName,
		OwnerName:       m.OwnerName,
		CreditLimit:     m.CreditLimit,
		OutstandingDebt: m.OutstandingDebt,
		AvailableCredit: avail,
		Status:          m.Status,
	}
}
