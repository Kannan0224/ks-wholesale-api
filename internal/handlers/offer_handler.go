package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type OfferHandler struct {
	offers    repository.OfferRepository
	products  repository.ProductRepository
	merchants repository.MerchantRepository
	users     repository.UserRepository
}

func NewOfferHandler(
	offers repository.OfferRepository,
	products repository.ProductRepository,
	merchants repository.MerchantRepository,
	users repository.UserRepository,
) *OfferHandler {
	return &OfferHandler{
		offers:    offers,
		products:  products,
		merchants: merchants,
		users:     users,
	}
}

func (h *OfferHandler) List(c *gin.Context) {
	items, err := h.offers.List(repository.OfferFilter{
		Scope:      c.DefaultQuery("scope", "all"),
		ProductID:  c.Query("productId"),
		TargetID:   c.Query("targetId"),
		ActiveOnly: c.Query("active") == "true",
		Search:     c.Query("q"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load special offers"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

type upsertOfferRequest struct {
	ProductID   string                  `json:"productId" binding:"required"`
	Scope       models.OfferScope       `json:"scope" binding:"required,oneof=global_user global_merchant specific_merchant specific_user"`
	TargetID    string                  `json:"targetId"`
	PricingMode models.OfferPricingMode `json:"pricingMode" binding:"required,oneof=fixed_price percent flat"`
	Value       float64                 `json:"value" binding:"required,gt=0"`
	MinQty      int                     `json:"minQty"`
	LabelText   string                  `json:"labelText" binding:"max=40"`
	LabelColor  models.LabelColor       `json:"labelColor"`
	Active      *bool                   `json:"active"`
	StartsAt    *time.Time              `json:"startsAt"`
	EndsAt      *time.Time              `json:"endsAt"`
}

func (h *OfferHandler) Create(c *gin.Context) {
	adminID := c.GetString(middleware.ContextUserIDKey)
	var req upsertOfferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "productId, scope, pricingMode, and positive value are required"})
		return
	}

	prod, err := h.products.FindByID(req.ProductID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
		return
	}

	if errMsg := validateOfferValue(prod.MRP, req.PricingMode, req.Value); errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	targetID := strings.TrimSpace(req.TargetID)
	targetLabel := ""
	switch req.Scope {
	case models.OfferScopeSpecificMerchant:
		if targetID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "targetId (merchantId) is required for specific_merchant offers"})
			return
		}
		m, mErr := h.merchants.FindByID(targetID)
		if mErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "target merchant not found"})
			return
		}
		targetLabel = m.BusinessName + " (" + m.Phone + ")"
	case models.OfferScopeSpecificUser:
		if targetID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "targetId (userId) is required for specific_user offers"})
			return
		}
		u, uErr := h.users.FindByID(targetID)
		if uErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "target user not found"})
			return
		}
		targetLabel = u.Name + " (" + u.Phone + ")"
	case models.OfferScopeGlobalMerchant:
		targetID = ""
		targetLabel = "All Merchants"
	case models.OfferScopeGlobalUser:
		targetID = ""
		targetLabel = "All Global Users"
	}

	if req.StartsAt != nil && req.EndsAt != nil && req.EndsAt.Before(*req.StartsAt) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "endsAt must be after startsAt"})
		return
	}

	active := true
	if req.Active != nil {
		active = *req.Active
	}
	minQty := req.MinQty
	if minQty < 1 {
		minQty = 1
	}
	labelColor := req.LabelColor
	if labelColor == "" {
		labelColor = models.LabelEmerald
	}

	saved, err := h.offers.Upsert(models.SpecialOffer{
		ProductID:   prod.ID,
		ProductName: prod.NameEn,
		Scope:       req.Scope,
		TargetID:    targetID,
		TargetLabel: targetLabel,
		PricingMode: req.PricingMode,
		Value:       req.Value,
		MinQty:      minQty,
		LabelText:   strings.TrimSpace(req.LabelText),
		LabelColor:  labelColor,
		Active:      active,
		StartsAt:    req.StartsAt,
		EndsAt:      req.EndsAt,
		CreatedBy:   adminID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save special offer"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"offer": saved})
}

type updateOfferRequest struct {
	PricingMode *models.OfferPricingMode `json:"pricingMode"`
	Value       *float64                 `json:"value"`
	MinQty      *int                     `json:"minQty"`
	LabelText   *string                  `json:"labelText"`
	LabelColor  *models.LabelColor       `json:"labelColor"`
	Active      *bool                    `json:"active"`
	StartsAt    *time.Time               `json:"startsAt"`
	EndsAt      *time.Time               `json:"endsAt"`
}

func (h *OfferHandler) Update(c *gin.Context) {
	existing, err := h.offers.FindByID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "special offer not found"})
		return
	}

	var req updateOfferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid offer update payload"})
		return
	}

	if req.PricingMode != nil {
		switch *req.PricingMode {
		case models.OfferModeFixedPrice, models.OfferModePercent, models.OfferModeFlat:
			existing.PricingMode = *req.PricingMode
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pricingMode"})
			return
		}
	}
	if req.Value != nil {
		if *req.Value <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "value must be greater than zero"})
			return
		}
		existing.Value = *req.Value
	}
	if prod, pErr := h.products.FindByID(existing.ProductID); pErr == nil {
		if errMsg := validateOfferValue(prod.MRP, existing.PricingMode, existing.Value); errMsg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
			return
		}
	}
	if req.MinQty != nil && *req.MinQty >= 1 {
		existing.MinQty = *req.MinQty
	}
	if req.LabelText != nil {
		trimmed := strings.TrimSpace(*req.LabelText)
		if len(trimmed) > 40 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "labelText must be 40 characters or fewer"})
			return
		}
		existing.LabelText = trimmed
	}
	if req.LabelColor != nil && *req.LabelColor != "" {
		existing.LabelColor = *req.LabelColor
	}
	if req.Active != nil {
		existing.Active = *req.Active
	}
	if req.StartsAt != nil {
		existing.StartsAt = req.StartsAt
	}
	if req.EndsAt != nil {
		existing.EndsAt = req.EndsAt
	}
	if existing.StartsAt != nil && existing.EndsAt != nil && existing.EndsAt.Before(*existing.StartsAt) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "endsAt must be after startsAt"})
		return
	}

	updated, err := h.offers.Update(existing)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update special offer"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"offer": updated})
}

func (h *OfferHandler) Delete(c *gin.Context) {
	if err := h.offers.Delete(c.Param("id")); err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "special offer not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete special offer"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (h *OfferHandler) ListUsers(c *gin.Context) {
	items, err := h.users.List(c.Query("q"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load users"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func validateOfferValue(mrp float64, mode models.OfferPricingMode, val float64) string {
	if val <= 0 {
		return "offer value must be greater than zero"
	}
	switch mode {
	case models.OfferModeFixedPrice:
		if val > mrp {
			return "fixed special price cannot exceed product MRP"
		}
	case models.OfferModePercent:
		if val > 95 {
			return "percentage discount cannot exceed 95%"
		}
	case models.OfferModeFlat:
		if val > mrp {
			return "flat discount cannot exceed product MRP"
		}
	}
	return ""
}
