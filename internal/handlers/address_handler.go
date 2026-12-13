package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

const maxSavedAddressesPerUser = 10

type AddressHandler struct {
	addresses repository.AddressRepository
	users     repository.UserRepository
}

func NewAddressHandler(addresses repository.AddressRepository, users repository.UserRepository) *AddressHandler {
	return &AddressHandler{addresses: addresses, users: users}
}

type addressRequest struct {
	Label         string `json:"label" binding:"max=40"`
	RecipientName string `json:"recipientName" binding:"max=80"`
	Phone         string `json:"phone" binding:"max=20"`
	AddressLine   string `json:"addressLine" binding:"required,max=300"`
	City          string `json:"city" binding:"required,max=80"`
	State         string `json:"state" binding:"max=80"`
	Country       string `json:"country" binding:"max=80"`
	Pincode       string `json:"pincode" binding:"required,max=12"`
	IsDefault     bool   `json:"isDefault"`
}

func (h *AddressHandler) ListMyAddresses(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	items, err := h.addresses.ListByUser(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load saved addresses"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (h *AddressHandler) CreateAddress(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authenticated user not found"})
		return
	}

	var req addressRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "addressLine, city, and pincode are required"})
		return
	}

	addressLine := strings.TrimSpace(req.AddressLine)
	city := strings.TrimSpace(req.City)
	pincode := strings.TrimSpace(req.Pincode)
	if addressLine == "" || city == "" || len(pincode) < 4 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "valid addressLine, city, and pincode (min 4 characters) are required"})
		return
	}

	existing, err := h.addresses.ListByUser(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to verify saved addresses"})
		return
	}
	if len(existing) >= maxSavedAddressesPerUser {
		c.JSON(http.StatusBadRequest, gin.H{"error": "maximum of 10 saved addresses reached; delete an unused address first"})
		return
	}

	recipient := strings.TrimSpace(req.RecipientName)
	if recipient == "" {
		recipient = user.Name
	}
	phone := normalizePhone(req.Phone)
	if strings.TrimSpace(req.Phone) == "" {
		phone = user.Phone
	} else if !phoneRegex.MatchString(phone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
		return
	}

	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = "Home"
	}
	country := strings.TrimSpace(req.Country)
	if country == "" {
		country = "India"
	}

	created, err := h.addresses.Create(models.UserAddress{
		UserID:        userID,
		Label:         label,
		RecipientName: recipient,
		Phone:         phone,
		AddressLine:   addressLine,
		City:          city,
		State:         strings.TrimSpace(req.State),
		Country:       country,
		Pincode:       pincode,
		IsDefault:     req.IsDefault,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save address"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"address": created})
}

func (h *AddressHandler) UpdateAddress(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	id := c.Param("id")

	existing, err := h.addresses.FindByID(id, userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
		return
	}

	var req struct {
		Label         *string `json:"label"`
		RecipientName *string `json:"recipientName"`
		Phone         *string `json:"phone"`
		AddressLine   *string `json:"addressLine"`
		City          *string `json:"city"`
		State         *string `json:"state"`
		Country       *string `json:"country"`
		Pincode       *string `json:"pincode"`
		IsDefault     *bool   `json:"isDefault"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address update payload"})
		return
	}

	if req.Label != nil {
		if l := strings.TrimSpace(*req.Label); l != "" {
			existing.Label = l
		}
	}
	if req.RecipientName != nil {
		if r := strings.TrimSpace(*req.RecipientName); r != "" {
			existing.RecipientName = r
		}
	}
	if req.Phone != nil {
		p := normalizePhone(*req.Phone)
		if !phoneRegex.MatchString(p) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid 10-digit mobile number"})
			return
		}
		existing.Phone = p
	}
	if req.AddressLine != nil {
		a := strings.TrimSpace(*req.AddressLine)
		if a == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "addressLine cannot be empty"})
			return
		}
		existing.AddressLine = a
	}
	if req.City != nil {
		city := strings.TrimSpace(*req.City)
		if city == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "city cannot be empty"})
			return
		}
		existing.City = city
	}
	if req.State != nil {
		existing.State = strings.TrimSpace(*req.State)
	}
	if req.Country != nil {
		if country := strings.TrimSpace(*req.Country); country != "" {
			existing.Country = country
		}
	}
	if req.Pincode != nil {
		pin := strings.TrimSpace(*req.Pincode)
		if len(pin) < 4 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid pincode (min 4 characters)"})
			return
		}
		existing.Pincode = pin
	}
	if req.IsDefault != nil {
		existing.IsDefault = *req.IsDefault
	}

	updated, err := h.addresses.Update(existing)
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update address"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"address": updated})
}

func (h *AddressHandler) SetDefaultAddress(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	updated, err := h.addresses.SetDefault(c.Param("id"), userID)
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to set default address"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"address": updated})
}

func (h *AddressHandler) DeleteAddress(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	if err := h.addresses.Delete(c.Param("id"), userID); err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete address"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}
