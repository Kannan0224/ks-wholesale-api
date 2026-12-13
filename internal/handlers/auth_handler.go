package handlers

import (
	"crypto/rand"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/auth"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

const maxOTPAttempts = 5

var phoneRegex = regexp.MustCompile(`^[6-9]\d{9}$`)

type AuthHandler struct {
	users     repository.UserRepository
	merchants repository.MerchantRepository
	addresses repository.AddressRepository
	jwtMgr    *auth.JWTManager
	env       string
}

func NewAuthHandler(
	users repository.UserRepository,
	merchants repository.MerchantRepository,
	addresses repository.AddressRepository,
	jwtMgr *auth.JWTManager,
	env string,
) *AuthHandler {
	return &AuthHandler{users: users, merchants: merchants, addresses: addresses, jwtMgr: jwtMgr, env: env}
}

type sendOTPRequest struct {
	Phone string `json:"phone" binding:"required"`
}

func (h *AuthHandler) SendOTP(c *gin.Context) {
	var req sendOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "phone is required"})
		return
	}
	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}

	code, err := randomSixDigits()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to generate otp"})
		return
	}
	if h.env != "production" {
		if phone == "9999999999" {
			code = "999999"
		} else if phone == "9876543210" {
			code = "123456"
		}
	}

	hashed := h.jwtMgr.HashOTP(phone, code)
	if err := h.users.SaveOTP(phone, hashed, time.Now().UTC().Add(5*time.Minute)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to issue otp"})
		return
	}

	if h.env != "production" {
		log.Printf("[OTP] %s -> %s", phone, code)
	}

	resp := gin.H{
		"sent":      true,
		"expiresIn": 300,
	}
	if h.env != "production" {
		resp["devOtp"] = code
	}
	c.JSON(http.StatusOK, resp)
}

type signupRequest struct {
	Name    string `json:"name" binding:"required,max=80"`
	Phone   string `json:"phone" binding:"required"`
	Email   string `json:"email" binding:"max=120"`
	Address string `json:"address" binding:"max=300"`
	City    string `json:"city" binding:"max=80"`
	State   string `json:"state" binding:"max=80"`
	Country string `json:"country" binding:"max=80"`
	Pincode string `json:"pincode" binding:"max=12"`
	OTP     string `json:"otp" binding:"required,len=6"`
}

func (h *AuthHandler) Signup(c *gin.Context) {
	var req signupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name, valid phone, and 6-digit OTP are required"})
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
	email := strings.TrimSpace(req.Email)
	if email != "" {
		if _, err := mail.ParseAddress(email); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid email address"})
			return
		}
	}

	if !h.verifyOTP(phone, req.OTP) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired OTP"})
		return
	}
	_ = h.users.DeleteOTP(phone)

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
			c.JSON(http.StatusConflict, gin.H{"error": "mobile number is already registered, please sign in"})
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

	token, err := h.jwtMgr.GenerateToken(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"user": user, "token": token})
}

type loginRequest struct {
	Phone string `json:"phone" binding:"required"`
	OTP   string `json:"otp" binding:"required,len=6"`
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "phone and 6-digit OTP are required"})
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

	var merchantSummary *models.MerchantSummary
	if user.AccountType == models.AccountTypeMerchant && user.MerchantID != "" && h.merchants != nil {
		m, mErr := h.merchants.FindByID(user.MerchantID)
		if mErr != nil {
			c.JSON(http.StatusForbidden, gin.H{"error": "linked merchant account not found"})
			return
		}
		if m.Status == models.MerchantSuspended {
			c.JSON(http.StatusForbidden, gin.H{"error": "merchant account is suspended, please contact support"})
			return
		}
		merchantSummary = buildMerchantSummary(m)
	}

	token, err := h.jwtMgr.GenerateToken(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}
	resp := gin.H{"user": user, "token": token}
	if merchantSummary != nil {
		resp["merchant"] = merchantSummary
	}
	c.JSON(http.StatusOK, resp)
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
	if h.env != "production" {
		if (phone == "9999999999" && auth.ConstantTimeEqual(otp, "999999")) ||
			(phone == "9876543210" && auth.ConstantTimeEqual(otp, "123456")) {
			return true
		}
	}

	rec, err := h.users.ClaimOTPAttempt(phone, maxOTPAttempts)
	if err != nil {
		return false
	}
	expectedHash := h.jwtMgr.HashOTP(phone, otp)
	return auth.ConstantTimeEqual(rec.Code, expectedHash)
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
