package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type MerchantHandler struct {
	merchants repository.MerchantRepository
	users     repository.UserRepository
}

func NewMerchantHandler(merchants repository.MerchantRepository, users repository.UserRepository) *MerchantHandler {
	return &MerchantHandler{merchants: merchants, users: users}
}

func (h *MerchantHandler) List(c *gin.Context) {
	items, err := h.merchants.List(repository.MerchantFilter{
		Search: c.Query("q"),
		Status: c.DefaultQuery("status", "all"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load merchants"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

type createMerchantRequest struct {
	BusinessName string  `json:"businessName" binding:"required,min=2,max=100"`
	OwnerName    string  `json:"ownerName" binding:"required,min=2,max=80"`
	Phone        string  `json:"phone" binding:"required"`
	Email        string  `json:"email" binding:"max=120"`
	City         string  `json:"city" binding:"required"`
	CreditLimit  float64 `json:"creditLimit" binding:"gte=0"`
	OpeningDebt  float64 `json:"openingDebt" binding:"gte=0"`
	Notes        string  `json:"notes"`
}

func (h *MerchantHandler) Create(c *gin.Context) {
	adminID := c.GetString(middleware.ContextUserIDKey)
	var req createMerchantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "businessName, ownerName, phone, city, and non-negative creditLimit/openingDebt are required"})
		return
	}

	phone := normalizePhone(req.Phone)
	if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}

	var merchantEmail string
	if strings.TrimSpace(req.Email) != "" {
		parsed, ok := normalizeAndValidateEmail(req.Email)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid email address"})
			return
		}
		merchantEmail = parsed
	}

	var existingUser *models.User
	if h.users != nil {
		if u, uErr := h.users.FindByPhone(phone); uErr == nil {
			if u.Role == models.RoleAdmin {
				c.JSON(http.StatusConflict, gin.H{"error": "mobile number belongs to an admin account"})
				return
			}
			if u.AccountType == models.AccountTypeMerchant && u.MerchantID != "" {
				c.JSON(http.StatusConflict, gin.H{"error": "mobile number is already linked to a merchant account"})
				return
			}
			existingUser = &u
		}
	}

	created, err := h.merchants.CreateWithOpeningDebt(
		models.Merchant{
			BusinessName: strings.TrimSpace(req.BusinessName),
			OwnerName:    strings.TrimSpace(req.OwnerName),
			Phone:        phone,
			City:         strings.TrimSpace(req.City),
			CreditLimit:  req.CreditLimit,
			Status:       models.MerchantActive,
			Notes:        strings.TrimSpace(req.Notes),
		},
		req.OpeningDebt,
		strings.TrimSpace(req.Notes),
		adminID,
	)
	if err != nil {
		if err == repository.ErrAlreadyExists {
			c.JSON(http.StatusConflict, gin.H{"error": "a merchant with this mobile number already exists"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if h.users != nil {
		if existingUser != nil {
			existingUser.AccountType = models.AccountTypeMerchant
			existingUser.MerchantID = created.ID
			if merchantEmail != "" && strings.TrimSpace(existingUser.Email) == "" {
				existingUser.Email = merchantEmail
				existingUser.EmailVerified = true
			}
			_, _ = h.users.Update(*existingUser)
		} else {
			_, _ = h.users.Create(models.User{
				Name:           created.OwnerName,
				Phone:          created.Phone,
				Email:          merchantEmail,
				EmailVerified:  merchantEmail != "",
				Role:           models.RoleUser,
				AccountType:    models.AccountTypeMerchant,
				MerchantID:     created.ID,
				City:           created.City,
				Language:       "en",
				WhatsappAlerts: true,
			})
		}
	}
	c.JSON(http.StatusCreated, gin.H{"merchant": created})
}

type updateMerchantRequest struct {
	CreditLimit *float64               `json:"creditLimit"`
	Status      *models.MerchantStatus `json:"status"`
	Notes       *string                `json:"notes"`
}

func (h *MerchantHandler) Update(c *gin.Context) {
	merchant, err := h.merchants.FindByID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "merchant not found"})
		return
	}

	var req updateMerchantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid update payload"})
		return
	}
	if req.CreditLimit != nil && *req.CreditLimit >= 0 {
		merchant.CreditLimit = *req.CreditLimit
	}
	if req.Status != nil && (*req.Status == models.MerchantActive || *req.Status == models.MerchantSuspended) {
		merchant.Status = *req.Status
	}
	if req.Notes != nil {
		merchant.Notes = strings.TrimSpace(*req.Notes)
	}

	updated, err := h.merchants.Update(merchant)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update merchant"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"merchant": updated})
}

func (h *MerchantHandler) ListLedger(c *gin.Context) {
	entries, err := h.merchants.ListLedger(c.Param("id"))
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "merchant not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load ledger"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": entries})
}

type recordLedgerRequest struct {
	Type   models.LedgerEntryType `json:"type" binding:"required,oneof=debt payment"`
	Amount float64                `json:"amount" binding:"required,gt=0"`
	Note   string                 `json:"note"`
}

func (h *MerchantHandler) RecordLedgerEntry(c *gin.Context) {
	adminID := c.GetString(middleware.ContextUserIDKey)
	var req recordLedgerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type (debt|payment) and amount (>0) are required"})
		return
	}

	merchant, entry, err := h.merchants.RecordLedgerEntry(
		c.Param("id"),
		req.Type,
		req.Amount,
		strings.TrimSpace(req.Note),
		adminID,
	)
	if err != nil {
		switch err {
		case repository.ErrNotFound:
			c.JSON(http.StatusNotFound, gin.H{"error": "merchant not found"})
		case repository.ErrInvalidAmount, repository.ErrExceedsDebt:
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update merchant ledger"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"merchant": merchant,
		"entry":    entry,
	})
}

// MyProfile returns the signed-in merchant's credit summary and ledger entries.
func (h *MerchantHandler) MyProfile(c *gin.Context) {
	acctVal, _ := c.Get(middleware.ContextAccountTypeKey)
	acct, _ := acctVal.(models.AccountType)
	merchantID := c.GetString(middleware.ContextMerchantIDKey)
	if acct != models.AccountTypeMerchant || merchantID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "merchant account required"})
		return
	}

	merchant, err := h.merchants.FindByID(merchantID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "merchant profile not found"})
		return
	}
	ledger, err := h.merchants.ListLedger(merchantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load merchant ledger"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"merchant": buildMerchantSummary(merchant),
		"ledger":   ledger,
	})
}
