package handlers

import (
	"math"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

// CartHandler manages persistent user shopping carts across sessions and devices.
type CartHandler struct {
	carts     repository.CartRepository
	products  repository.ProductRepository
	users     repository.UserRepository
	merchants repository.MerchantRepository
	offers    repository.OfferRepository
}

// NewCartHandler constructs a CartHandler backed by repositories.
func NewCartHandler(
	carts repository.CartRepository,
	products repository.ProductRepository,
	users repository.UserRepository,
	merchants repository.MerchantRepository,
	offers repository.OfferRepository,
) *CartHandler {
	return &CartHandler{
		carts:     carts,
		products:  products,
		users:     users,
		merchants: merchants,
		offers:    offers,
	}
}

type cartAddItemReq struct {
	ProductID string `json:"productId" binding:"required,max=64"`
	VariantID string `json:"variantId" binding:"max=64"`
	Qty       int    `json:"qty" binding:"required,gt=0,lte=10000"`
}

type cartUpdateItemReq struct {
	ProductID string `json:"productId" binding:"required,max=64"`
	VariantID string `json:"variantId" binding:"max=64"`
	Qty       int    `json:"qty" binding:"gte=0,lte=10000"`
}

type cartMergeItemReq struct {
	ProductID string `json:"productId" binding:"required,max=64"`
	VariantID string `json:"variantId" binding:"max=64"`
	Qty       int    `json:"qty" binding:"required,gt=0,lte=10000"`
}

type cartMergeReq struct {
	Items   []cartMergeItemReq `json:"items" binding:"max=100,dive"`
	Replace bool               `json:"replace"`
}

// GetCart returns the authenticated user's persisted cart with authoritative pricing and totals.
func (h *CartHandler) GetCart(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}
	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

// AddItem increments or inserts an item into the authenticated user's DB cart.
func (h *CartHandler) AddItem(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}

	var req cartAddItemReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cart item payload"})
		return
	}

	product, err := h.products.FindByID(strings.TrimSpace(req.ProductID))
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load product"})
		return
	}

	variantID, maxStock, foundVariant := resolveCartTarget(product, strings.TrimSpace(req.VariantID))
	if !foundVariant {
		c.JSON(http.StatusNotFound, gin.H{"error": "product variant not found"})
		return
	}
	if maxStock <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "product is out of stock"})
		return
	}

	if err := h.carts.AddOrIncrement(user.ID, product.ID, variantID, req.Qty, maxStock); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save cart item"})
		return
	}

	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

// UpdateItem sets exact quantity for an item (or removes it if qty <= 0).
func (h *CartHandler) UpdateItem(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}

	var req cartUpdateItemReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cart update payload"})
		return
	}

	productID := strings.TrimSpace(req.ProductID)
	variantID := strings.TrimSpace(req.VariantID)
	if req.Qty <= 0 {
		if err := h.carts.RemoveItem(user.ID, productID, variantID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove cart item"})
			return
		}
		cart, err := h.buildCartResponse(user)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"cart": cart})
		return
	}

	product, err := h.products.FindByID(productID)
	if err != nil {
		if err == repository.ErrNotFound {
			_ = h.carts.RemoveItem(user.ID, productID, variantID)
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load product"})
		return
	}

	resolvedVariantID, maxStock, foundVariant := resolveCartTarget(product, variantID)
	if !foundVariant {
		c.JSON(http.StatusNotFound, gin.H{"error": "product variant not found"})
		return
	}
	if maxStock <= 0 {
		_ = h.carts.RemoveItem(user.ID, product.ID, resolvedVariantID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "product is out of stock"})
		return
	}

	qty := req.Qty
	if qty > maxStock {
		qty = maxStock
	}
	if err := h.carts.UpsertItem(user.ID, product.ID, resolvedVariantID, qty); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update cart item"})
		return
	}

	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

// MergeCart merges guest localStorage items into the user's DB cart (or replaces when replace=true).
// Unavailable or out-of-stock products are skipped gracefully so sign-in never blocks.
func (h *CartHandler) MergeCart(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}

	var req cartMergeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cart merge payload"})
		return
	}

	productCache := make(map[string]models.Product)
	maxStockByKey := make(map[string]int)
	validItems := make([]models.CartItemRecord, 0, len(req.Items))

	for _, raw := range req.Items {
		pid := strings.TrimSpace(raw.ProductID)
		if pid == "" || raw.Qty <= 0 {
			continue
		}
		prod, cached := productCache[pid]
		if !cached {
			fetched, err := h.products.FindByID(pid)
			if err != nil {
				continue
			}
			prod = fetched
			productCache[pid] = prod
		}
		variantID, maxStock, foundVariant := resolveCartTarget(prod, strings.TrimSpace(raw.VariantID))
		if !foundVariant || maxStock <= 0 {
			continue
		}
		key := repository.CartLineKey(prod.ID, variantID)
		maxStockByKey[key] = maxStock
		validItems = append(validItems, models.CartItemRecord{
			UserID:    user.ID,
			ProductID: prod.ID,
			VariantID: variantID,
			Qty:       raw.Qty,
		})
	}

	if err := h.carts.MergeItems(user.ID, validItems, req.Replace, maxStockByKey); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to merge cart items"})
		return
	}

	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

// RemoveItem removes a single product/variant line from the authenticated user's DB cart.
func (h *CartHandler) RemoveItem(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}

	productID := strings.TrimSpace(c.Param("productId"))
	variantID := strings.TrimSpace(c.Query("variantId"))
	if productID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "productId is required"})
		return
	}

	if err := h.carts.RemoveItem(user.ID, productID, variantID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove cart item"})
		return
	}

	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

// ClearCart deletes all cart lines for the authenticated user.
func (h *CartHandler) ClearCart(c *gin.Context) {
	user, ok := h.authenticatedUser(c)
	if !ok {
		return
	}
	if err := h.carts.Clear(user.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to clear cart"})
		return
	}
	cart, err := h.buildCartResponse(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load cart"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cart": cart})
}

func (h *CartHandler) authenticatedUser(c *gin.Context) (models.User, bool) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authenticated user not found"})
		return models.User{}, false
	}
	return user, true
}

func resolveCartTarget(product models.Product, requestedVariantID string) (string, int, bool) {
	if len(product.Variants) == 0 {
		if requestedVariantID != "" {
			return "", 0, false
		}
		return "", product.StockQty, true
	}

	if requestedVariantID == "" {
		chosen, ok := product.FindVariant("")
		if !ok {
			return "", 0, false
		}
		return chosen.ID, chosen.StockQty, true
	}

	for _, v := range product.Variants {
		if v.ID == requestedVariantID {
			return v.ID, v.StockQty, true
		}
	}
	return "", 0, false
}

func (h *CartHandler) buildCartResponse(user models.User) (models.CartResponse, error) {
	resp := models.CartResponse{
		Items: make([]models.CartLineResponse, 0),
	}

	if user.AccountType == models.AccountTypeMerchant && user.MerchantID != "" {
		if merchant, err := h.merchants.FindByID(user.MerchantID); err == nil {
			avail := merchant.CreditLimit - merchant.OutstandingDebt
			if avail < 0 {
				avail = 0
			}
			resp.KhataAvailable = math.Round(avail*100) / 100
			if merchant.CreditLimit > 0 {
				pct := (merchant.OutstandingDebt / merchant.CreditLimit) * 100
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				resp.KhataUtilizationPct = math.Round(pct*10) / 10
			}
		}
	}

	rows, err := h.carts.ListByUser(user.ID)
	if err != nil {
		return resp, err
	}
	if len(rows) == 0 {
		return resp, nil
	}

	offers, err := h.offers.List(repository.OfferFilter{ActiveOnly: true})
	if err != nil {
		offers = nil
	}
	viewer := factory.ViewerContext{
		Authenticated: true,
		UserID:        user.ID,
		AccountType:   user.AccountType,
		MerchantID:    user.MerchantID,
	}

	var (
		itemCount int
		subtotal  float64
	)

	for _, rec := range rows {
		prod, err := h.products.FindByID(rec.ProductID)
		if err != nil {
			_ = h.carts.RemoveItem(user.ID, rec.ProductID, rec.VariantID)
			continue
		}
		resolved := factory.ResolveProductForViewer(prod, viewer, offers)

		var (
			variantID string
			sku       = resolved.SKU
			packUnit  = resolved.PackUnit
			rate      = resolved.SellingPrice
			mrp       = resolved.MRP
			stockQty  = resolved.StockQty
		)

		if len(resolved.Variants) > 0 {
			variant, found := resolved.FindVariant(rec.VariantID)
			if !found || (rec.VariantID != "" && variant.ID != rec.VariantID) {
				_ = h.carts.RemoveItem(user.ID, rec.ProductID, rec.VariantID)
				continue
			}
			variantID = variant.ID
			sku = variant.SKU
			packUnit = variant.PackUnit
			rate = variant.SellingPrice
			if rate == 0 {
				rate = variant.WholesaleRate
			}
			mrp = variant.MRP
			stockQty = variant.StockQty
		} else if rate == 0 {
			rate = resolved.WholesaleRate
		}

		if stockQty <= 0 {
			_ = h.carts.RemoveItem(user.ID, rec.ProductID, rec.VariantID)
			continue
		}

		qty := rec.Qty
		if qty > stockQty {
			qty = stockQty
			_ = h.carts.UpsertItem(user.ID, rec.ProductID, rec.VariantID, qty)
		}

		tierLabel := resolved.LabelText
		if tierLabel == "" {
			if resolved.IsSpecialOffer {
				tierLabel = "Merchant Rate"
			} else {
				tierLabel = "Offer Price"
			}
		}

		lineTotal := math.Round(float64(qty)*rate*100) / 100
		resp.Items = append(resp.Items, models.CartLineResponse{
			ProductID: resolved.ID,
			VariantID: variantID,
			SKU:       sku,
			NameEn:    resolved.NameEn,
			NameTa:    resolved.NameTa,
			Brand:     resolved.Brand,
			ImageURL:  resolved.ImageURL,
			PackUnit:  packUnit,
			Qty:       qty,
			Rate:      rate,
			MRP:       mrp,
			GstSlab:   resolved.GSTSlab,
			GstAmount: 0,
			LineTotal: lineTotal,
			TierLabel: tierLabel,
			HSN:       resolved.HSN,
		})

		itemCount += qty
		subtotal += lineTotal
	}

	subtotal = math.Round(subtotal*100) / 100
	deliveryFreight := 0.0
	if subtotal > 0 && subtotal < 999 {
		deliveryFreight = 49
	}
	resp.ItemCount = itemCount
	resp.Subtotal = subtotal
	resp.DeliveryFreight = deliveryFreight
	resp.Total = math.Round((subtotal+deliveryFreight)*100) / 100

	return resp, nil
}
