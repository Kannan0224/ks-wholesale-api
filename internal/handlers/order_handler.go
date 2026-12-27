package handlers

import (
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/mailer"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

const (
	maxOrderLineItems = 100
	maxQtyPerLineItem = 10000
)

type OrderHandler struct {
	orders    repository.OrderRepository
	products  repository.ProductRepository
	users     repository.UserRepository
	merchants repository.MerchantRepository
	offers    repository.OfferRepository
	addresses repository.AddressRepository
	carts     repository.CartRepository
	notifier  *mailer.OrderNotifier
}

func NewOrderHandler(
	orders repository.OrderRepository,
	products repository.ProductRepository,
	users repository.UserRepository,
	merchants repository.MerchantRepository,
	offers repository.OfferRepository,
	addresses repository.AddressRepository,
	carts repository.CartRepository,
	notifier ...*mailer.OrderNotifier,
) *OrderHandler {
	var orderNotifier *mailer.OrderNotifier
	if len(notifier) > 0 {
		orderNotifier = notifier[0]
	}
	return &OrderHandler{
		orders:    orders,
		products:  products,
		users:     users,
		merchants: merchants,
		offers:    offers,
		addresses: addresses,
		carts:     carts,
		notifier:  orderNotifier,
	}
}

type placeOrderItemReq struct {
	ProductID string `json:"productId" binding:"required"`
	VariantID string `json:"variantId" binding:"max=64"`
	Qty       int    `json:"qty" binding:"required,gt=0,lte=10000"`
}

type placeOrderReq struct {
	Items           []placeOrderItemReq    `json:"items" binding:"required,min=1,max=100"`
	PaymentMode     string                 `json:"paymentMode" binding:"required,oneof=upi cod debt"`
	DispatchSlot    string                 `json:"dispatchSlot" binding:"max=100"`
	AddressID       string                 `json:"addressId" binding:"max=64"`
	DeliveryAddress models.DeliveryAddress `json:"deliveryAddress"`
}

// PlaceUserOrder places an authenticated user or merchant order using server-authoritative special offers and atomic stock reservation.
func (h *OrderHandler) PlaceUserOrder(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	user, err := h.users.FindByID(userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authenticated user not found"})
		return
	}

	var req placeOrderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "valid items and paymentMode (upi|cod|debt) are required"})
		return
	}

	buyerType := user.AccountType
	if buyerType == "" {
		buyerType = models.AccountTypeUser
	}

	var linkedMerchant *models.Merchant
	if buyerType == models.AccountTypeMerchant {
		if user.MerchantID == "" {
			c.JSON(http.StatusForbidden, gin.H{"error": "merchant profile is not linked"})
			return
		}
		m, mErr := h.merchants.FindByID(user.MerchantID)
		if mErr != nil {
			c.JSON(http.StatusForbidden, gin.H{"error": "linked merchant account not found"})
			return
		}
		if m.Status == models.MerchantSuspended {
			c.JSON(http.StatusForbidden, gin.H{"error": "merchant account is suspended, orders are disabled"})
			return
		}
		linkedMerchant = &m
	} else if req.PaymentMode == "debt" {
		c.JSON(http.StatusForbidden, gin.H{"error": "khata credit payment is available only for merchant accounts"})
		return
	}

	merged, err := mergeOrderItems(req.Items)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	lines, reserved, err := h.reserveOrderLines(merged)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var activeOffers []models.SpecialOffer
	if h.offers != nil {
		activeOffers, _ = h.offers.List(repository.OfferFilter{ActiveOnly: true})
	}
	viewer := factory.ViewerContext{
		Authenticated: true,
		UserID:        user.ID,
		AccountType:   buyerType,
		MerchantID:    user.MerchantID,
	}
	for i := range lines {
		preReserveStock := lines[i].Product.StockQty
		resolved := factory.ResolveProductForViewer(lines[i].Product, viewer, activeOffers)
		resolved.StockQty = preReserveStock
		lines[i].Product = resolved
	}

	addr := req.DeliveryAddress
	if req.AddressID != "" && h.addresses != nil {
		saved, addrErr := h.addresses.FindByID(req.AddressID, userID)
		if addrErr != nil {
			h.rollbackReserved(reserved)
			c.JSON(http.StatusBadRequest, gin.H{"error": "selected delivery address not found"})
			return
		}
		addr = models.DeliveryAddress{
			RecipientName: saved.RecipientName,
			Phone:         saved.Phone,
			AddressLine:   saved.AddressLine,
			City:          saved.City,
			Pincode:       saved.Pincode,
		}
	}
	if addr.RecipientName == "" {
		addr.RecipientName = user.Name
		if linkedMerchant != nil {
			addr.RecipientName = linkedMerchant.BusinessName
		}
	}
	if addr.Phone == "" {
		addr.Phone = user.Phone
	}
	if addr.City == "" {
		addr.City = defaultStr(user.City, "Madurai")
	}
	if addr.AddressLine == "" {
		addr.AddressLine = defaultStr(user.Address, "Primary Delivery Address")
	}
	if addr.Pincode == "" {
		addr.Pincode = defaultStr(user.Pincode, "625001")
	}

	buyerName := user.Name
	if linkedMerchant != nil {
		buyerName = linkedMerchant.BusinessName
	}

	order, err := factory.BuildOrder(factory.OrderParams{
		UserID:          user.ID,
		MerchantID:      user.MerchantID,
		BuyerName:       buyerName,
		BuyerPhone:      user.Phone,
		BuyerType:       buyerType,
		PaymentMode:     req.PaymentMode,
		DeliveryAddress: addr,
		DispatchSlot:    defaultStr(req.DispatchSlot, "Morning Delivery (06:00 AM - 09:00 AM)"),
		Lines:           lines,
	})
	if err != nil {
		h.rollbackReserved(reserved)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if buyerType == models.AccountTypeMerchant && req.PaymentMode == "debt" && linkedMerchant != nil {
		if linkedMerchant.OutstandingDebt+order.Total > linkedMerchant.CreditLimit {
			h.rollbackReserved(reserved)
			c.JSON(http.StatusBadRequest, gin.H{"error": "order total exceeds available merchant credit limit"})
			return
		}
	}

	created, err := h.orders.Create(order)
	if err != nil {
		h.rollbackReserved(reserved)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create order"})
		return
	}

	if buyerType == models.AccountTypeMerchant && req.PaymentMode == "debt" && user.MerchantID != "" {
		if _, _, err := h.merchants.RecordLedgerEntry(
			user.MerchantID,
			models.LedgerDebt,
			created.Total,
			"Order "+created.OrderNo,
			user.ID,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "order placed but failed to record merchant debt ledger"})
			return
		}
	}

	if h.carts != nil {
		_ = h.carts.Clear(user.ID)
	}
	if h.notifier != nil {
		h.notifier.NotifyOrderPlaced(created)
	}
	c.JSON(http.StatusCreated, gin.H{"order": created})
}

func (h *OrderHandler) ListMyOrders(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	items, err := h.orders.List(repository.OrderFilter{
		UserID: userID,
		Status: c.DefaultQuery("status", "all"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load orders"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (h *OrderHandler) GetMyOrder(c *gin.Context) {
	userID := c.GetString(middleware.ContextUserIDKey)
	roleVal, _ := c.Get(middleware.ContextRoleKey)
	role, _ := roleVal.(models.UserRole)

	order, err := h.orders.FindByID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "order not found"})
		return
	}
	if role != models.RoleAdmin && order.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"order": order})
}

// ListAdminOrders powers the Monthly Orders Dashboard with month + buyerType (all|user|merchant) + status + search filters.
func (h *OrderHandler) ListAdminOrders(c *gin.Context) {
	month := c.Query("month")
	buyerType := c.DefaultQuery("buyerType", "all")
	status := c.DefaultQuery("status", "all")
	q := c.Query("q")

	filtered, err := h.orders.List(repository.OrderFilter{
		Month:     month,
		BuyerType: buyerType,
		Status:    status,
		Search:    q,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch orders"})
		return
	}

	// Also compute User vs Merchant monthly breakdown for the chosen month (ignoring buyerType filter so comparison stays visible).
	monthAll, err := h.orders.List(repository.OrderFilter{Month: month, Status: status, Search: q})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to compute order summary"})
		return
	}

	var totalRevenue float64
	var userOrders, merchantOrders int
	var userRevenue, merchantRevenue float64

	for _, o := range filtered {
		totalRevenue += o.Total
	}
	for _, o := range monthAll {
		if o.BuyerType == models.AccountTypeMerchant {
			merchantOrders++
			merchantRevenue += o.Total
		} else {
			userOrders++
			userRevenue += o.Total
		}
	}

	avgOrder := 0.0
	if len(filtered) > 0 {
		avgOrder = math.Round((totalRevenue/float64(len(filtered)))*100) / 100
	}

	c.JSON(http.StatusOK, gin.H{
		"items": filtered,
		"total": len(filtered),
		"summary": gin.H{
			"month":           month,
			"totalOrders":     len(filtered),
			"totalRevenue":    math.Round(totalRevenue*100) / 100,
			"avgOrderValue":   avgOrder,
			"userOrders":      userOrders,
			"userRevenue":     math.Round(userRevenue*100) / 100,
			"merchantOrders":  merchantOrders,
			"merchantRevenue": math.Round(merchantRevenue*100) / 100,
		},
	})
}

type adminCreateOrderReq struct {
	BuyerType   models.AccountType  `json:"buyerType" binding:"required,oneof=user merchant"`
	MerchantID  string              `json:"merchantId"`
	BuyerName   string              `json:"buyerName" binding:"max=100"`
	BuyerPhone  string              `json:"buyerPhone" binding:"max=20"`
	PaymentMode string              `json:"paymentMode" binding:"required,oneof=upi cod debt"`
	Items       []placeOrderItemReq `json:"items" binding:"required,min=1,max=100"`
	City        string              `json:"city" binding:"max=80"`
}

// CreateAdminOrder lets Admin record a User or Merchant order (optionally charging a merchant's debt ledger).
func (h *OrderHandler) CreateAdminOrder(c *gin.Context) {
	adminID := c.GetString(middleware.ContextUserIDKey)
	var req adminCreateOrderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid admin order payload"})
		return
	}

	buyerName := req.BuyerName
	buyerPhone := req.BuyerPhone
	city := defaultStr(req.City, "Madurai")

	if req.BuyerType == models.AccountTypeMerchant {
		if req.MerchantID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "merchantId is required for merchant orders"})
			return
		}
		m, err := h.merchants.FindByID(req.MerchantID)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "merchant not found"})
			return
		}
		buyerName = m.BusinessName
		buyerPhone = m.Phone
		city = m.City
	} else if buyerName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "buyerName is required for customer orders"})
		return
	}

	merged, err := mergeOrderItems(req.Items)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	lines, reserved, err := h.reserveOrderLines(merged)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	order, err := factory.BuildOrder(factory.OrderParams{
		MerchantID:  req.MerchantID,
		BuyerName:   buyerName,
		BuyerPhone:  buyerPhone,
		BuyerType:   req.BuyerType,
		PaymentMode: req.PaymentMode,
		DeliveryAddress: models.DeliveryAddress{
			RecipientName: buyerName,
			Phone:         defaultStr(buyerPhone, "9000000000"),
			AddressLine:   "Admin Recorded Order",
			City:          city,
			Pincode:       "625001",
		},
		DispatchSlot: "Standard Dispatch",
		Lines:        lines,
	})
	if err != nil {
		h.rollbackReserved(reserved)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	created, err := h.orders.Create(order)
	if err != nil {
		h.rollbackReserved(reserved)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create order"})
		return
	}

	if req.BuyerType == models.AccountTypeMerchant && req.PaymentMode == "debt" {
		if _, _, err := h.merchants.RecordLedgerEntry(
			req.MerchantID,
			models.LedgerDebt,
			created.Total,
			"Order "+created.OrderNo,
			adminID,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "order created but failed to record merchant debt ledger"})
			return
		}
	}

	if h.notifier != nil {
		h.notifier.NotifyOrderPlaced(created)
	}
	c.JSON(http.StatusCreated, gin.H{"order": created})
}

type updateOrderStatusReq struct {
	Status models.OrderStatus `json:"status" binding:"required,oneof=placed confirmed packed dispatched delivered cancelled"`
}

func (h *OrderHandler) UpdateOrderStatus(c *gin.Context) {
	var req updateOrderStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid status value"})
		return
	}
	updated, err := h.orders.UpdateStatus(c.Param("id"), req.Status)
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "order not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update status"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"order": updated})
}

// Overview computes high-level metrics for the Admin dashboard using live repository data.
func (h *OrderHandler) Overview(c *gin.Context) {
	thisMonth := time.Now().UTC().Format("2006-01")
	orders, err := h.orders.List(repository.OrderFilter{Month: thisMonth})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load order overview"})
		return
	}
	products, err := h.products.List(repository.ProductFilter{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load product overview"})
		return
	}
	merchants, err := h.merchants.List(repository.MerchantFilter{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load merchant overview"})
		return
	}

	var monthRevenue, userRev, merchantRev, totalMerchantDebt float64
	var userCount, merchantCount, lowStockCount int
	lowStock := make([]models.Product, 0)

	for _, o := range orders {
		monthRevenue += o.Total
		if o.BuyerType == models.AccountTypeMerchant {
			merchantCount++
			merchantRev += o.Total
		} else {
			userCount++
			userRev += o.Total
		}
	}

	for _, p := range products {
		if p.StockQty <= 20 {
			lowStockCount++
			lowStock = append(lowStock, p)
		}
	}

	for _, m := range merchants {
		totalMerchantDebt += m.OutstandingDebt
	}

	c.JSON(http.StatusOK, gin.H{
		"month":              thisMonth,
		"monthlyRevenue":     math.Round(monthRevenue*100) / 100,
		"monthlyOrderCount":  len(orders),
		"userOrderCount":     userCount,
		"userRevenue":        math.Round(userRev*100) / 100,
		"merchantOrderCount": merchantCount,
		"merchantRevenue":    math.Round(merchantRev*100) / 100,
		"totalProducts":      len(products),
		"lowStockCount":      lowStockCount,
		"lowStockProducts":   lowStock,
		"totalMerchants":     len(merchants),
		"totalMerchantDebt":  math.Round(totalMerchantDebt*100) / 100,
		"recentOrders":       orders,
	})
}

type reservedStockItem struct {
	productID string
	variantID string
	qty       int
}

// mergeOrderItems collapses duplicate (productId, variantId) entries so stock validation cannot be bypassed.
func mergeOrderItems(items []placeOrderItemReq) ([]placeOrderItemReq, error) {
	if len(items) == 0 || len(items) > maxOrderLineItems {
		return nil, fmt.Errorf("order must contain between 1 and %d line items", maxOrderLineItems)
	}
	order := make([]string, 0, len(items))
	mergedMap := make(map[string]placeOrderItemReq, len(items))
	for _, it := range items {
		if it.Qty <= 0 || it.Qty > maxQtyPerLineItem {
			return nil, fmt.Errorf("quantity must be between 1 and %d", maxQtyPerLineItem)
		}
		key := it.ProductID + "::" + it.VariantID
		if existing, exists := mergedMap[key]; !exists {
			order = append(order, key)
			mergedMap[key] = it
		} else {
			existing.Qty += it.Qty
			if existing.Qty > maxQtyPerLineItem {
				return nil, fmt.Errorf("total quantity for product %s exceeds %d", it.ProductID, maxQtyPerLineItem)
			}
			mergedMap[key] = existing
		}
	}
	merged := make([]placeOrderItemReq, 0, len(order))
	for _, key := range order {
		merged = append(merged, mergedMap[key])
	}
	return merged, nil
}

func (h *OrderHandler) reserveOrderLines(items []placeOrderItemReq) ([]factory.OrderLineInput, []reservedStockItem, error) {
	lines := make([]factory.OrderLineInput, 0, len(items))
	reserved := make([]reservedStockItem, 0, len(items))

	for _, item := range items {
		prod, err := h.products.ReserveVariantStock(item.ProductID, item.VariantID, item.Qty)
		if err != nil {
			h.rollbackReserved(reserved)
			if err == repository.ErrInsufficientStock {
				return nil, nil, fmt.Errorf("insufficient stock for product %s", item.ProductID)
			}
			return nil, nil, fmt.Errorf("product not found: %s", item.ProductID)
		}
		reserved = append(reserved, reservedStockItem{productID: item.ProductID, variantID: item.VariantID, qty: item.Qty})
		// Restore pre-reservation stock on the in-memory copy passed to BuildOrder's invariant check.
		if len(prod.Variants) > 0 {
			varsCopy := append([]models.ProductVariant(nil), prod.Variants...)
			for i := range varsCopy {
				if (item.VariantID == "" && varsCopy[i].IsDefault) || varsCopy[i].ID == item.VariantID {
					varsCopy[i].StockQty += item.Qty
					varsCopy[i].InStock = true
					break
				}
			}
			prod.Variants = varsCopy
		}
		prod.StockQty += item.Qty
		lines = append(lines, factory.OrderLineInput{Product: prod, VariantID: item.VariantID, Qty: item.Qty})
	}
	return lines, reserved, nil
}

func (h *OrderHandler) rollbackReserved(reserved []reservedStockItem) {
	for _, r := range reserved {
		_ = h.products.ReleaseVariantStock(r.productID, r.variantID, r.qty)
	}
}
